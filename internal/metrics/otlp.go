package metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

// ExportOTLP emits gen_ai.* spans as OTLP/HTTP JSON when
// OTEL_EXPORTER_OTLP_ENDPOINT is set (or endpoint override provided).
func ExportOTLP(ctx context.Context, endpoint string, rows []Row) error {
	if endpoint == "" {
		endpoint = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	}
	if endpoint == "" {
		return fmt.Errorf("OTEL_EXPORTER_OTLP_ENDPOINT not set")
	}
	endpoint = strings.TrimRight(endpoint, "/")
	url := endpoint
	if !strings.Contains(endpoint, "/v1/traces") {
		url = endpoint + "/v1/traces"
	}

	spans := make([]map[string]any, 0, len(rows))
	now := time.Now().UnixNano()
	for i, r := range rows {
		start := r.StartedAt.UnixNano()
		if start == 0 {
			start = now - int64(r.LatencyMs)*int64(time.Millisecond)
		}
		end := start + int64(r.LatencyMs)*int64(time.Millisecond)
		if end <= start {
			end = start + int64(time.Millisecond)
		}
		spans = append(spans, map[string]any{
			"traceId":           fmt.Sprintf("%032x", i+1),
			"spanId":            fmt.Sprintf("%016x", i+1),
			"name":              "gen_ai.chat",
			"kind":              3, // CLIENT
			"startTimeUnixNano": fmt.Sprintf("%d", start),
			"endTimeUnixNano":   fmt.Sprintf("%d", end),
			"attributes": []map[string]any{
				attrStr("gen_ai.system", r.Provider),
				attrStr("gen_ai.request.model", r.Model),
				attrStr("gen_ai.operation.name", "chat"),
				attrStr("harnix.run_id", r.RunID),
				attrStr("harnix.status", r.Status),
				attrInt("gen_ai.usage.input_tokens", int64(r.InputTokens)),
				attrInt("gen_ai.usage.output_tokens", int64(r.OutputTokens)),
				attrInt("harnix.usage.cached_tokens", int64(r.CachedTokens)),
				attrInt("harnix.usage.reasoning_tokens", int64(r.ReasoningTokens)),
				attrFloat("harnix.cost_usd", r.CostUSD),
				attrInt("harnix.ttft_ms", r.TTFTMs),
				attrInt("harnix.raw_bytes", r.RawBytes),
				attrInt("harnix.context_bytes", r.ContextBytes),
				attrInt("harnix.tool_errors", int64(r.ToolErrors)),
			},
		})
	}
	payload := map[string]any{
		"resourceSpans": []map[string]any{{
			"resource": map[string]any{
				"attributes": []map[string]any{
					attrStr("service.name", "harnix"),
				},
			},
			"scopeSpans": []map[string]any{{
				"scope": map[string]any{"name": "harnix", "version": "0.1.0"},
				"spans": spans,
			}},
		}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if h := os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"); h != "" {
		for _, part := range strings.Split(h, ",") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) == 2 {
				req.Header.Set(kv[0], kv[1])
			}
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("otlp export http %d", resp.StatusCode)
	}
	return nil
}

func attrStr(k, v string) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
}
func attrInt(k string, v int64) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"intValue": fmt.Sprintf("%d", v)}}
}
func attrFloat(k string, v float64) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"doubleValue": v}}
}
