package driver

import "regexp"

// secretInLog matches a value that looks like a password, token or key
// written next to its name, and a bearer token. It is a filter for lines
// shown to the person or saved by them, not a promise that a line holds
// no secret.
var secretInLog = regexp.MustCompile(`(?i)(password|passwd|passcode|token|secret|api[_-]?key|authorization)\s*([=:])\s*\S+|\bbearer\s+\S+`)

// RedactLogText hides values that look like passwords, tokens or keys.
// A second pass leaves the text as it is: the replacement does not
// introduce a new secret.
func RedactLogText(s string) string {
	return secretInLog.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) >= 7 && (m[0] == 'b' || m[0] == 'B') && (m[1] == 'e' || m[1] == 'E') {
			return "Bearer [redacted]"
		}
		loc := secretInLog.FindStringSubmatchIndex(m)
		if loc == nil || loc[2] < 0 {
			return "[redacted]"
		}
		name := m[loc[2]:loc[3]]
		sep := "="
		if loc[4] >= 0 {
			sep = m[loc[4]:loc[5]]
		}
		return name + sep + "[redacted]"
	})
}
