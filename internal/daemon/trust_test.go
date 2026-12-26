package daemon

import (
	"testing"

	"github.com/Cole-Z/harnix/internal/config"
)

func TestNormalizeTrust(t *testing.T) {
	cases := map[string]string{
		"":           TrustUntrusted,
		"untrusted":  TrustUntrusted,
		"read_only":  TrustReadOnly,
		"read-only":  TrustReadOnly,
		"trusted":    TrustTrusted,
		"TRUSTED":    TrustTrusted,
		"bogus":      "",
	}
	for in, want := range cases {
		if got := normalizeTrust(in); got != want {
			t.Fatalf("normalizeTrust(%q)=%q want %q", in, got, want)
		}
	}
}

func TestPolicyForTrustReadOnlyDeniesMutating(t *testing.T) {
	base := config.ToolPolicy{
		Allow: []string{"read", "search", "shell", "patch"},
		Ask:   []string{},
		Deny:  []string{},
	}
	pol := policyForTrust(base, TrustReadOnly)
	if containsFold(pol.Allow, "shell") || containsFold(pol.Allow, "patch") {
		t.Fatalf("read_only must not allow shell/patch: %+v", pol)
	}
	if !containsFold(pol.Deny, "shell") || !containsFold(pol.Deny, "patch") {
		t.Fatalf("read_only must deny shell/patch: %+v", pol)
	}
	if !containsFold(pol.Allow, "read") {
		t.Fatalf("read_only should keep read: %+v", pol)
	}
}

func TestPolicyForTrustTrustedPassthrough(t *testing.T) {
	base := config.ToolPolicy{Allow: []string{"shell"}, Ask: []string{"patch"}, Deny: []string{}}
	pol := policyForTrust(base, TrustTrusted)
	if len(pol.Allow) != 1 || pol.Allow[0] != "shell" {
		t.Fatalf("trusted should pass through: %+v", pol)
	}
}
