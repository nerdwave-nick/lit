package mcp

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nerdwave-nick/lit/internal/cli"
)

// serve runs a server over the given request lines and returns its
// responses by id (notifications and parse errors under "null").
func serve(t *testing.T, run func(context.Context, Call) Result, lines ...string) map[string]map[string]any {
	t.Helper()
	s := &Server{Name: "lit", Version: "test", Tools: Tools(cli.Grammar()), Run: run}
	var out strings.Builder
	if err := s.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("response %q: %v", line, err)
		}
		id, _ := json.Marshal(m["id"])
		got[string(id)] = m
	}
	return got
}

func noRun(t *testing.T) func(context.Context, Call) Result {
	return func(context.Context, Call) Result { t.Error("unexpected tool run"); return Result{} }
}

func TestInitializeNegotiatesTheProtocolVersion(t *testing.T) {
	got := serve(t, noRun(t),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
	)
	if v := got["1"]["result"].(map[string]any)["protocolVersion"]; v != "2025-06-18" {
		t.Errorf("supported version not echoed: %v", v)
	}
	if v := got["2"]["result"].(map[string]any)["protocolVersion"]; v != protocolVersions[0] {
		t.Errorf("unsupported version answered with %v, want %s", v, protocolVersions[0])
	}
	if _, ok := got["3"]["result"]; !ok {
		t.Errorf("ping: %v", got["3"])
	}
	if len(got) != 3 {
		t.Errorf("a notification was answered: %v", got)
	}
}

func TestToolsListOffersTrackerGroupsOnly(t *testing.T) {
	got := serve(t, noRun(t), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	names := []string{}
	for _, tool := range got["1"]["result"].(map[string]any)["tools"].([]any) {
		m := tool.(map[string]any)
		names = append(names, m["name"].(string))
		if m["description"] == "" || m["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("tool %v lacks a description or object schema", m["name"])
		}
	}
	for _, want := range []string{"issues", "projects", "milestones", "comments", "claims", "session", "search", "grep", "context"} {
		if !slices.Contains(names, want) {
			t.Errorf("missing tool %s in %v", want, names)
		}
	}
	for name := range excluded {
		if slices.Contains(names, name) {
			t.Errorf("excluded command %s offered", name)
		}
	}
}

func TestIssuesDescriptionShowsItemFields(t *testing.T) {
	for _, tool := range Tools(cli.Grammar()) {
		if tool.Name == "issues" {
			if !strings.Contains(tool.Description, "Each --issue REF begins an item with --content TEXT") {
				t.Errorf("issues description:\n%s", tool.Description)
			}
			return
		}
	}
	t.Fatal("no issues tool")
}

func TestToolsCallRunsTheCommandPath(t *testing.T) {
	var mu sync.Mutex
	calls := []Call{}
	run := func(_ context.Context, c Call) Result {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, c)
		return Result{Text: "ok " + strings.Join(c.Path, " ")}
	}
	got := serve(t, run,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"issues","arguments":{"command":"list","args":["--state","open"]},"_meta":{"sessionId":"codex-root"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search","arguments":{"args":["parser"],"runtime_id":"r1"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"issues","arguments":{"command":"drop"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search","arguments":{"command":"list"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"tui","arguments":{}}}`,
	)
	slices.SortFunc(calls, func(a, b Call) int { return strings.Compare(a.Path[0], b.Path[0]) })
	want := []Call{
		{Path: []string{"issues", "list"}, Args: []string{"--state", "open"}, MetaID: "codex-root"},
		{Path: []string{"search"}, Args: []string{"parser"}, RuntimeID: "r1"},
	}
	if len(calls) != 2 || !equalCall(calls[0], want[0]) || !equalCall(calls[1], want[1]) {
		t.Fatalf("calls = %+v, want %+v", calls, want)
	}
	if text := resultText(t, got["1"], false); text != "ok issues list" {
		t.Errorf("result text %q", text)
	}
	resultText(t, got["3"], true)
	resultText(t, got["4"], true)
	if e := got["5"]["error"].(map[string]any); e["code"] != float64(invalidParams) {
		t.Errorf("unknown tool: %v", e)
	}
}

func equalCall(a, b Call) bool {
	return slices.Equal(a.Path, b.Path) && slices.Equal(a.Args, b.Args) && a.RuntimeID == b.RuntimeID && a.MetaID == b.MetaID && a.Help == b.Help
}

func resultText(t *testing.T, resp map[string]any, isError bool) string {
	t.Helper()
	r, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", resp)
	}
	if r["isError"] != isError {
		t.Errorf("isError = %v, want %v: %v", r["isError"], isError, r)
	}
	return r["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestMalformedInputIsAnsweredWithErrors(t *testing.T) {
	got := serve(t, noRun(t),
		`not json`,
		`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
	)
	for id, code := range map[string]int{"null": parseError, "1": invalidRequest, "2": methodNotFound} {
		if e, ok := got[id]["error"].(map[string]any); !ok || e["code"] != float64(code) {
			t.Errorf("id %s: %v, want code %d", id, got[id], code)
		}
	}
}

func TestEndOfInputLetsRunningCallsFinish(t *testing.T) {
	run := func(ctx context.Context, _ Call) Result {
		select {
		case <-time.After(50 * time.Millisecond):
			return Result{Text: "finished"}
		case <-ctx.Done():
			return Result{Text: "cancelled", IsError: true}
		}
	}
	got := serve(t, run, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"version","arguments":{}}}`)
	if text := resultText(t, got["1"], false); text != "finished" {
		t.Errorf("text %q", text)
	}
}

func TestCancelledNotificationCancelsTheCall(t *testing.T) {
	started := make(chan struct{})
	run := func(ctx context.Context, _ Call) Result {
		close(started)
		<-ctx.Done()
		return Result{Text: "cancelled", IsError: true}
	}
	in, w := io.Pipe()
	s := &Server{Name: "lit", Tools: Tools(cli.Grammar()), Run: run}
	var out strings.Builder
	done := make(chan error)
	go func() { done <- s.Serve(context.Background(), in, &syncWriter{w: &out}) }()
	io.WriteString(w, `{"jsonrpc":"2.0","id":"a","method":"tools/call","params":{"name":"version","arguments":{}}}`+"\n")
	<-started
	io.WriteString(w, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"a"}}`+"\n")
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"cancelled"`) {
		t.Errorf("output %s", out.String())
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
