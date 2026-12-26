//go:build !js

package providers

import (
	"regexp"
	"slices"
	"strconv"
)

// maxPassingErrorText bounds how much of an error is read, from its end: some agents fail with everything they wrote to stderr, and what ended the turn comes last.
const maxPassingErrorText = 1000

var (
	// errorStatusText reads the HTTP status an agent quotes: Claude Code's "API Error: 529 Overloaded", Codex's "unexpected status 503 Service Unavailable" and "last status: 429 Too Many Requests".
	errorStatusText = regexp.MustCompile(`(?i)\b(?:status(?: code)?|api error|http(?:/[\d.]+)?|error(?: code)?)\s*[:=(]?\s*([45]\d\d)\b`)
	// passingErrorText matches failures of the model's service or of the way to it that go away on their own. A refused connection is not among them: that is a local proxy that does not run or a wrong address.
	passingErrorText = regexp.MustCompile(`(?i)overloaded|high demand|at capacity|temporarily unavailable|service unavailable|bad gateway|gateway time-?out|internal server error|server had an error` +
		`|connection (?:reset|dropped|lost|error|aborted|timed out)|stream (?:disconnected|ended unexpectedly)|socket hang up|fetch failed|request timed out|i/o timeout|tls handshake timeout` +
		`|network is unreachable|no route to host|no such host|could not resolve host|\b(?:econnreset|etimedout|enetdown|enetunreach|ehostunreach|eai_again|enotfound)\b`)
	passingStatus = []int{408, 429, 500, 502, 503, 504, 529}
	// refusedErrorText matches an account that is not signed in or may not use the model, and a model the service does not have.
	refusedErrorText = regexp.MustCompile(`(?i)invalid (?:x-)?api[- ]?key|incorrect api key|not logged in|please run /login|log ?in again|sign in again|failed to authenticate|authentication[_ ](?:error|failed)|\bunauthorized\b|permission_error` +
		`|model[^\n]{0,80}(?:not found|not exist|not supported|not available)|unknown model|issue with the selected model`)
	refusedStatus = []int{401, 402, 403, 404}
)

// IsPassingError reports whether a turn failed because the model's service was overloaded, broken or out of reach for a while, so the same request may well succeed later. A status decides over the wording, since the body of a refused login can say anything.
func IsPassingError(text string) bool {
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		return slices.Contains(passingStatus, code) || code >= 520 && code <= 527
	}
	return passingErrorText.MatchString(text)
}

// IsRefusedError reports whether a turn failed because the account is refused or the model does not exist, so only another model or account can go on.
func IsRefusedError(text string) bool {
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		return slices.Contains(refusedStatus, code)
	}
	return refusedErrorText.MatchString(text)
}

// lastErrorStatus is the last HTTP status text quotes, or 0.
func lastErrorStatus(text string) int {
	m := errorStatusText.FindAllStringSubmatch(text, -1)
	if len(m) == 0 {
		return 0
	}
	code, _ := strconv.Atoi(m[len(m)-1][1])
	return code
}
