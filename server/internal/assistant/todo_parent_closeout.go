package assistant

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// Deterministic parent to-do completion wake (#13100).
//
// When a part_of child to-do completes (todo_complete / task_review accepted / autoDoneTodo), the hub checks its open
// parent to-do. When the parent is still open, has no active Agent, and every real part_of child (at least one) is done,
// the hub emits one durable, idempotent parent_closeout wake to the parent's owning conversation (Main chat or Leader,
// never the background supervisor), listing the completed children and their delivery/merged PRs. Plain personal to-dos
// are never silently auto-completed.

const parentCloseoutWakesKey = "assistant.parent_closeout_wakes"

// parentCloseoutWakeMarker records that open parent to-do TodoID was already woken for canonical children set Key.
type parentCloseoutWakeMarker struct {
	Key      string    `json:"key"`
	Target   string    `json:"target,omitempty"`
	ReadyKey string    `json:"ready_key,omitempty"`
	At       time.Time `json:"at"`
}

func isOutsideDecisionTodo(id string) bool {
	return strings.HasPrefix(id, "todo_od_")
}

// isPlainPersonalTodo reports whether t has no owning conversation, plan, or supervision ledger (made by hand).
func isPlainPersonalTodo(t Todo) bool {
	return strings.TrimSpace(t.Origin) == "" && strings.TrimSpace(t.PlanID) == "" && t.Supervision == nil
}

// parentCloseoutKey is the canonical idempotency key for parent's completed child set and reopen generation.
func parentCloseoutKey(parent Todo, children []Todo) string {
	ids := make([]string, 0, len(children))
	for _, c := range children {
		ids = append(ids, c.ID)
	}
	sort.Strings(ids)
	key := "children:" + strings.Join(ids, ",")
	if parent.ReopenedAt != nil && !parent.ReopenedAt.IsZero() {
		key += "@reopen:" + parent.ReopenedAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
	}
	return key
}

// childDeliveryPRs returns the deduplicated merged/delivery PR URLs for a completed child to-do.
func (s *Service) childDeliveryPRs(ctx context.Context, child Todo) ([]string, error) {
	delivery, err := s.todoDeliveryPRs(ctx, child)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		k := normalizePRKey(u)
		if k == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, u)
	}
	for _, u := range todoObservedMergedPRs(child, delivery) {
		add(u)
	}
	for _, u := range delivery {
		add(u)
	}
	return out, nil
}

// concernMergedDeliveryPRs is the stable set of delivery PRs already observed merged for a concern
// and its real children. It is part of the concern-ready fingerprint, so a PR merging after an
// earlier closeout wake is a new state rather than a duplicate.
func (s *Service) concernMergedDeliveryPRs(ctx context.Context, parent Todo, children []Todo) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(t Todo) error {
		delivery, err := s.todoDeliveryPRs(ctx, t)
		if err != nil {
			return err
		}
		for _, u := range delivery {
			f, ok := todoObservedPRState(t, u)
			if !ok || !strings.EqualFold(f.State, "merged") {
				continue
			}
			key := normalizePRKey(u)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
		return nil
	}
	if err := add(parent); err != nil {
		return nil, err
	}
	for _, child := range children {
		if err := add(child); err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

func concernReadyKey(parent Todo, children []Todo, merged []string) string {
	normalized := slices.Clone(merged)
	sort.Strings(normalized)
	raw, _ := json.Marshal(normalized)
	return "concern:" + parent.ID + "|" + parentCloseoutKey(parent, children) + "|merged=" + string(raw)
}

func (s *Service) concernReadyKey(ctx context.Context, parent Todo) (string, error) {
	children := s.realPartOfChildren(parent)
	merged, err := s.concernMergedDeliveryPRs(ctx, parent, children)
	if err != nil {
		return "", err
	}
	return concernReadyKey(parent, children, merged), nil
}

// checkParentCloseoutReady reports whether parent is an open to-do with no active Agent whose real part_of children
// (at least one) are all done without cancellation or start failure.
// A non-nil error indicates a transient repository-store read failure while collecting child delivery PRs.
func (s *Service) checkParentCloseoutReady(ctx context.Context, parent Todo) ([]Todo, []prompts.ParentCloseoutChild, bool, error) {
	if parent.DoneAt != nil || parent.Cancelled() || parent.StartError != "" ||
		isAskTodo(parent.ID) || isOutsideDecisionTodo(parent.ID) {
		return nil, nil, false, nil
	}
	if todoHasActiveAgent(parent) {
		return nil, nil, false, nil
	}

	children := s.realPartOfChildren(parent)
	if len(children) == 0 {
		return nil, nil, false, nil
	}
	for _, c := range children {
		if c.DoneAt == nil || c.Cancelled() || c.StartError != "" {
			return nil, nil, false, nil
		}
	}

	out := make([]prompts.ParentCloseoutChild, 0, len(children))
	for _, c := range children {
		prs, err := s.childDeliveryPRs(ctx, c)
		if err != nil {
			return nil, nil, false, err
		}
		out = append(out, prompts.ParentCloseoutChild{
			ID:    c.ID,
			Title: c.Title,
			PRs:   prs,
		})
	}
	return children, out, true, nil
}

// realPartOfChildren returns parent's real children, excluding synthetic ask and outside-decision rows.
func (s *Service) realPartOfChildren(parent Todo) []Todo {
	s.todos.mu.RLock()
	var children []Todo
	for _, t := range s.todos.todos {
		if t.PartOf != parent.ID || t.ID == parent.ID || isAskTodo(t.ID) || isOutsideDecisionTodo(t.ID) {
			continue
		}
		children = append(children, copyTodoLocked(t))
	}
	s.todos.mu.RUnlock()
	sort.Slice(children, func(i, j int) bool {
		if !children[i].CreatedAt.Equal(children[j].CreatedAt) {
			return children[i].CreatedAt.Before(children[j].CreatedAt)
		}
		return children[i].ID < children[j].ID
	})
	return children
}

// parentCloseoutSupervisor resolves the owning conversation (Main chat or Leader, never the background supervisor)
// for parent's closeout wake. A parent owned by a task leader agent returns "" so leaderRoute delivers to that agent.
func (s *Service) parentCloseoutSupervisor(ctx context.Context, cfg Settings, parent Todo, children []Todo) string {
	if parent.isConcern() {
		return cfg.Main
	}
	isLiveConversation := func(id string) bool {
		if id == "" || id == cfg.Main || id == cfg.BackgroundSupervisor || s.isLeaderRef(id) {
			return false
		}
		if s.isLeader(ctx, id) {
			return true
		}
		if cfg.MachineID != "" {
			if c, ok := s.session(ctx, cfg.MachineID, id); ok && c.Assistant {
				return true
			}
		}
		return false
	}

	if sup := supervisorOf(parent); sup != "" {
		if s.isLeaderRef(sup) {
			return ""
		}
		if isLiveConversation(sup) {
			return sup
		}
		if sup == cfg.Main {
			return cfg.Main
		}
	}
	if orig := parent.Origin; orig != "" {
		if isLiveConversation(orig) {
			return orig
		}
		if orig == cfg.Main {
			return cfg.Main
		}
	}
	var sharedLeader string
	ambiguous := false
	for _, c := range children {
		lead := ""
		if sup := supervisorOf(c); s.isLeader(ctx, sup) {
			lead = sup
		} else if s.isLeader(ctx, c.Origin) {
			lead = c.Origin
		}
		if lead == "" {
			continue
		}
		if sharedLeader == "" {
			sharedLeader = lead
		} else if sharedLeader != lead {
			ambiguous = true
			break
		}
	}
	if sharedLeader != "" && !ambiguous {
		return sharedLeader
	}
	return cfg.Main
}

// pendingSignalKind reports whether a signal of kind is already queued for todoID.
func (s *Service) pendingSignalKind(todoID, kind string) bool {
	b := &s.supervise
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.pending {
		if g.Todo == todoID && g.Kind == kind {
			return true
		}
	}
	return false
}

// loadParentCloseoutWakesLocked loads durable wake markers once per Service lifetime.
// s.todos.parentCloseoutMu must be held.
func (s *Service) loadParentCloseoutWakesLocked(ctx context.Context) error {
	b := &s.todos
	if b.parentCloseoutWakesLoaded {
		if b.parentCloseoutWakes == nil {
			b.parentCloseoutWakes = map[string]parentCloseoutWakeMarker{}
		}
		return nil
	}
	if st := s.store(); st != nil {
		loaded := map[string]parentCloseoutWakeMarker{}
		if _, err := st.Setting(ctx, parentCloseoutWakesKey, &loaded); err != nil {
			return err
		}
		b.parentCloseoutWakes = loaded
	} else if b.parentCloseoutWakes == nil {
		b.parentCloseoutWakes = map[string]parentCloseoutWakeMarker{}
	}
	b.parentCloseoutWakesLoaded = true
	return nil
}

func (s *Service) parentCloseoutWakeMarkerFor(ctx context.Context, todoID string) (parentCloseoutWakeMarker, bool, error) {
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		return parentCloseoutWakeMarker{}, false, err
	}
	m, ok := b.parentCloseoutWakes[todoID]
	return m, ok, nil
}

// parentCloseoutWakeRecorded reports whether parent todoID already has a persisted wake marker for key.
func (s *Service) parentCloseoutWakeRecorded(ctx context.Context, todoID, key string) (bool, error) {
	m, ok, err := s.parentCloseoutWakeMarkerFor(ctx, todoID)
	return err == nil && ok && m.Key == key, err
}

// parentCloseoutCoversPRMerge reports whether the durable child-closeout wake for this
// generation already included prURL in its merged-PR snapshot. A PR that was still open at
// closeout time is not covered, so its later merge still wakes the concern.
func (s *Service) parentCloseoutCoversPRMerge(ctx context.Context, parent Todo) bool {
	readyKey, err := s.concernReadyKey(ctx, parent)
	if err != nil || readyKey == "" {
		return false
	}
	m, ok, err := s.parentCloseoutWakeMarkerFor(ctx, parent.ID)
	if err != nil || !ok {
		return false
	}
	return m.ReadyKey != "" && m.ReadyKey == readyKey
}

// parentCloseoutTold persists idempotent wake markers for delivered or durably queued sigParentCloseout signals.
func (s *Service) parentCloseoutTold(ctx context.Context, list []superviseSignal) {
	var wakes []superviseSignal
	for _, g := range list {
		if g.Kind == sigParentCloseout && g.Todo != "" && g.Key != "" {
			wakes = append(wakes, g)
		}
	}
	if len(wakes) == 0 {
		return
	}
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		s.logf("parent_closeout: load wake markers: %v", err)
		return
	}
	next := maps.Clone(b.parentCloseoutWakes)
	if next == nil {
		next = map[string]parentCloseoutWakeMarker{}
	}
	now := time.Now().UTC()
	changed := false
	for _, g := range wakes {
		ready := g.ConcernReady
		if cur, ok := next[g.Todo]; ok && cur.Key == g.Key {
			if ready == "" && cur.ReadyKey != "" {
				continue
			}
			if cur.ReadyKey == ready {
				continue
			}
			cur.ReadyKey = ready
			next[g.Todo] = cur
			changed = true
			continue
		}
		next[g.Todo] = parentCloseoutWakeMarker{Key: g.Key, Target: g.To, ReadyKey: ready, At: now}
		changed = true
	}
	if !changed {
		s.releaseConcernReady(wakes)
		return
	}
	if st := s.store(); st != nil {
		if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
			s.logf("parent_closeout: persist wake markers: %v", err)
			return
		}
	}
	b.parentCloseoutWakes = next
	s.releaseConcernReady(wakes)
}

// pruneParentCloseoutWakes removes wake markers for closed or deleted parents.
func (s *Service) pruneParentCloseoutWakes(ctx context.Context) {
	b := &s.todos
	b.parentCloseoutMu.Lock()
	defer b.parentCloseoutMu.Unlock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		s.logf("parent_closeout: load wake markers for prune: %v", err)
		return
	}
	if len(b.parentCloseoutWakes) == 0 {
		return
	}
	var remove []string
	b.mu.RLock()
	if b.loaded {
		for id := range b.parentCloseoutWakes {
			if t := b.todos[id]; t == nil || t.DoneAt != nil {
				remove = append(remove, id)
			}
		}
	}
	b.mu.RUnlock()
	if len(remove) == 0 {
		return
	}
	next := maps.Clone(b.parentCloseoutWakes)
	for _, id := range remove {
		delete(next, id)
	}
	if st := s.store(); st != nil {
		if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
			s.logf("parent_closeout: prune wake markers: %v", err)
			return
		}
	}
	b.parentCloseoutWakes = next
}

// clearSentParentCloseout removes in-memory sent markers for sigParentCloseout signals dropped before delivery.
func (s *Service) clearSentParentCloseout(list []superviseSignal) {
	b := &s.supervise
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range list {
		if g.Kind == sigParentCloseout && b.sent[g.id()] == g.Key {
			delete(b.sent, g.id())
		}
		if g.ConcernReady != "" {
			if owner, ok := b.concernReady[g.ConcernReady]; ok && owner.ID == g.id() {
				delete(b.concernReady, g.ConcernReady)
			}
		}
	}
}

// resetParentCloseoutWake clears pending/sent in-memory parent_closeout signals, the durable marker, and the
// task-bound supervision dedup fingerprint when parent todoID is reopened.
func (s *Service) resetParentCloseoutWake(ctx context.Context, todoID string) {
	todoID = strings.TrimSpace(todoID)
	if todoID == "" {
		return
	}
	sigID := superviseSignal{Todo: todoID, Kind: sigParentCloseout}.id()
	b := &s.supervise
	b.mu.Lock()
	delete(b.pending, sigID)
	delete(b.sent, sigID)
	for ready, owner := range b.concernReady {
		if owner.Todo == todoID {
			delete(b.concernReady, ready)
		}
	}
	b.mu.Unlock()

	tb := &s.todos
	tb.parentCloseoutMu.Lock()
	if err := s.loadParentCloseoutWakesLocked(ctx); err != nil {
		s.logf("parent_closeout: load wake markers for reset (%s): %v", todoID, err)
	} else if _, ok := tb.parentCloseoutWakes[todoID]; ok {
		next := maps.Clone(tb.parentCloseoutWakes)
		delete(next, todoID)
		if st := s.store(); st != nil {
			if err := st.PutSetting(ctx, parentCloseoutWakesKey, next); err != nil {
				s.logf("parent_closeout: clear wake marker for %s: %v", todoID, err)
			} else {
				tb.parentCloseoutWakes = next
			}
		} else {
			tb.parentCloseoutWakes = next
		}
	}
	tb.parentCloseoutMu.Unlock()

	s.clearParentCloseoutDedup(ctx, todoID)
}

// maybeEmitParentCloseout evaluates parent and, if all part_of children are complete and not already woken for this
// child set, queues one sigParentCloseout supervision signal for its owning conversation.
func (s *Service) maybeEmitParentCloseout(ctx context.Context, parent Todo) {
	children, _, ready, err := s.checkParentCloseoutReady(ctx, parent)
	if err != nil || !ready {
		return
	}
	key := parentCloseoutKey(parent, children)
	recorded, err := s.parentCloseoutWakeRecorded(ctx, parent.ID, key)
	if err != nil {
		s.logf("parent_closeout: check wake marker for %s: %v", parent.ID, err)
		return
	}
	if recorded {
		return
	}
	readyKey := ""
	if parent.isConcern() {
		if s.concernPRMergedCoversReady(ctx, parent) {
			return // the direct delivery PR path already told this concern's complete outcome
		}
		merged, err := s.concernMergedDeliveryPRs(ctx, parent, children)
		if err == nil {
			readyKey = concernReadyKey(parent, children, merged)
		}
	}
	cfg := s.settings(ctx)
	to := s.parentCloseoutSupervisor(ctx, cfg, parent, children)
	s.signal(superviseSignal{
		Todo:         parent.ID,
		Kind:         sigParentCloseout,
		Key:          key,
		To:           to,
		ConcernReady: readyKey,
	})
}

// evaluateParentCloseoutForChild checks the part_of parent of completed childID.
func (s *Service) evaluateParentCloseoutForChild(ctx context.Context, childID string) {
	childID = strings.TrimSpace(childID)
	if childID == "" || isAskTodo(childID) || isOutsideDecisionTodo(childID) {
		return
	}
	child, ok := s.todoNow(childID)
	if !ok || strings.TrimSpace(child.PartOf) == "" || child.PartOf == child.ID {
		return
	}
	parent, ok := s.todoNow(child.PartOf)
	if !ok {
		return
	}
	s.maybeEmitParentCloseout(ctx, parent)
}

// sweepParentCloseout reconciles open parent to-dos on startup / supervision sweeps so wakes lost before delivery
// are recovered while already-delivered wakes stay suppressed by their persisted markers.
func (s *Service) sweepParentCloseout(ctx context.Context) {
	if s.ensureTodosLoaded(ctx) != nil {
		return
	}
	s.pruneParentCloseoutWakes(ctx)
	s.todos.mu.RLock()
	parentIDs := map[string]bool{}
	for _, t := range s.todos.todos {
		if t.PartOf != "" && t.PartOf != t.ID && !isAskTodo(t.ID) && !isOutsideDecisionTodo(t.ID) {
			parentIDs[t.PartOf] = true
		}
	}
	var parents []Todo
	for id := range parentIDs {
		if p := s.todos.todos[id]; p != nil && p.DoneAt == nil {
			parents = append(parents, copyTodoLocked(p))
		}
	}
	s.todos.mu.RUnlock()
	if len(parents) == 0 {
		return
	}
	sort.Slice(parents, func(i, j int) bool { return parents[i].ID < parents[j].ID })
	for _, p := range parents {
		s.maybeEmitParentCloseout(ctx, p)
	}
}

// parentCloseoutDigestEntry builds and revalidates a sigParentCloseout supervision entry at delivery time.
func (s *Service) parentCloseoutDigestEntry(ctx context.Context, g superviseSignal, web string) (prompts.SuperviseEntry, bool, bool) {
	t, ok := s.todoNow(g.Todo)
	if !ok || t.DoneAt != nil {
		return prompts.SuperviseEntry{}, false, false
	}
	children, promptChildren, ready, err := s.checkParentCloseoutReady(ctx, t)
	if err != nil {
		return prompts.SuperviseEntry{}, false, true
	}
	if !ready || parentCloseoutKey(t, children) != g.Key {
		return prompts.SuperviseEntry{}, false, false
	}
	var doneWhen []string
	if t.Supervision != nil {
		doneWhen = t.Supervision.DoneWhen
	}
	lang := answerLanguage(string(s.botLang(ctx)))
	if g.To == "" && t.Supervision != nil && s.isLeaderRef(t.Supervision.Supervisor) {
		lang = "English"
	}
	wakeText := prompts.RenderParentCloseoutWake(prompts.ParentCloseoutWake{
		Language: lang,
		Personal: isPlainPersonalTodo(t),
		Concern:  t.isConcern(),
		Children: promptChildren,
		Notes:    clip(strings.TrimSpace(t.Notes), 1000),
	})
	e := prompts.SuperviseEntry{
		ID:             t.ID,
		Title:          t.Title,
		Kind:           sigParentCloseout,
		DoneWhen:       doneWhen,
		Link:           todoLink(web, t.ID),
		Quiet:          t.Quiet,
		ParentCloseout: wakeText,
	}
	s.setEntryOrigin(ctx, t, web, &e)
	return e, true, false
}
