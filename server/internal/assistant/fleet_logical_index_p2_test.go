//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/conversationlog"
	"github.com/nwverse/persona/server/internal/db"
)

// TestFleetLogicalIndexOutageKeepsProjectedOnlyFoldRoot is the regression for the ARK P2 on PR
// #24187 (inline comment 4815981404), kept as a协作 patch for the author: during a recoverable logical-index outage, a projected-only
// machine that is still present in the fresh last-good index must keep its fold state when the
// fleet round prunes removed machines. A confirmed removal (successful strict read without the id)
// still prunes; an outage older than logicalIndexMaxStale is allowed to prune as unknown.
func TestFleetLogicalIndexOutageKeepsProjectedOnlyFoldRoot(t *testing.T) {
	ft, store, _ := newLogicalIndexFleet(t, false)
	s := ft.s

	// Projected-only logical root whose active segment runs on physical machine "mac".
	backend := store.logicalConversationStore.(*logicalExecutionMemStore)
	backend.convs = append(backend.convs, db.LogicalConversation{
		MachineID: "logical-root", SessionID: "lr-session", Epoch: 1, Revision: 1,
		Segments: []conversationlog.Segment{
			placeholderSegment("lr-active", 1, "mac", "lr-session", "claude", "active"),
		},
	})
	if _, _, err := s.readLogicalIndex(true); err != nil {
		t.Fatalf("warm index: %v", err)
	}
	seedRootFold := func() {
		s.fleet.foldMu.Lock()
		if s.fleet.foldMeta == nil {
			s.fleet.foldMeta = map[string][]foldEntry{}
		}
		if s.fleet.folds == nil {
			s.fleet.folds = map[string]sessionFold{}
		}
		s.fleet.foldMeta["logical-root"] = []foldEntry{{sessionID: "lr-child", rootSessionID: "lr-child", parentMachineID: "mac"}}
		s.fleet.folds["logical-root"] = sessionFold{}
		s.fleet.foldMu.Unlock()
	}
	rootFoldKept := func() bool {
		s.fleet.foldMu.Lock()
		defer s.fleet.foldMu.Unlock()
		_, meta := s.fleet.foldMeta["logical-root"]
		_, folds := s.fleet.folds["logical-root"]
		return meta && folds
	}

	// 1) Fresh last-good snapshot + failing reads: prune must retain the projected root.
	seedRootFold()
	store.fail.Store(true)
	s.logicalChanged()
	s.pruneRemovedFoldMachines()
	if !rootFoldKept() {
		t.Fatal("projected-only root fold state was pruned during a fresh last-good index outage")
	}

	// 2) The outage outlives logicalIndexMaxStale: the display fallback stops serving the old
	// snapshot, but pruning is destructive and still must not treat an unknown read as removal;
	// the root is retained until a successful authoritative read confirms absence.
	s.logical.mu.Lock()
	s.logical.at = time.Now().Add(-logicalIndexMaxStale - time.Second)
	s.logical.mu.Unlock()
	s.pruneRemovedFoldMachines()
	if !rootFoldKept() {
		t.Fatal("fold root must be retained while presence is unknown even past logicalIndexMaxStale")
	}

	// 3) Recovery with the root still in the index: re-seed and prune keeps it (authoritative read).
	store.fail.Store(false)
	if _, _, err := s.readLogicalIndex(false); err != nil {
		t.Fatalf("recovery read: %v", err)
	}
	seedRootFold()
	s.pruneRemovedFoldMachines()
	if !rootFoldKept() {
		t.Fatal("projected-only root fold state was pruned on a successful authoritative read")
	}

	// 4) Confirmed removal: a successful strict read without the root prunes it. Invalidate the
	// 1-second cache first so the read really queries the trimmed backend.
	backend.convs = backend.convs[:1]
	s.logicalChanged()
	if _, _, err := s.readLogicalIndex(false); err != nil {
		t.Fatalf("removal read: %v", err)
	}
	s.pruneRemovedFoldMachines()
	if rootFoldKept() {
		t.Fatal("confirmed-removed projected root fold state must be pruned")
	}
}
