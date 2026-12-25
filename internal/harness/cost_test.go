package harness

import (
	"testing"

	"github.com/Cole-Z/harnix/internal/provider"
)

func TestPricingDeterminism(t *testing.T) {
	u := provider.Usage{InputTokens: 1000, CachedTokens: 100, OutputTokens: 200, ReasoningTokens: 50}
	var first float64
	var firstOK bool
	for i := 0; i < 2000; i++ {
		c, ok := CostOf("openai", "gpt-4o-mini-2024-07-18", u)
		if i == 0 {
			first, firstOK = c, ok
		} else if c != first || ok != firstOK {
			t.Fatalf("nondeterministic at iter %d: %v/%v vs %v/%v", i, c, ok, first, firstOK)
		}
	}
	if !firstOK || first <= 0 {
		t.Fatalf("expected priced match, got %v ok=%v", first, firstOK)
	}
}

func TestUnknownModelNotEstimated(t *testing.T) {
	c, ok := CostOf("openai", "totally-unknown-model-xyz", provider.Usage{InputTokens: 10, OutputTokens: 10})
	if ok || c != 0 {
		t.Fatalf("unknown should be cost=0 estimated=false, got %v %v", c, ok)
	}
}

func TestAnthropicDoesNotDoubleCountCache(t *testing.T) {
	// Anthropic input already excludes cache reads.
	u := provider.Usage{InputTokens: 1000, CachedTokens: 500, CacheCreationTokens: 100, OutputTokens: 100}
	c, ok := CostOf("anthropic", "claude-sonnet-4-20250514", u)
	if !ok {
		t.Fatal("expected price")
	}
	// input*3 + cached*0.3 + creation*3.75 + output*15 per 1M
	want := 1000*3.0/1e6 + 500*0.3/1e6 + 100*3.75/1e6 + 100*15.0/1e6
	if c < want-1e-12 || c > want+1e-12 {
		t.Fatalf("got %v want %v", c, want)
	}
}

func TestOpenAIDoesNotBillReasoningTwice(t *testing.T) {
	u := provider.Usage{InputTokens: 1000, OutputTokens: 100, ReasoningTokens: 40}
	c, ok := CostOf("openai", "gpt-4o-mini", u)
	if !ok {
		t.Fatal("expected price")
	}
	// only input+output — reasoning already in output
	want := 1000*0.15/1e6 + 100*0.60/1e6
	if c < want-1e-12 || c > want+1e-12 {
		t.Fatalf("got %v want %v", c, want)
	}
}
