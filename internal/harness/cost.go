package harness

import (
	"strings"

	"github.com/Cole-Z/harnix/internal/provider"
)

// price is USD per 1M tokens.
type price struct {
	Input, Cached, Output, Reasoning float64
}

// Bundled pricing table (approximate public list prices; update as needed).
var pricing = map[string]price{
	"gpt-4o":                    {Input: 2.50, Cached: 1.25, Output: 10.00},
	"gpt-4o-mini":               {Input: 0.15, Cached: 0.075, Output: 0.60},
	"o1":                        {Input: 15.00, Cached: 7.50, Output: 60.00, Reasoning: 60.00},
	"o3-mini":                   {Input: 1.10, Cached: 0.55, Output: 4.40, Reasoning: 4.40},
	"claude-sonnet-4-20250514":  {Input: 3.00, Cached: 0.30, Output: 15.00},
	"claude-3-5-sonnet-latest":  {Input: 3.00, Cached: 0.30, Output: 15.00},
	"claude-3-5-haiku-latest":   {Input: 0.80, Cached: 0.08, Output: 4.00},
	"gemini-2.0-flash":          {Input: 0.10, Cached: 0.025, Output: 0.40},
	"gemini-1.5-pro":            {Input: 1.25, Cached: 0.315, Output: 5.00},
	"mock-demo":                 {Input: 0.10, Cached: 0.01, Output: 0.40, Reasoning: 0.40},
	"mock":                      {Input: 0.10, Cached: 0.01, Output: 0.40},
}

// DefaultCost estimates USD from usage using the bundled table.
func DefaultCost(providerName, model string, u provider.Usage) float64 {
	p := lookupPrice(model)
	billableInput := u.InputTokens - u.CachedTokens
	if billableInput < 0 {
		billableInput = 0
	}
	cost := float64(billableInput)*p.Input/1e6 +
		float64(u.CachedTokens)*p.Cached/1e6 +
		float64(u.OutputTokens)*p.Output/1e6 +
		float64(u.ReasoningTokens)*p.Reasoning/1e6
	_ = providerName
	return cost
}

func lookupPrice(model string) price {
	if p, ok := pricing[model]; ok {
		return p
	}
	lower := strings.ToLower(model)
	for k, p := range pricing {
		if strings.Contains(lower, strings.ToLower(k)) || strings.Contains(strings.ToLower(k), lower) {
			return p
		}
	}
	// Generic fallback so metrics stay meaningful for unknown models.
	return price{Input: 1.0, Cached: 0.5, Output: 3.0, Reasoning: 3.0}
}
