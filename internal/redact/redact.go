// Package redact scrubs potential secrets from evidence before it
// leaves the machine, e.g. in the prompt vigild sends to Nexus.
// Over-redacting is fine: a wrong `[REDACTED]` costs the model a little
// context, a leaked key costs the VPS everything.
package redact

import "regexp"

var patterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// Credentials embedded in URLs: postgres://user:pass@host
	{regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://[^/@\s:]+:)([^@\s]+)(@)`), `${1}[REDACTED]${3}`},
	// key=value / key: value assignments, env dumps and config lines
	{regexp.MustCompile(`(?i)\b((?:api[_-]?|access[_-]?|auth[_-]?|secret[_-]?|client[_-]?|fireworks[_-]?|openai[_-]?)?(?:key|token|secret|password|passwd|pwd|credential)s?)\s*([=:])\s*([^\s"']+)`), `${1}${2}[REDACTED]`},
	// Authorization: Bearer ...
	{regexp.MustCompile(`(?i)(bearer\s+)[a-z0-9._~+/-]+=*`), `${1}[REDACTED]`},
	// Well-known provider token shapes
	{regexp.MustCompile(`(?i)\b(?:fw_|sk-|sk_|pk-|pk_live_|rk_live_|ghp_|gho_|ghu_|github_pat_|xox[baprs]-)[a-z0-9_-]{8,}`), "[REDACTED]"},
	// AWS access key ids
	{regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "[REDACTED]"},
	// JWTs
	{regexp.MustCompile(`\beyJ[a-zA-Z0-9_-]{10,}\.[a-zA-Z0-9_-]{10,}\.[a-zA-Z0-9_-]{5,}`), "[REDACTED]"},
}

// Logs returns s with potential secrets replaced by [REDACTED], and how
// many replacements were made.
func Logs(s string) (string, int) {
	count := 0
	for _, p := range patterns {
		matches := p.re.FindAllStringIndex(s, -1)
		if len(matches) == 0 {
			continue
		}
		count += len(matches)
		s = p.re.ReplaceAllString(s, p.repl)
	}
	return s, count
}
