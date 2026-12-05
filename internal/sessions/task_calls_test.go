package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCallsIncludeSharedSubagentTasksInOrder(t *testing.T) {
	dir := t.TempDir()
	lines := func(id, name, status, stamp string, side bool) []string {
		var out []string
		for i, block := range []map[string]any{
			{"type": "tool_use", "id": id, "name": name, "input": map[string]any{"taskId": "1", "status": status}},
			{"type": "tool_result", "tool_use_id": id, "content": "Updated task #1 status"},
		} {
			role := "assistant"
			if i == 1 {
				role = "user"
			}
			b, err := json.Marshal(map[string]any{"type": role, "isSidechain": side, "timestamp": stamp, "message": map[string]any{"content": []any{block}}})
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
		}
		return out
	}
	main := lines("first", "TaskUpdate", "in_progress", "2026-12-05T10:00:01Z", false)
	main = append(main, lines("last", "TaskUpdate", "pending", "2026-12-05T10:00:03Z", false)...)
	sessionsWrite(t, dir, "session", time.Now(), main...)
	subdir := filepath.Join(dir, "session", "subagents")
	if err := os.MkdirAll(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	sub := lines("middle", "TaskUpdate", "completed", "2026-12-05T10:00:02Z", true)
	sub = append(sub, lines("private", "TodoWrite", "completed", "2026-12-05T10:00:04Z", true)...)
	sessionsWrite(t, subdir, "agent-worker", time.Now(), sub...)
	calls, err := Calls(dir, "session", "TaskUpdate", "TodoWrite")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatalf("got %d calls, want three shared task updates", len(calls))
	}
	for i, want := range []string{"in_progress", "completed", "pending"} {
		if got := calls[i].Input["status"]; got != want {
			t.Errorf("call %d: %v, want %s", i, got, want)
		}
	}
}
