package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type externalRunList struct {
	Todos []struct {
		Todo
		View assistantwire.TodoSummary `json:"view"`
	} `json:"todos"`
	Counts assistantwire.TodoCounts `json:"counts"`
}

func externalRunBody(source, id string, status assistantwire.TodoExternalRunStatus, at time.Time) string {
	raw, _ := json.Marshal(assistantwire.TodoExternalRun{
		Source: source, RunID: id, Status: status, Summary: "Release checks", UpdatedAt: at,
	})
	return string(raw)
}

func listForExternalRun(t *testing.T, s *Service) externalRunList {
	t.Helper()
	w := serve(s, http.MethodGet, "/api/v1/todos", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET todos: %d %s", w.Code, w.Body.String())
	}
	var out externalRunList
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTodoExternalRunLifecycleAndProjection(t *testing.T) {
	s, _, _ := briefService(t, "Link the release workflow to the to-do")
	setTodosV2Enabled(t, s, true)
	if out, bad := tool(t, s, "todo_create", map[string]any{"title": "Release the app"}); bad {
		t.Fatal(out)
	}
	todo, ok := todoByTitle(s, "Release the app")
	if !ok {
		t.Fatal("to-do was not created")
	}
	at := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	first := externalRunBody("workflow", "run-1", assistantwire.TodoExternalRunStatusRunning, at)
	w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run", first)
	if w.Code != http.StatusOK {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	linked := todoNow(s, todo.ID)
	if linked.ExternalRun == nil || linked.ExternalRun.Source != "workflow" || linked.ExternalRun.RunID != "run-1" {
		t.Fatalf("linked run = %+v", linked.ExternalRun)
	}
	updatedAt := linked.UpdatedAt

	list := listForExternalRun(t, s)
	if len(list.Todos) != 1 || list.Todos[0].ExternalRun == nil || list.Todos[0].View.Phase != assistantwire.TodoPhaseWorking ||
		list.Todos[0].View.Section != assistantwire.TodoListSectionWorking || list.Counts.InProgress != 1 {
		t.Fatalf("active run projection = %+v", list)
	}

	w = serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run", first)
	if w.Code != http.StatusOK || todoNow(s, todo.ID).UpdatedAt != updatedAt {
		t.Fatalf("idempotent repeat changed the row: %d %s", w.Code, w.Body.String())
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-1", assistantwire.TodoExternalRunStatusWaiting, at.Add(-time.Second))); w.Code != http.StatusConflict {
		t.Fatalf("stale update: %d %s", w.Code, w.Body.String())
	}
	conflicting := assistantwire.TodoExternalRun{
		Source: "workflow", RunID: "run-1", Status: assistantwire.TodoExternalRunStatusRunning,
		Summary: "Different context", UpdatedAt: at,
	}
	conflictingBody, _ := json.Marshal(conflicting)
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		string(conflictingBody)); w.Code != http.StatusConflict {
		t.Fatalf("same-timestamp conflict: %d %s", w.Code, w.Body.String())
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-2", assistantwire.TodoExternalRunStatusRunning, at.Add(time.Minute))); w.Code != http.StatusConflict {
		t.Fatalf("different run: %d %s", w.Code, w.Body.String())
	}

	done := externalRunBody("workflow", "run-1", assistantwire.TodoExternalRunStatusDone, at.Add(5*time.Minute))
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run", done); w.Code != http.StatusOK {
		t.Fatalf("done: %d %s", w.Code, w.Body.String())
	}
	list = listForExternalRun(t, s)
	if len(list.Todos) != 1 || list.Todos[0].View.Phase != assistantwire.TodoPhaseReady ||
		list.Todos[0].View.Section != assistantwire.TodoListSectionJustFinished {
		t.Fatalf("finished run projection = %+v", list.Todos[0].View)
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-1", assistantwire.TodoExternalRunStatusRunning, at.Add(6*time.Minute))); w.Code != http.StatusConflict {
		t.Fatalf("terminal regression: %d %s", w.Code, w.Body.String())
	}

	if w := serve(s, http.MethodDelete, "/api/v1/todos/"+todo.ID+"/external-run", ""); w.Code != http.StatusOK {
		t.Fatalf("unlink: %d %s", w.Code, w.Body.String())
	}
	if got := todoNow(s, todo.ID); got.ExternalRun != nil || got.ID != todo.ID {
		t.Fatalf("unlink deleted or kept the binding: %+v", got)
	}
}

func TestTodoExternalRunWakesSupervision(t *testing.T) {
	s, _, _ := briefService(t, "Supervise the external release workflow")
	setTodosV2Enabled(t, s, true)
	if out, bad := tool(t, s, "todo_create", map[string]any{"title": "Ship the release"}); bad {
		t.Fatal(out)
	}
	todo, ok := todoByTitle(s, "Ship the release")
	if !ok {
		t.Fatal("to-do was not created")
	}
	if err := s.superviseTodo(context.Background(), todo.ID, "conv1", []string{"release completed"}, 30); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-supervised", assistantwire.TodoExternalRunStatusRunning, at)); w.Code != http.StatusOK {
		t.Fatalf("running: %d %s", w.Code, w.Body.String())
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-supervised", assistantwire.TodoExternalRunStatusDone, at.Add(time.Minute))); w.Code != http.StatusOK {
		t.Fatalf("done: %d %s", w.Code, w.Body.String())
	}
	cur := todoNow(s, todo.ID)
	if cur.Supervision == nil || cur.Supervision.State != reviewPending || !strings.Contains(strings.Join(pendingKinds(s, todo.ID), ","), sigReview) {
		t.Fatalf("done did not wake review: ledger=%+v pending=%v", cur.Supervision, pendingKinds(s, todo.ID))
	}

	if out, bad := tool(t, s, "todo_create", map[string]any{"title": "Ship the fixed release"}); bad {
		t.Fatal(out)
	}
	failed, ok := todoByTitle(s, "Ship the fixed release")
	if !ok {
		t.Fatal("second to-do was not created")
	}
	if err := s.superviseTodo(context.Background(), failed.ID, "conv1", []string{"release completed"}, 30); err != nil {
		t.Fatal(err)
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+failed.ID+"/external-run",
		externalRunBody("workflow", "run-failed", assistantwire.TodoExternalRunStatusRunning, at)); w.Code != http.StatusOK {
		t.Fatalf("running: %d %s", w.Code, w.Body.String())
	}
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+failed.ID+"/external-run",
		externalRunBody("workflow", "run-failed", assistantwire.TodoExternalRunStatusFailed, at.Add(time.Minute))); w.Code != http.StatusOK {
		t.Fatalf("failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(strings.Join(pendingKinds(s, failed.ID), ","), sigIdle) {
		t.Fatalf("failed run did not wake follow-up: %v", pendingKinds(s, failed.ID))
	}
}

func TestTodoExternalRunV2GateAndTool(t *testing.T) {
	s, _, _ := briefService(t, "External run feature gate")
	if out, bad := tool(t, s, "todo_create", map[string]any{"title": "Gated"}); bad {
		t.Fatal(out)
	}
	todo, _ := todoByTitle(s, "Gated")
	if w := serve(s, http.MethodPut, "/api/v1/todos/"+todo.ID+"/external-run",
		externalRunBody("workflow", "run-gated", assistantwire.TodoExternalRunStatusRunning, time.Now().UTC())); w.Code != http.StatusConflict {
		t.Fatalf("v2 off accepted a link: %d %s", w.Code, w.Body.String())
	}
	setTodosV2Enabled(t, s, true)
	if !externalRunToolAdvertised(t, s) {
		t.Fatal("todo_external_run is not advertised with todos_v2")
	}
	if !reservedCoreToolNames()["todo_external_run"] {
		t.Fatal("todo_external_run is not reserved from module tools")
	}
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	if out, bad := tool(t, s, "todo_external_run", map[string]any{
		"id": todo.ID, "action": "link", "source": "workflow", "run_id": "run-tool",
		"status": "running", "summary": "Checks running", "updated_at": at.Format(time.RFC3339Nano),
	}); bad {
		t.Fatal(out)
	}
	if got := todoNow(s, todo.ID); got.ExternalRun == nil || got.ExternalRun.RunID != "run-tool" {
		t.Fatalf("tool did not link: %+v", got.ExternalRun)
	}
	if out, bad := tool(t, s, "todo_external_run", map[string]any{"id": todo.ID, "action": "unlink"}); bad {
		t.Fatal(out)
	}
	if got := todoNow(s, todo.ID); got.ExternalRun != nil || got.ID == "" {
		t.Fatalf("tool unlink changed the to-do: %+v", got)
	}
}

func TestTodoExternalRunDBConflictIs409(t *testing.T) {
	w := httptest.NewRecorder()
	externalRunRouteError(w, db.ErrTodoExternalRunLinked)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"external_run_linked"`) {
		t.Fatalf("database conflict = %d %s", w.Code, w.Body.String())
	}
}

func externalRunToolAdvertised(t *testing.T, s *Service) bool {
	t.Helper()
	for _, tool := range s.Tools(context.Background()) {
		if tool.Name == "todo_external_run" {
			return true
		}
	}
	return false
}
