package secrets

import (
	"errors"
	"strings"
	"testing"
)

func TestRedactAPIKeys(t *testing.T) {
	in := `Authorization: Bearer sk-abc1234567890 secret sk-ant-xyz987654321 key=AIzaSyDummyKeyValue12`
	out := Redact(in)
	if strings.Contains(out, "sk-abc") || strings.Contains(out, "sk-ant-xyz") || strings.Contains(out, "AIzaSy") {
		t.Fatalf("not redacted: %s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("expected placeholder: %s", out)
	}
}

func TestRedactURLQueryKey(t *testing.T) {
	in := "google http 401: https://generativelanguage.googleapis.com/v1beta/models/x:streamGenerateContent?alt=sse&key=SECRETKEY123"
	out := RedactError(errors.New(in))
	if strings.Contains(out, "SECRETKEY123") {
		t.Fatalf("key leaked: %s", out)
	}
}

func TestMaskEnvPlaceholder(t *testing.T) {
	if MaskEnvPlaceholder("${OPENAI_API_KEY}") != "${OPENAI_API_KEY}" {
		t.Fatal("placeholder changed")
	}
	if MaskEnvPlaceholder("sk-live-secret-value") != "${API_KEY}" {
		t.Fatal("raw secret should be masked")
	}
}
