package node

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// #25972: a Claude session Persona cannot read a terminal pane from (desktop app / IDE) has no screen dialog, so the
// screen-matched held path (`heldSends.on` against parsed dialog rows) never fires. When the node itself sent the
// peer message and the session held it (kept in heldSendLog), session.screen with dialog=true returns the newest kept
// HeldSend as a read-only `held` payload; the assistant card then renders the no-Deliver/Deny read-only form.
func TestSessionScreenReturnsLatestHeldForPaneLessSession(t *testing.T) {
	n, _ := testNode(t)
	const id = "0d000000-0000-4000-8000-00000000000c"
	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	now := time.Now()
	n.heldSends.add(id, "older held message", from, now.Add(-time.Hour))
	const newest = "Pause the migration and wait for my backup confirmation."
	n.heldSends.add(id, newest, from, now)

	// No terminal pane / no screen text: readScreen returns offline/empty; the handler must still surface the held send.
	res, err := request(t, n, "session.screen", map[string]any{
		"session_id": id,
		"lines":      60,
		"dialog":     true,
	})
	if err != nil {
		t.Fatalf("session.screen: %v", err)
	}
	heldRaw, ok := res["held"]
	if !ok || heldRaw == nil {
		t.Fatalf("session.screen did not return read-only held payload: %+v", res)
	}
	held, ok := heldRaw.(map[string]any)
	if !ok {
		t.Fatalf("held payload type %T: %+v", heldRaw, heldRaw)
	}
	if held["text"] != newest || held["from"] != "Release lead" || held["from_runtime"] != "Antigravity" || held["from_session"] != "agy-lead" {
		t.Fatalf("held payload = %+v, want newest full HeldSend", held)
	}
	// Read-only projection carries no dialog option keys (Deliver/Deny are absent), so the web card shows the
	// "handle it on the computer" form rather than action buttons.
	if _, hasDeliver := held["deliver"]; hasDeliver {
		t.Fatalf("read-only held must not carry a deliver key: %+v", held)
	}
	if _, hasDeny := held["deny"]; hasDeny {
		t.Fatalf("read-only held must not carry a deny key: %+v", held)
	}
}

// Without a kept held message the pane-less screen response stays ordinary (no held key).
func TestSessionScreenNoHeldForPaneLessSession(t *testing.T) {
	n, _ := testNode(t)
	const id = "0d000000-0000-4000-8000-00000000000d"
	res, err := request(t, n, "session.screen", map[string]any{"session_id": id, "lines": 60, "dialog": true})
	if err != nil {
		t.Fatalf("session.screen: %v", err)
	}
	if _, ok := res["held"]; ok {
		t.Fatalf("expected no held payload for a session with no kept send: %+v", res)
	}
}
