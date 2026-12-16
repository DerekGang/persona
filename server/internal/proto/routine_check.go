package proto

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
)

const MethodRoutineCheck = "routine.check"

// MethodWatchCheck is separate so an older node cannot return a partial observation.
const MethodWatchCheck = "watch.check"

const WatchCheckMaxTimeout = 120
const WatchCheckSummaryBytes = 2048
const WatchCheckConcurrency = 8
const WatchCheckRegexOutputBytes = 1 << 20
const WatchCheckMatchAnyMax = 32

const (
	RoutineCheckDefaultTimeout = 30
	RoutineCheckMaxTimeout     = 60
	RoutineCheckMaxCommand     = 4096
)

type RoutineCheckParams struct {
	Command    string   `json:"command"`
	Timeout    int      `json:"timeout_s"`
	Match      string   `json:"match,omitempty"`
	MatchAny   []string `json:"match_any,omitempty"`
	MatchRegex string   `json:"match_regex,omitempty"`
}

// ValidateWatchPatterns validates the optional matching modes before executing a command.
func ValidateWatchPatterns(match string, matchAny []string, matchRegex string) (*regexp.Regexp, error) {
	if len(match) > 2048 || len(matchAny) > WatchCheckMatchAnyMax || len(matchRegex) > 2048 {
		return nil, errors.New("watch patterns exceed the size limit")
	}
	if (match != "" && (len(matchAny) != 0 || matchRegex != "")) || (len(matchAny) != 0 && matchRegex != "") {
		return nil, errors.New("choose only one of match, match_any or match_regex")
	}
	for _, literal := range matchAny {
		if literal == "" || len(literal) > 2048 {
			return nil, errors.New("watch match_any entries must be nonempty literals of at most 2048 bytes")
		}
	}
	if matchRegex == "" {
		return nil, nil
	}
	re, err := regexp.Compile(matchRegex)
	if err != nil {
		return nil, fmt.Errorf("invalid watch match_regex %q: %w", matchRegex, err)
	}
	return re, nil
}

// MatchWatchRegex tests a compiled watch pattern against captured command output. The raw output is tried first so
// patterns that already match keep their exact semantics, including patterns that deliberately require a trailing
// newline. Ordinary CLI output ends with a line terminator that an unflagged RE2 $ does not cross, so a second pass
// removes trailing CR/LF bytes; a third pass normalizes CRLF/CR to LF for (?m) anchors against CRLF output.
func MatchWatchRegex(re *regexp.Regexp, output []byte) bool {
	if re == nil {
		return false
	}
	if re.Match(output) {
		return true
	}
	trimmed := bytes.TrimRight(output, "\r\n")
	if len(trimmed) < len(output) && re.Match(trimmed) {
		return true
	}
	if bytes.IndexByte(output, '\r') >= 0 {
		normalized := bytes.ReplaceAll(output, []byte("\r\n"), []byte("\n"))
		normalized = bytes.ReplaceAll(normalized, []byte("\r"), []byte("\n"))
		return re.Match(normalized)
	}
	return false
}

type RoutineCheckResult struct {
	ExitCode   int    `json:"exit_code"`
	Reason     string `json:"reason,omitempty"`
	OutputHash string `json:"output_hash,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Matched    bool   `json:"matched,omitempty"`
}
