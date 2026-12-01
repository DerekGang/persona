package assistant

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// #18675: a supervised coding task can end a mid-task turn with the runtime's whole-reply "No response requested."
// sentinel (a known stand-in emitted after an interrupted tool call or an OOM cascade) while its done_when criteria
// are still unmet. Without this recovery the deterministic judgment classifies the turn as not-done and the generic
// unsure path raises sigUnjudged, after which the task sits idle until a human sends a follow-up.
//
// The recovery is deliberately narrow and model-free:
//   - the sentinel is classified in taskDoneWithoutModel (done.go) via transcript.ReplyPlaceholder;
//   - a durable per-task episode budget (settings KV, no migration) allows at most sentinelRecoveryMaxNudges automatic
//     resume nudges;
//   - the supervision watch sends each nudge through the supervised-task native send path (sendToTask, which resumes a
//     stopped agent);
//   - when the budget is exhausted by another sentinel/abnormal stop, the existing user-level sigInterrupted signal
//     tells the owner with a sanitized cause (no new signal kind, so the shared routing/digest contracts are untouched).
//
// The episode is reset when the task reaches review/done/closed or a nudge turn produces a substantive outcome.

const sentinelRecoveryKey = "assistant.sentinel_recovery"

const (
	sentinelRecoveryMaxNudgesDefault = 2
	// sentinelRecoveryGap is the minimum spacing between automatic nudges. Tests override it to 0 via the package var.
	sentinelRecoveryGapDefault = 60 * time.Second
	// sentinelRecoveryPromptMarker tags the hub's automatic resume instruction so logs and tests can identify it.
	sentinelRecoveryPromptMarker = "[sentinel-recovery]"
)

// sentinelRecoveryGap is the mutable spacing used by the planner (overridable in tests).
var sentinelRecoveryGap = sentinelRecoveryGapDefault

// sentinelEpisode is one recovery episode for a task, keyed by task id in the settings document.
type sentinelEpisode struct {
	// EpisodeKey identifies the originating sentinel stretch; a new episode starts after a reset.
	EpisodeKey string `json:"episode_key"`
	// WorkKey is the judged turn's work timestamp (the sig key).
	WorkKey string `json:"work_key,omitempty"`
	// Attempts is the number of resume nudges already sent (0..max).
	Attempts int `json:"attempts"`
	// Pending is set when a sentinel classification awaits the next watch tick to send a nudge.
	Pending bool `json:"pending,omitempty"`
	// Escalated is set once the exhaustion signal has been emitted durably.
	Escalated bool `json:"escalated,omitempty"`
	// LastAt is when the last nudge was sent.
	LastAt time.Time `json:"last_at,omitempty"`
	// LastMsgID is the stable client message id of the last nudge (idempotency/debug).
	LastMsgID string `json:"last_msg_id,omitempty"`
}

type sentinelRecoveryDoc map[string]sentinelEpisode

// sentinelRecoveryMaxNudges is the package-level cap used by tests and the settings accessor.
var sentinelRecoveryMaxNudges = sentinelRecoveryMaxNudgesDefault

// sentinelRecoveryEnabled reports whether the bounded recovery is on. The setting is unset means on (like the
// transient retry switch); an explicit false disables the new path and preserves the historical sigUnjudged behavior.
func (s *Service) sentinelRecoveryEnabled(ctx context.Context) bool {
	cfg := s.settings(ctx)
	if cfg.SentinelRecovery != nil && !*cfg.SentinelRecovery {
		return false
	}
	return true
}

func sentinelRecoveryCap(cfg Settings) int {
	if cfg.SentinelRecoveryMaxNudges != nil {
		n := *cfg.SentinelRecoveryMaxNudges
		if n < 1 {
			return 1
		}
		if n > 3 {
			return 3
		}
		return n
	}
	return sentinelRecoveryMaxNudges
}

// loadSentinelRecovery reads the budget document. A missing/unreadable document is an empty map (recovery is best
// effort; a read failure must not block supervision).
func (s *Service) loadSentinelRecovery(ctx context.Context) sentinelRecoveryDoc {
	doc := sentinelRecoveryDoc{}
	if st := s.store(); st != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := st.Setting(cctx, sentinelRecoveryKey, &doc); err != nil {
			s.logf("sentinel recovery: load budget: %v", err)
		}
	}
	if doc == nil {
		doc = sentinelRecoveryDoc{}
	}
	return doc
}

func (s *Service) saveSentinelRecovery(ctx context.Context, doc sentinelRecoveryDoc) {
	if st := s.store(); st != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := st.PutSetting(cctx, sentinelRecoveryKey, doc); err != nil {
			s.logf("sentinel recovery: save budget: %v", err)
		}
	}
}

// noteSentinelTurn is called from superviseJudged when the deterministic classifier flagged a sentinel final reply.
// It records/advances the episode budget but performs no RPC under the judgment lock: the watch planner sends nudges.
// Returns true when the caller should suppress the generic sigUnjudged path (the recovery owns this turn).
func (s *Service) noteSentinelTurn(ctx context.Context, t Todo, work time.Time) bool {
	if !s.sentinelRecoveryEnabled(ctx) || t.DoneAt != nil || t.Supervision == nil {
		return false
	}
	state := t.Supervision.state(t)
	if state == reviewPending || state == reviewNeedsUser || state == reviewParked || state == reviewUserCheck || state == reviewTimedOut {
		return false
	}
	doc := s.loadSentinelRecovery(ctx)
	id := t.ID
	ep := doc[id]
	workKey := work.UTC().Format(time.RFC3339Nano)
	// A sentinel on a new stretch after the previous episode was escalated/reset starts a fresh episode only if the
	// task is still open and not already escalated for this episode key.
	if ep.Escalated && ep.EpisodeKey != workKey {
		ep = sentinelEpisode{}
	}
	if ep.EpisodeKey == "" {
		ep.EpisodeKey = workKey
	}
	ep.WorkKey = workKey
	ep.Pending = true
	doc[id] = ep
	s.saveSentinelRecovery(ctx, doc)
	return true
}

// clearSentinelRecovery drops the episode for a task once it reaches a terminal/review state or closes.
func (s *Service) clearSentinelRecovery(ctx context.Context, todoID string) {
	doc := s.loadSentinelRecovery(ctx)
	if _, ok := doc[todoID]; !ok {
		return
	}
	delete(doc, todoID)
	s.saveSentinelRecovery(ctx, doc)
}

// maybeSentinelRecovery is the watch-driven planner: for each open supervised task with a pending sentinel episode it
// either sends the next bounded resume nudge or, at the cap, emits the one-time interrupted escalation.
func (s *Service) maybeSentinelRecovery(ctx context.Context, t Todo, agents []proto.Session, lists machineSessions, now time.Time) {
	if ctx.Err() != nil || t.DoneAt != nil || t.Supervision == nil {
		return
	}
	if !s.sentinelRecoveryEnabled(ctx) {
		return
	}
	state := t.Supervision.state(t)
	if state == reviewPending || state == reviewNeedsUser || state == reviewParked || state == reviewUserCheck || state == reviewTimedOut {
		s.clearSentinelRecovery(ctx, t.ID)
		return
	}
	doc := s.loadSentinelRecovery(ctx)
	ep, ok := doc[t.ID]
	if !ok || (!ep.Pending && !ep.Escalated) {
		return
	}
	// Closed/accepted review or a finished task clears the episode.
	if t.Supervision.State == reviewAccepted || t.Supervision.State == reviewCancelled {
		s.clearSentinelRecovery(ctx, t.ID)
		return
	}
	cap := sentinelRecoveryCap(s.settings(ctx))

	// Budget exhausted: emit the user-level interrupted escalation once.
	if ep.Attempts >= cap {
		if ep.Escalated {
			return
		}
		if s.reporterStopped(ctx, t.Origin) {
			return
		}
		detail := sentinelEscalationDetail(ep.Attempts)
		s.signal(superviseSignal{
			Todo:    t.ID,
			Kind:    sigInterrupted,
			Key:     "sentinel-recovery-exhausted@" + ep.EpisodeKey,
			Detail:  detail,
			Machine: firstAgentMachine(agents),
			Session: firstAgentSession(agents),
			At:      now,
		})
		ep.Escalated = true
		ep.Pending = false
		doc[t.ID] = ep
		s.saveSentinelRecovery(ctx, doc)
		return
	}

	if !ep.Pending {
		return
	}
	// Spacing between nudges (tests set the package gap to 0).
	if !ep.LastAt.IsZero() && now.Sub(ep.LastAt) < sentinelRecoveryGap {
		return
	}
	// Only resume when an agent is present, stopped/done and reachable, with no queued or pending owner interaction.
	if !sentinelAgentReady(t, agents, lists) {
		return
	}
	if s.reporterStopped(ctx, t.Origin) {
		return
	}
	if s.hasPendingInteraction(agents) {
		return
	}

	prompt := sentinelResumePrompt(ep.Attempts+1, cap)
	msgID := sentinelRecoveryMsgID(t.ID, ep.EpisodeKey, ep.Attempts+1)
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	if _, err := s.sendToTask(sendCtx, t, prompt); err != nil {
		s.logf("sentinel recovery: task %s nudge %d failed: %v", t.ID, ep.Attempts+1, err)
		// Leave Pending true so the next sweep retries; do not count an unsent nudge.
		return
	}
	ep.Attempts++
	ep.Pending = false
	ep.LastAt = now
	ep.LastMsgID = msgID
	doc[t.ID] = ep
	s.saveSentinelRecovery(ctx, doc)
	s.logf("sentinel recovery: task %s sent resume nudge %d/%d", t.ID, ep.Attempts, cap)
}

// sentinelAgentReady reports whether the task has a reachable agent that is not actively working and has no queued
// work, so a resume nudge is meaningful and will not pile onto a running turn.
func sentinelAgentReady(t Todo, agents []proto.Session, lists machineSessions) bool {
	if len(agents) == 0 || !cardlessAgentsReachable(t, lists) {
		return false
	}
	for _, c := range agents {
		if c.State == proto.StateWorking || strings.EqualFold(strings.TrimSpace(c.Status), proto.StatusWorking) ||
			c.State == proto.StateNeedsYou || c.PendingInteractions > 0 || len(c.Queued) > 0 {
			continue
		}
		return true
	}
	return false
}

func (s *Service) hasPendingInteraction(agents []proto.Session) bool {
	for _, c := range agents {
		if c.PendingInteractions > 0 {
			return true
		}
	}
	return false
}

func firstAgentMachine(agents []proto.Session) string {
	for _, c := range agents {
		if c.MachineID != "" {
			return c.MachineID
		}
	}
	return ""
}

func firstAgentSession(agents []proto.Session) string {
	for _, c := range agents {
		if c.SessionID != "" {
			return c.SessionID
		}
	}
	return ""
}

func sentinelRecoveryMsgID(todoID, episodeKey string, attempt int) string {
	return "sentinel-recovery:" + todoID + ":" + episodeKey + ":" + strconv.Itoa(attempt)
}

// sentinelResumePrompt is the deterministic hub instruction sent to the agent. It is English (repository language for
// hub-generated agent instructions) and carries a stable marker for logs/tests.
func sentinelResumePrompt(attempt, cap int) string {
	return sentinelRecoveryPromptMarker + " The previous turn ended with the runtime sentinel \"No response requested.\" " +
		"(a known stand-in, often after an interrupted tool call or an out-of-memory cascade) while this task's acceptance " +
		"criteria are still unmet. This is automatic resume attempt " + strconv.Itoa(attempt) + " of " + strconv.Itoa(cap) + ". " +
		"Inspect the partial state first: the interrupted tool call and its result, any background/build/test commands " +
		"still running, and the files already changed. Do not repeat completed or side-effecting work; verify the " +
		"done_when criteria with the task tools, then continue the remaining steps and report concrete evidence."
}

// sentinelEscalationDetail is the sanitized owner-facing cause. It contains only the fixed sentinel name and the
// attempt count — never transcript tails, paths or errors. Repository-facing supervision detail is English (the
// existing Chinese verdict words are legacy prompt data); this string is rendered through the supervision signal line.
func sentinelEscalationDetail(attempts int) string {
	return "The agent's turn ended with the runtime sentinel \"No response requested.\" (often after an interrupted tool " +
		"call or a node OOM cascade); " + strconv.Itoa(attempts) + " automatic resume nudge(s) did not produce completed " +
		"work, so the task needs an owner check of the task or node state."
}
