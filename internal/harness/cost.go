package harness

import (
	"sort"
	"strings"

	"github.com/Cole-Z/harnix/internal/provider"
)

// price is USD per 1M tokens.
type price struct {
	Input, Cached, CacheCreation, Output, Reasoning float64
}

// Bundled pricing table (approximate public list prices; update as needed).
var pricing = map[string]price{
	"gpt-4o":                   {Input: 2.50, Cached: 1.25, Output: 10.00},
	"gpt-4o-mini":              {Input: 0.15, Cached: 0.075, Output: 0.60},
	"o1":                       {Input: 15.00, Cached: 7.50, Output: 60.00, Reasoning: 60.00},
	"o3-mini":                  {Input: 1.10, Cached: 0.55, Output: 4.40, Reasoning: 4.40},
	"claude-sonnet-4-20250514": {Input: 3.00, Cached: 0.30, CacheCreation: 3.75, Output: 15.00},
	"claude-3-5-sonnet-latest": {Input: 3.00, Cached: 0.30, CacheCreation: 3.75, Output: 15.00},
	"claude-3-5-haiku-latest":  {Input: 0.80, Cached: 0.08, CacheCreation: 1.00, Output: 4.00},
	"gemini-2.0-flash":         {Input: 0.10, Cached: 0.025, Output: 0.40},
	"gemini-1.5-pro":           {Input: 1.25, Cached: 0.315, Output: 5.00},
	"mock-demo":                {Input: 0.10, Cached: 0.01, Output: 0.40, Reasoning: 0.40},
	"mock":                     {Input: 0.10, Cached: 0.01, Output: 0.40},
}

var pricingKeysByLen []string

func init() {
	pricingKeysByLen = make([]string, 0, len(pricing))
	for k := range pricing {
		pricingKeysByLen = append(pricingKeysByLen, k)
	}
	sort.Slice(pricingKeysByLen, func(i, j int) bool {
		if len(pricingKeysByLen[i]) != len(pricingKeysByLen[j]) {
			return len(pricingKeysByLen[i]) > len(pricingKeysByLen[j])
		}
		return pricingKeysByLen[i] < pricingKeysByLen[j]
	})
}

// CostOf estimates USD from usage. The second return is false when the model is unknown.
func CostOf(providerName, model string, u provider.Usage) (float64, bool) {
	p, ok := lookupPrice(model)
	if !ok {
		return 0, false
	}
	return bill(providerName, u, p), true
}

// DefaultCost estimates USD from usage using the bundled table (0 when unknown).
func DefaultCost(providerName, model string, u provider.Usage) float64 {
	c, ok := CostOf(providerName, model, u)
	if !ok {
		return 0
	}
	return c
}

func lookupPrice(model string) (price, bool) {
	if p, ok := pricing[model]; ok {
		return p, true
	}
	lower := strings.ToLower(model)
	for _, k := range pricingKeysByLen {
		if strings.HasPrefix(lower, strings.ToLower(k)) {
			return pricing[k], true
		}
	}
	return price{}, false
}

func bill(providerName string, u provider.Usage, p price) float64 {
	name := strings.ToLower(providerName)
	switch {
	case strings.Contains(name, "anthropic"):
		cost := float64(u.InputTokens)*p.Input/1e6 +
			float64(u.CachedTokens)*p.Cached/1e6 +
			float64(u.CacheCreationTokens)*p.CacheCreation/1e6 +
			float64(u.OutputTokens)*p.Output/1e6
		// Reasoning is included in Anthropic output token counts.
		return cost
	case strings.Contains(name, "openai"):
		billableInput := u.InputTokens - u.CachedTokens
		if billableInput < 0 {
			billableInput = 0
		}
		return float64(billableInput)*p.Input/1e6 +
			float64(u.CachedTokens)*p.Cached/1e6 +
			float64(u.OutputTokens)*p.Output/1e6
	default:
		billableInput := u.InputTokens - u.CachedTokens
		if billableInput < 0 {
			billableInput = 0
		}
		cost := float64(billableInput)*p.Input/1e6 +
			float64(u.CachedTokens)*p.Cached/1e6 +
			float64(u.OutputTokens)*p.Output/1e6
		if p.Reasoning > 0 {
			cost += float64(u.ReasoningTokens) * p.Reasoning / 1e6
		}
		return cost
	}
}
