package config

import (
	"net/url"
	"strings"
)

// redacted replaces a credential in printed config.
const redacted = "xxxxx"

// redact hides the credential in s, a field tagged secret:"true", so
// --print-config (and the agent tools that run it) can show the config
// without the secrets in it. In URLs (comma-separated lists too) and DSNs
// such as user:password@tcp(host)/db only the password is replaced, so
// the host is still visible; any other non-empty value is replaced whole.
func redact(s string) string {
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ",")
	for i, p := range parts {
		parts[i] = redactOne(p)
	}
	return strings.Join(parts, ",")
}

func redactOne(s string) string {
	if u, err := url.Parse(s); err == nil && u.Scheme != "" && u.Host != "" {
		if _, has := u.User.Password(); has {
			return u.Redacted()
		}
		return s
	}
	at := strings.LastIndex(s, "@")
	if at < 0 {
		return redacted
	}
	if colon := strings.Index(s[:at], ":"); colon >= 0 {
		return s[:colon+1] + redacted + s[at:]
	}
	return s
}
