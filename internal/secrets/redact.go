// Package secrets redacts credentials and sensitive URLs from persisted/output text.
package secrets

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	bearerRE   = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-/=+]{8,}`)
	apiKeyRE   = regexp.MustCompile(`(?i)((?:api[_-]?key|x-api-key|x-goog-api-key|authorization)["'\s:=]+)([A-Za-z0-9._\-/=+]{8,})`)
	skRE       = regexp.MustCompile(`(?i)\b(sk-[A-Za-z0-9_\-]{8,}|sk-ant-[A-Za-z0-9_\-]{8,}|AIza[A-Za-z0-9_\-]{8,})\b`)
	queryKeyRE = regexp.MustCompile(`(?i)([?&](?:key|api_key|access_token|token)=)([^&\s"']+)`)
)

// Redact replaces common secret patterns with placeholders.
func Redact(s string) string {
	if s == "" {
		return s
	}
	out := s
	out = bearerRE.ReplaceAllString(out, `${1}[REDACTED]`)
	out = apiKeyRE.ReplaceAllString(out, `${1}[REDACTED]`)
	out = skRE.ReplaceAllString(out, `[REDACTED]`)
	out = queryKeyRE.ReplaceAllString(out, `${1}[REDACTED]`)
	out = redactURLUserinfo(out)
	return out
}

func redactURLUserinfo(s string) string {
	// Best-effort: scrub user:pass@ in URLs.
	re := regexp.MustCompile(`(https?://)([^/\s"']+)@`)
	return re.ReplaceAllStringFunc(s, func(m string) string {
		parts := re.FindStringSubmatch(m)
		if len(parts) != 3 {
			return m
		}
		return parts[1] + "[REDACTED]@"
	})
}

// RedactError returns an error string with secrets stripped and HTTP URLs sanitized.
func RedactError(err error) string {
	if err == nil {
		return ""
	}
	return RedactURL(Redact(err.Error()))
}

// RedactURL strips query secrets and credentials from URL-looking substrings.
func RedactURL(s string) string {
	re := regexp.MustCompile(`https?://[^\s"']+`)
	return re.ReplaceAllStringFunc(s, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return Redact(raw)
		}
		if u.User != nil {
			u.User = url.UserPassword("[REDACTED]", "")
		}
		q := u.Query()
		for _, k := range []string{"key", "api_key", "access_token", "token"} {
			if q.Has(k) {
				q.Set(k, "[REDACTED]")
			}
		}
		u.RawQuery = q.Encode()
		return u.String()
	})
}

// MaskEnvPlaceholder keeps ${ENV} form for configs that must not persist expanded secrets.
func MaskEnvPlaceholder(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if strings.HasPrefix(key, "${") && strings.HasSuffix(key, "}") {
		return key
	}
	// Looks like a raw secret — refuse to persist.
	if len(key) >= 8 {
		return "${API_KEY}"
	}
	return key
}
