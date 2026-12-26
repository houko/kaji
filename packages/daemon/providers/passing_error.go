//go:build !js

package providers

// maxPassingErrorText bounds how much of an error is read, from its end: some agents fail with everything they wrote to stderr, and what ended the turn comes last.
const maxPassingErrorText = 1000

// IsPassingError reports whether a turn failed because the model's service was overloaded, broken or out of reach for a while, so the same request may well succeed later. A status decides over the wording, since the body of a refused login can say anything.
func IsPassingError(text string) bool {
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		switch code {
		case 408, 429, 500, 502, 503, 504, 529:
			return true
		}
		return code >= 520 && code <= 527
	}
	return matchesPassingErrorText(text)
}

// IsRefusedError reports whether a turn failed because the account is refused or the model does not exist, so only another model or account can go on.
func IsRefusedError(text string) bool {
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		return code >= 401 && code <= 404
	}
	return matchesRefusedErrorText(text)
}

func errLower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func isErrWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isErrSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

func hasFoldPrefixAt(s string, pos int, lower string) bool {
	if pos+len(lower) > len(s) {
		return false
	}
	for i := 0; i < len(lower); i++ {
		if errLower(s[pos+i]) != lower[i] {
			return false
		}
	}
	return true
}

func hasFoldWordAt(s string, pos int, lower string) bool {
	if pos > 0 && isErrWordByte(s[pos-1]) {
		return false
	}
	end := pos + len(lower)
	if end > len(s) || (end < len(s) && isErrWordByte(s[end])) {
		return false
	}
	for i := 0; i < len(lower); i++ {
		if errLower(s[pos+i]) != lower[i] {
			return false
		}
	}
	return true
}

// lastErrorStatus is the last HTTP status text quotes, or 0.
// Exact zero-alloc equivalent of:
// (?i)\b(?:status(?: code)?|api error|http(?:/[\d.]+)?|error(?: code)?)\s*[:=(]?\s*([45]\d\d)\b
func lastErrorStatus(text string) int {
	n := len(text)
	last := 0
	for i := 0; i < n; i++ {
		if i > 0 && isErrWordByte(text[i-1]) {
			continue
		}
		var j int
		switch errLower(text[i]) {
		case 's':
			if !hasFoldPrefixAt(text, i, "status") {
				continue
			}
			j = i + 6
			if hasFoldPrefixAt(text, j, " code") {
				j += 5
			}
		case 'a':
			if !hasFoldPrefixAt(text, i, "api error") {
				continue
			}
			j = i + 9
		case 'h':
			if !hasFoldPrefixAt(text, i, "http") {
				continue
			}
			j = i + 4
			if j < n && text[j] == '/' {
				k := j + 1
				for k < n && ((text[k] >= '0' && text[k] <= '9') || text[k] == '.') {
					k++
				}
				if k > j+1 {
					j = k
				}
			}
		case 'e':
			if !hasFoldPrefixAt(text, i, "error") {
				continue
			}
			j = i + 5
			if hasFoldPrefixAt(text, j, " code") {
				j += 5
			}
		default:
			continue
		}
		for j < n && isErrSpace(text[j]) {
			j++
		}
		if j < n && (text[j] == ':' || text[j] == '=' || text[j] == '(') {
			j++
			for j < n && isErrSpace(text[j]) {
				j++
			}
		}
		if j+3 <= n && (text[j] == '4' || text[j] == '5') &&
			text[j+1] >= '0' && text[j+1] <= '9' &&
			text[j+2] >= '0' && text[j+2] <= '9' &&
			(j+3 == n || !isErrWordByte(text[j+3])) {
			last = int(text[j]-'0')*100 + int(text[j+1]-'0')*10 + int(text[j+2]-'0')
			// Advance past the matched token (non-overlapping matches like FindAllStringSubmatch).
			i = j + 2
		}
	}
	return last
}

// matchesPassingErrorText matches passingErrorText in a single zero-alloc pass.
func matchesPassingErrorText(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		switch errLower(s[i]) {
		case 'o':
			if hasFoldPrefixAt(s, i, "overloaded") {
				return true
			}
		case 'h':
			if hasFoldPrefixAt(s, i, "high demand") {
				return true
			}
		case 'a':
			if hasFoldPrefixAt(s, i, "at capacity") {
				return true
			}
		case 't':
			if hasFoldPrefixAt(s, i, "temporarily unavailable") || hasFoldPrefixAt(s, i, "tls handshake timeout") {
				return true
			}
		case 's':
			if hasFoldPrefixAt(s, i, "service unavailable") ||
				hasFoldPrefixAt(s, i, "server had an error") ||
				hasFoldPrefixAt(s, i, "stream disconnected") ||
				hasFoldPrefixAt(s, i, "stream ended unexpectedly") ||
				hasFoldPrefixAt(s, i, "socket hang up") {
				return true
			}
		case 'b':
			if hasFoldPrefixAt(s, i, "bad gateway") {
				return true
			}
		case 'g':
			if hasFoldPrefixAt(s, i, "gateway time") {
				j := i + len("gateway time")
				if j < n && s[j] == '-' {
					j++
				}
				if hasFoldPrefixAt(s, j, "out") {
					return true
				}
			}
		case 'i':
			if hasFoldPrefixAt(s, i, "internal server error") || hasFoldPrefixAt(s, i, "i/o timeout") {
				return true
			}
		case 'c':
			if hasFoldPrefixAt(s, i, "connection ") {
				j := i + len("connection ")
				if hasFoldPrefixAt(s, j, "reset") ||
					hasFoldPrefixAt(s, j, "dropped") ||
					hasFoldPrefixAt(s, j, "lost") ||
					hasFoldPrefixAt(s, j, "error") ||
					hasFoldPrefixAt(s, j, "aborted") ||
					hasFoldPrefixAt(s, j, "timed out") {
					return true
				}
			} else if hasFoldPrefixAt(s, i, "could not resolve host") {
				return true
			}
		case 'f':
			if hasFoldPrefixAt(s, i, "fetch failed") {
				return true
			}
		case 'r':
			if hasFoldPrefixAt(s, i, "request timed out") {
				return true
			}
		case 'n':
			if hasFoldPrefixAt(s, i, "network is unreachable") ||
				hasFoldPrefixAt(s, i, "no route to host") ||
				hasFoldPrefixAt(s, i, "no such host") {
				return true
			}
		case 'e':
			if i == 0 || !isErrWordByte(s[i-1]) {
				if hasFoldWordAt(s, i, "econnreset") ||
					hasFoldWordAt(s, i, "etimedout") ||
					hasFoldWordAt(s, i, "enetdown") ||
					hasFoldWordAt(s, i, "enetunreach") ||
					hasFoldWordAt(s, i, "ehostunreach") ||
					hasFoldWordAt(s, i, "eai_again") ||
					hasFoldWordAt(s, i, "enotfound") {
					return true
				}
			}
		}
	}
	return false
}

// matchesRefusedErrorText matches refusedErrorText in a single zero-alloc pass.
func matchesRefusedErrorText(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		switch errLower(s[i]) {
		case 'i':
			if hasFoldPrefixAt(s, i, "invalid ") {
				j := i + len("invalid ")
				if hasFoldPrefixAt(s, j, "x-") {
					j += 2
				}
				if hasFoldPrefixAt(s, j, "api") {
					j += 3
					if j < n && (s[j] == '-' || s[j] == ' ') {
						j++
					}
					if hasFoldPrefixAt(s, j, "key") {
						return true
					}
				}
			} else if hasFoldPrefixAt(s, i, "incorrect api key") ||
				hasFoldPrefixAt(s, i, "issue with the selected model") {
				return true
			}
		case 'n':
			if hasFoldPrefixAt(s, i, "not logged in") {
				return true
			}
		case 'p':
			if hasFoldPrefixAt(s, i, "please run /login") || hasFoldPrefixAt(s, i, "permission_error") {
				return true
			}
		case 'l':
			if hasFoldPrefixAt(s, i, "log") {
				j := i + 3
				if j < n && s[j] == ' ' {
					j++
				}
				if hasFoldPrefixAt(s, j, "in again") {
					return true
				}
			}
		case 's':
			if hasFoldPrefixAt(s, i, "sign in again") {
				return true
			}
		case 'f':
			if hasFoldPrefixAt(s, i, "failed to authenticate") {
				return true
			}
		case 'a':
			if hasFoldPrefixAt(s, i, "authentication") {
				j := i + len("authentication")
				if j < n && (s[j] == '_' || s[j] == ' ') {
					if hasFoldPrefixAt(s, j+1, "error") || hasFoldPrefixAt(s, j+1, "failed") {
						return true
					}
				}
			}
		case 'u':
			if hasFoldWordAt(s, i, "unauthorized") || hasFoldPrefixAt(s, i, "unknown model") {
				return true
			}
		case 'm':
			if hasFoldPrefixAt(s, i, "model") {
				// model[^\n]{0,80}(?:not found|not exist|not supported|not available)
				// Bound scan by 80 UTF-8 runes (not bytes) and stop at '\n'.
				j := i + 5
				runes := 0
				for j < n && runes <= 80 && s[j] != '\n' {
					if errLower(s[j]) == 'n' && hasFoldPrefixAt(s, j, "not ") {
						k := j + 4
						if hasFoldPrefixAt(s, k, "found") ||
							hasFoldPrefixAt(s, k, "exist") ||
							hasFoldPrefixAt(s, k, "supported") ||
							hasFoldPrefixAt(s, k, "available") {
							return true
						}
					}
					if s[j] < 0x80 {
						j++
					} else {
						// Advance one UTF-8 rune.
						j++
						for j < n && (s[j]&0xc0) == 0x80 {
							j++
						}
					}
					runes++
				}
			}
		}
	}
	return false
}
