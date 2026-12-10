package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestAssistantModulesOverBus(t *testing.T) {
	h, srv, _ := newBusHub(t)
	ctx := t.Context()
	builtin := managerDB(t, h)
	if err := builtin.PutSetting(ctx, "modules", nil); err != nil {
		t.Fatal(err)
	}
	dialAssistantWithModulesOff(t, h, srv.URL, false, builtin, assistant.ReadModuleSwitch(ctx, builtin, t.Logf))

	const manager = "labs-manager"
	dsn, drop, err := dbtest.Own(ctx, os.Getenv(dbtest.Env))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
	store, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.PutSetting(ctx, "modules", assistant.ModuleSwitch{Disabled: []string{"glasses"}}); err != nil {
		t.Fatal(err)
	}
	bus := assistant.NewBusHub(assistant.BusOptions{ID: manager, Hub: srv.URL, Token: busToken(t, h, manager, "Labs manager")})
	svc := assistant.New(assistant.Options{ID: manager, Hub: bus, Store: func() assistant.Store { return store },
		ModulesOff: assistant.ReadModuleSwitch(ctx, store, t.Logf)})
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = bus.Serve(run, svc)
	}()
	t.Cleanup(func() { stop(); <-done })
	eventually(t, 10*time.Second, "the selected manager is online", func() bool { return h.busConnOf(manager) != nil })

	request := func(method, selector, body string, want int) assistantwire.ModuleSwitchView {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, srv.URL+assistantwire.ModulesPath, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+h.cfg.Token)
		r.Header.Set(assistantwire.ManagerHeader, selector)
		resp, err := srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("%s %q = %d %s (%v), want %d", method, selector, resp.StatusCode, data, err, want)
		}
		var v assistantwire.ModuleSwitchView
		if want == http.StatusOK {
			if err := json.Unmarshal(data, &v); err != nil {
				t.Fatal(err)
			}
		}
		return v
	}
	const enable = `{"module":"task-workspace","state":"enabled"}`
	request(http.MethodPut, "", enable, http.StatusBadRequest)
	if got := request(http.MethodGet, "", "", http.StatusOK); len(got.Disabled) != 0 || len(got.Enabled) != 0 {
		t.Fatalf("default manager switch = %+v", got)
	}
	compiled, hotReload := false, false
	for _, m := range kernel.Builtin() {
		if m.Info().ID == "task-workspace" {
			compiled = true
			hotReload = m.Info().HotReload
		}
	}
	got := request(http.MethodPut, manager, enable, http.StatusOK)
	// #28638 made task-workspace hot-reloadable: enabling a compiled hot module loads it at once and needs no
	// restart. A cold module keeps the old contract (restart required, absent from the live Loaded list).
	if hotReload {
		if got.RestartRequired || !slices.Contains(got.Loaded, "task-workspace") {
			t.Fatalf("hot module switch = %+v, want no restart and task-workspace loaded", got)
		}
	} else if got.RestartRequired != compiled || slices.Contains(got.Loaded, "task-workspace") {
		t.Fatalf("selected manager switch = %+v", got)
	}
	if !slices.Equal(got.Disabled, []string{"glasses"}) || !slices.Equal(got.Enabled, []string{"task-workspace"}) {
		t.Fatalf("selected manager switch lists = %+v", got)
	}
	if got := request(http.MethodGet, manager, "", http.StatusOK); !slices.Equal(got.Enabled, []string{"task-workspace"}) {
		t.Fatalf("selected manager read = %+v", got)
	}
	if err := store.PutSetting(ctx, "assistant", map[string]bool{"tasks_kernel": false}); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, manager, "", http.StatusOK); got.RestartRequired != compiled || !slices.Equal(got.Enabled, []string{"task-workspace"}) {
		t.Fatalf("selected manager with a saved Tasks Kernel opt-out = %+v", got)
	}
	if got := request(http.MethodGet, assistantwire.AssistantID, "", http.StatusOK); len(got.Enabled) != 0 {
		t.Fatalf("write reached the built-in manager: %+v", got)
	}
	var saved assistant.ModuleSwitch
	if found, err := store.Setting(ctx, "modules", &saved); err != nil || !found ||
		!slices.Equal(saved.Disabled, []string{"glasses"}) || !slices.Equal(saved.Enabled, []string{"task-workspace"}) {
		t.Fatalf("database switch = %+v, found %v, err %v", saved, found, err)
	}
}
