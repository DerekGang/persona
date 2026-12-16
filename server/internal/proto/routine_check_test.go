package proto

import (
	"regexp"
	"strings"
	"testing"
)

func TestMatchWatchRegexTrailingEOL(t *testing.T) {
	anchored := regexp.MustCompile(`^(finished|failed)$`)
	multiline := regexp.MustCompile(`(?m)^finished$`)
	requiresNewline := regexp.MustCompile(`finished\n`)
	crLiteral := regexp.MustCompile(`finished\r\n`)

	for _, tc := range []struct {
		name string
		re   *regexp.Regexp
		out  string
		want bool
	}{
		// The issue's reproduction: ordinary commands end output with a line terminator.
		{"single line no terminator", anchored, "finished", true},
		{"trailing LF", anchored, "finished\n", true},
		{"trailing CRLF", anchored, "finished\r\n", true},
		{"repeated trailing LF", anchored, "finished\n\n", true},
		{"repeated trailing CRLF", anchored, "finished\r\n\r\n", true},
		{"failed alternative with LF", anchored, "failed\n", true},
		{"CR-only terminator", anchored, "finished\r", true},

		// Raw semantics stay exact: the pattern may already match the raw output.
		{"raw match preserved", anchored, "finished\n", true},
		{"explicit newline matches LF", requiresNewline, "finished\n", true},
		{"explicit newline still distinguishes no newline", requiresNewline, "finished", false},
		{"explicit CRLF literal matches CRLF raw", crLiteral, "finished\r\n", true},

		// (?m) anchors must reach interior lines, including CRLF output.
		{"multiline LF interior", multiline, "working\nfinished\nnext\n", true},
		{"multiline CRLF interior", multiline, "started\r\nfinished\r\nnext\r\n", true},
		{"multiline CRLF trailing", multiline, "done\r\nfinished\r\n", true},
		{"without multiline flag interior does not anchor", anchored, "working\nfinished\n", false},

		// Deliberately newline-shaped patterns keep their meaning.
		{"newline pattern on CRLF still requires a line break", requiresNewline, "finished\r\n", true},
		{"newline pattern rejects bare output", requiresNewline, "finished", false},

		// Non-matching output stays false on every fallback.
		{"unrelated output", anchored, "still running\n", false},
		{"anchored pattern rejects prefix text", anchored, "x finished\n", false},
		{"empty output", anchored, "", false},
		{"nil regex", nil, "finished\n", false},

		// Large bounded capture with the target at the end of an interior line.
		{"large output target at end", regexp.MustCompile(`(?m)^finished$`), strings.Repeat("noise\n", 20000) + "finished\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchWatchRegex(tc.re, []byte(tc.out)); got != tc.want {
				t.Fatalf("MatchWatchRegex(%q) = %v, want %v", tc.out, got, tc.want)
			}
		})
	}
}
