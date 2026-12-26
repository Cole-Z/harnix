package daemon

import (
	"fmt"
	"strings"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/subcli"
)

func normalizeTrust(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case TrustTrusted:
		return TrustTrusted
	case TrustReadOnly, "readonly", "read-only":
		return TrustReadOnly
	case TrustUntrusted, "":
		return TrustUntrusted
	default:
		return ""
	}
}

func spaceTrust(sp *Space) string {
	if sp == nil {
		return TrustUntrusted
	}
	t := normalizeTrust(sp.Trust)
	if t == "" {
		return TrustUntrusted
	}
	return t
}

func validateTrustValue(t string) (string, error) {
	n := normalizeTrust(t)
	if n == "" {
		return "", fmt.Errorf("trust must be untrusted|read_only|trusted")
	}
	return n, nil
}

// policyForTrust tightens tool policy based on workspace trust.
// Untrusted spaces must not reach tool execution (caller refuses the run).
func policyForTrust(base config.ToolPolicy, trust string) config.ToolPolicy {
	switch normalizeTrust(trust) {
	case TrustTrusted:
		return base
	case TrustReadOnly:
		// Allow read/search; deny mutating tools regardless of stored policy.
		deny := append([]string{}, base.Deny...)
		for _, t := range []string{"shell", "patch"} {
			if !containsFold(deny, t) {
				deny = append(deny, t)
			}
		}
		ask := make([]string, 0, len(base.Ask))
		for _, t := range base.Ask {
			if strings.EqualFold(t, "shell") || strings.EqualFold(t, "patch") {
				continue
			}
			ask = append(ask, t)
		}
		allow := make([]string, 0, len(base.Allow))
		for _, t := range base.Allow {
			if strings.EqualFold(t, "shell") || strings.EqualFold(t, "patch") {
				continue
			}
			allow = append(allow, t)
		}
		return config.ToolPolicy{Allow: allow, Ask: ask, Deny: deny}
	default:
		return config.ToolPolicy{
			Allow: []string{},
			Ask:   []string{},
			Deny:  []string{"shell", "read", "patch", "search", "mcp", "network"},
		}
	}
}

func containsFold(list []string, want string) bool {
	for _, s := range list {
		if strings.EqualFold(s, want) {
			return true
		}
	}
	return false
}

func toSubcliTrust(trust string) subcli.TrustLevel {
	switch normalizeTrust(trust) {
	case TrustTrusted:
		return subcli.TrustTrusted
	case TrustReadOnly:
		return subcli.TrustReadOnly
	default:
		return subcli.TrustUntrusted
	}
}
