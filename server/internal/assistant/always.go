package assistant

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/db"
)

type alwaysGrantStore interface {
	AlwaysGrants(context.Context, string) ([]db.AlwaysGrant, error)
	RevokeAlways(context.Context, string, string) error
}

func (s *Service) alwaysRoutes() {
	serve := func(w http.ResponseWriter, r *http.Request) {
		if !fullRole(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("full access required"))
			return
		}
		id := r.PathValue("id")
		if !validSessionID(id) {
			apierr.Write(w, http.StatusBadRequest, errors.New("invalid conversation id"))
			return
		}
		st, ok := s.store().(alwaysGrantStore)
		if !ok {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("permission store unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), historyTimeout)
		defer cancel()
		if r.Method == http.MethodGet {
			grants, err := st.AlwaysGrants(ctx, id)
			if err != nil {
				apierr.Write(w, http.StatusInternalServerError, err)
				return
			}
			if grants == nil {
				grants = []db.AlwaysGrant{}
			}
			apierr.WriteJSON(w, map[string]any{"grants": grants})
			return
		}
		hash := r.PathValue("hash")
		decoded, err := hex.DecodeString(hash)
		if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != hash {
			apierr.Write(w, http.StatusBadRequest, errors.New("invalid grant id"))
			return
		}
		if err := st.RevokeAlways(ctx, id, hash); err != nil {
			apierr.Write(w, http.StatusInternalServerError, err)
			return
		}
		// Delete first: a reset failure must never restore the persisted permission. Also reset on
		// retries, since a prior request may have committed the deletion and lost its node connection.
		resetCtx, resetCancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer resetCancel()
		machine := s.settings(resetCtx).MachineID
		if s.devs != nil {
			for _, m := range s.devs.List() {
				if sess, exists := s.devs.Session(m.ID, id); exists && sess.Assistant {
					machine = m.ID
					break
				}
			}
		}
		var reset struct {
			OK              bool `json:"ok"`
			RestartRequired bool `json:"restart_required"`
		}
		err = s.call(resetCtx, machine, "assistant.permissions.reset", map[string]any{"session_id": id}, &reset)
		apierr.WriteJSON(w, map[string]any{"ok": true, "restart_required": err != nil || !reset.OK || reset.RestartRequired})
	}
	s.handle("GET /api/v1/assistant/conversations/{id}/always", serve)
	s.handle("DELETE /api/v1/assistant/conversations/{id}/always/{hash}", serve)
}

// The owner-message-send red line is enforced at the node classifier, which is the only layer with the full Lark
// action taxonomy. The manager nevertheless keeps a small route-shape backstop for the session "Always allow"
// keys (`lark:<METHOD> <pattern>`) it persists and honours: an older node, a mixed card or a legacy row must not be
// able to turn an outbound send/comment/mail route into a reusable session grant (#28424). Family keys
// (`lark-cli:<domain>`) are coarse and are only ever attached to non-emit cards by the node; a send card carries
// none, so they need no route parsing here.

var (
	// larkSendKeyHTTP matches blanked OpenAPI/gate routes that emit a message, reply, forward or comment. The ids
	// are already "*" by the time a key is stored, but the patterns tolerate literal segments too.
	larkSendKeyHTTP          = regexp.MustCompile(`^lark:(?:POST|PUT|PATCH) /(?:(?:open-apis/)?(?:im|conversations|mail[a-z_]*|drive|docs|docx)/).*(?:messages|message|comments?|replies|reply|forward|send|urgent)(?:/|$)`)
	larkSendKeyConversations = regexp.MustCompile(`^lark:(?:POST|PUT|PATCH) /conversations/[^/]+/(?:messages|files|images)(?:/|$)`)
	larkSendKeyMailSend      = regexp.MustCompile(`^lark:(?:POST|PUT|PATCH) /.*(?:mail|mailboxes).*/(?:send|reply|forward)(?:/|$)`)
	// larkSendKeyHTTPComment mirrors the node's domain-agnostic generic comment rule: task/okr/base and every other
	// OpenAPI domain can carry comment/replies write routes, and a legacy session key for one must be stripped too.
	larkSendKeyHTTPComment = regexp.MustCompile(`^lark:(?:POST|PUT|PATCH) /.*(?:comments?|replies?)(?:/|$)`)
	// larkSendKeyCLIIm matches the precise IM/mail shortcut and terminal action shapes (the underscore boundary
	// keeps `send_status`/`send_as` reads from matching). Message *creation* is handled in larkCLISendKey so a
	// `chats/create` (group creation) or mail draft create is not mistaken for a send.
	larkSendKeyCLIExact = regexp.MustCompile(`^lark:CLI /(?:im|mail)/.*(?:\+[^/]*(?:send|reply|forward)|/(?:send|reply|forward|urgent(?:[_-][a-z]+)?)(?:/|$))`)
)

// larkSendAlwaysKey reports whether one session Always key names an owner outbound message/comment/mail action.
// It is intentionally conservative: a route the patterns do not recognise is left to the node's classifier, but
// the CLI net mirrors the node/module emit taxonomy closely enough to catch the real lark-cli surface.
func larkSendAlwaysKey(key string) bool {
	if !strings.HasPrefix(key, "lark:") {
		return false
	}
	rest := strings.TrimPrefix(key, "lark:")
	method, path, ok := strings.Cut(rest, " ")
	if !ok {
		return false
	}
	if method == "CLI" {
		if larkSendKeyCLIExact.MatchString(key) {
			return true
		}
		return larkCLISendKey(path)
	}
	for _, re := range []*regexp.Regexp{larkSendKeyHTTP, larkSendKeyConversations, larkSendKeyMailSend, larkSendKeyHTTPComment} {
		if re.MatchString(key) {
			return true
		}
	}
	return false
}

// larkCLISendKey catches the cross-domain comment/reply/reaction and mail-share shapes the exact IM regex does not
// name (drive/okr/task shortcut verbs and dotted resources such as file.comments/create_v2). It is the
// manager-side mirror of the lark module's IsOutboundEmit net.
func larkCLISendKey(path string) bool {
	tokens := larkKeyTokens(path)
	if len(tokens) == 0 {
		return false
	}
	if larkKeyHasShareChat(tokens) {
		return true
	}
	// `apps +chat` sends a message into an app session; the bare two-token route is exact.
	if len(tokens) == 2 && tokens[0] == "apps" && tokens[1] == "chat" {
		return true
	}
	// IM message creation/reply/edit under the messages resource (not chats/create group creation). patch/update
	// mirror the node taxonomy's typed edit verbs (`im messages patch` updates a sent card in the real CLI).
	if tokens[0] == "im" && larkKeyHasNoun(tokens, "message", "messages") {
		for _, t := range tokens {
			if t == "create" || t == "reply" || t == "send" || t == "forward" || t == "edit" || t == "patch" || t == "update" {
				return true
			}
		}
	}
	// Mail shortcut send/reply/forward verbs and a terminal typed action.
	if tokens[0] == "mail" {
		if strings.Contains(path, "/+") {
			for _, t := range tokens {
				if t == "send" || t == "reply" || t == "forward" {
					return true
				}
			}
		}
		switch tokens[len(tokens)-1] {
		case "send", "reply", "forward":
			return true
		}
	}
	// Comments/replies and reactions: a noun without a read/delete verb fails closed.
	if larkKeyHasNoun(tokens, "comment", "comments", "reply", "replies", "replys") ||
		larkKeyHasNoun(tokens, "reaction", "reactions", "react") {
		if larkKeyHasReadOrDelete(tokens) {
			return false
		}
		return true
	}
	return false
}

func larkKeyTokens(path string) []string {
	p := strings.ToLower(strings.Trim(path, "/"))
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var tokens []string
	for _, seg := range strings.Split(p, "/") {
		for _, part := range strings.FieldsFunc(seg, func(r rune) bool {
			return r == '+' || r == '-' || r == '.' || r == '_'
		}) {
			if part != "" {
				tokens = append(tokens, part)
			}
		}
	}
	return tokens
}

func larkKeyHasNoun(tokens []string, nouns ...string) bool {
	for _, t := range tokens {
		if slices.Contains(nouns, t) {
			return true
		}
	}
	return false
}

func larkKeyHasShareChat(tokens []string) bool {
	for i, t := range tokens {
		if t != "share" {
			continue
		}
		for _, u := range tokens[i+1:] {
			if u == "chat" || u == "card" || u == "message" {
				return true
			}
		}
	}
	return false
}

func larkKeyHasReadOrDelete(tokens []string) bool {
	for _, t := range tokens {
		switch t {
		case "list", "get", "detail", "details", "query", "search", "info", "retrieve", "read",
			"count", "status", "mget", "export", "preview", "check",
			"delete", "remove", "trash", "recall", "destroy":
			return true
		}
	}
	return false
}

// withoutLarkSendAlwaysKeys drops every outbound-send session key. The returned slice is a new slice when anything
// was removed so the caller's card/key array is never mutated.
func withoutLarkSendAlwaysKeys(keys []string) []string {
	kept := make([]string, 0, len(keys))
	removed := false
	for _, k := range keys {
		if larkSendAlwaysKey(k) {
			removed = true
			continue
		}
		kept = append(kept, k)
	}
	if !removed {
		return keys
	}
	return kept
}

// cardHasLarkSendAlwaysKey reports whether a card still carries an outbound-send session key. Such a card can never
// be auto-answered from an Always grant: doing so on the strength of its other keys would release the send too.
func cardHasLarkSendAlwaysKey(keys []string) bool {
	return slices.ContainsFunc(keys, larkSendAlwaysKey)
}
