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

	"github.com/Cole-Z/harnix/internal/harness"
)

var otlpClient = &http.Client{Timeout: 15 * time.Second}

// ExportOTLP emits gen_ai.* parent/child span trees from run events.
func ExportOTLP(ctx context.Context, endpoint string, hs *harness.Store, rows []Row) error {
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

	var spans []map[string]any
	spanN := 0
	nextID := func() string {
		spanN++
		return fmt.Sprintf("%016x", spanN)
	}

	for _, r := range rows {
		traceID := strings.ReplaceAll(r.RunID, "-", "")
		if len(traceID) < 32 {
			traceID = fmt.Sprintf("%032s", traceID)
		}
		if len(traceID) > 32 {
			traceID = traceID[:32]
		}
		runSpan := nextID()
		start := r.StartedAt.UnixNano()
		if start == 0 {
			start = time.Now().UnixNano() - int64(r.LatencyMs)*int64(time.Millisecond)
		}
		end := start + int64(r.LatencyMs)*int64(time.Millisecond)
		if end <= start {
			end = start + int64(time.Millisecond)
		}
		spans = append(spans, map[string]any{
			"traceId": traceID, "spanId": runSpan, "name": "gen_ai.chat", "kind": 3,
			"startTimeUnixNano": fmt.Sprintf("%d", start), "endTimeUnixNano": fmt.Sprintf("%d", end),
			"attributes": []map[string]any{
				attrStr("gen_ai.system", r.Provider),
				attrStr("gen_ai.request.model", r.Model),
				attrStr("gen_ai.operation.name", "chat"),
				attrStr("harnix.run_id", r.RunID),
				attrStr("harnix.status", r.Status),
				attrInt("gen_ai.usage.input_tokens", int64(r.InputTokens)),
				attrInt("gen_ai.usage.output_tokens", int64(r.OutputTokens)),
				attrFloat("harnix.cost_usd", r.CostUSD),
			},
		})

		if hs != nil {
			evs, _, err := hs.LoadEvents(r.RunID)
			if err == nil {
				stepSpans := map[int]string{}
				toolStarts := map[string]time.Time{}
				for _, ev := range evs {
					switch ev.Type {
					case harness.EventStepStart:
						sid := nextID()
						stepSpans[ev.Step] = sid
						spans = append(spans, map[string]any{
							"traceId": traceID, "spanId": sid, "parentSpanId": runSpan,
							"name": "harnix.step", "kind": 3,
							"startTimeUnixNano": fmt.Sprintf("%d", ev.TS.UnixNano()),
							"endTimeUnixNano":   fmt.Sprintf("%d", ev.TS.UnixNano()+int64(time.Millisecond)),
							"attributes":        []map[string]any{attrInt("harnix.step", int64(ev.Step))},
						})
					case harness.EventModelDone:
						parent := stepSpans[ev.Step]
						if parent == "" {
							parent = runSpan
						}
						lat, _ := asInt64(ev.Payload["latency_ms"])
						sid := nextID()
						spans = append(spans, map[string]any{
							"traceId": traceID, "spanId": sid, "parentSpanId": parent,
							"name": "gen_ai.completion", "kind": 3,
							"startTimeUnixNano": fmt.Sprintf("%d", ev.TS.UnixNano()-lat*int64(time.Millisecond)),
							"endTimeUnixNano":   fmt.Sprintf("%d", ev.TS.UnixNano()),
						})
					case harness.EventToolStart:
						id, _ := ev.Payload["id"].(string)
						toolStarts[id] = ev.TS
					case harness.EventToolEnd:
						id, _ := ev.Payload["id"].(string)
						name, _ := ev.Payload["name"].(string)
						st := toolStarts[id]
						if st.IsZero() {
							st = ev.TS
						}
						parent := stepSpans[ev.Step]
						if parent == "" {
							parent = runSpan
						}
						sid := nextID()
						spans = append(spans, map[string]any{
							"traceId": traceID, "spanId": sid, "parentSpanId": parent,
							"name": "harnix.tool." + name, "kind": 3,
							"startTimeUnixNano": fmt.Sprintf("%d", st.UnixNano()),
							"endTimeUnixNano":   fmt.Sprintf("%d", ev.TS.UnixNano()),
							"attributes":        []map[string]any{attrStr("harnix.tool", name)},
						})
					}
				}
			}
		}
	}

	payload := map[string]any{
		"resourceSpans": []map[string]any{{
			"resource": map[string]any{"attributes": []map[string]any{attrStr("service.name", "harnix")}},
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
	resp, err := otlpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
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
