package metrics

import (
	"fmt"
	"strings"
	"time"

	"github.com/Cole-Z/harnix/internal/harness"
)

// FormatTrace renders a crisp ASCII waterfall across steps, tools, and subagents.
func FormatTrace(st *harness.State, evs []harness.Event) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "run %s  provider=%s model=%s status=%s exit=%d\n",
		st.RunID, st.Provider, st.Model, st.Status, st.ExitCode)
	fmt.Fprintf(&sb, "cost=$%.6f  tokens in=%d cached=%d out=%d reason=%d  spilled_saved=%dB\n\n",
		st.TotalCost, st.TotalUsage.InputTokens, st.TotalUsage.CachedTokens,
		st.TotalUsage.OutputTokens, st.TotalUsage.ReasoningTokens, st.SpilledBytes)

	type span struct {
		label string
		start time.Time
		dur   time.Duration
		extra string
	}
	var spans []span
	var stepStart time.Time
	toolStarts := map[string]time.Time{}

	for _, ev := range evs {
		switch ev.Type {
		case harness.EventStepStart:
			stepStart = ev.TS
		case harness.EventModelDone:
			lat, _ := asInt64(ev.Payload["latency_ms"])
			tok := ""
			if u, ok := ev.Payload["usage"].(map[string]any); ok {
				tok = fmt.Sprintf(" in=%v out=%v", u["input_tokens"], u["output_tokens"])
			}
			cost, _ := ev.Payload["cost_usd"].(float64)
			spans = append(spans, span{
				label: fmt.Sprintf("step %d model", ev.Step),
				start: stepStart,
				dur:   time.Duration(lat) * time.Millisecond,
				extra: fmt.Sprintf("$%.6f%s", cost, tok),
			})
		case harness.EventToolStart:
			id, _ := ev.Payload["id"].(string)
			toolStarts[id] = ev.TS
		case harness.EventToolEnd:
			id, _ := ev.Payload["id"].(string)
			name, _ := ev.Payload["name"].(string)
			start := toolStarts[id]
			if start.IsZero() {
				start = ev.TS
			}
			raw, _ := asInt64(ev.Payload["raw_bytes"])
			ctxB, _ := asInt64(ev.Payload["context_bytes"])
			spilled, _ := ev.Payload["spilled"].(bool)
			extra := fmt.Sprintf("raw=%d ctx=%d", raw, ctxB)
			if spilled {
				extra += fmt.Sprintf(" saved=%dB", raw-ctxB)
			}
			if errStr, _ := ev.Payload["error"].(string); errStr != "" {
				extra += " ERR"
			}
			spans = append(spans, span{
				label: fmt.Sprintf("step %d tool:%s", ev.Step, name),
				start: start,
				dur:   ev.TS.Sub(start),
				extra: extra,
			})
		case harness.EventSubagentStart:
			spans = append(spans, span{label: fmt.Sprintf("step %d subagent", ev.Step), start: ev.TS})
		case harness.EventSubagentEnd:
			if len(spans) > 0 {
				spans[len(spans)-1].dur = ev.TS.Sub(spans[len(spans)-1].start)
			}
		}
	}

	maxLabel := 20
	for _, s := range spans {
		if len(s.label) > maxLabel {
			maxLabel = len(s.label)
		}
	}
	const barWidth = 40
	var maxDur time.Duration = 1
	for _, s := range spans {
		if s.dur > maxDur {
			maxDur = s.dur
		}
	}
	for _, s := range spans {
		n := int(float64(barWidth) * float64(s.dur) / float64(maxDur))
		if n < 1 && s.dur > 0 {
			n = 1
		}
		if n > barWidth {
			n = barWidth
		}
		bar := strings.Repeat("█", n) + strings.Repeat("░", barWidth-n)
		fmt.Fprintf(&sb, "%-*s |%s| %6.1fms  %s\n", maxLabel, s.label, bar, float64(s.dur.Microseconds())/1000.0, s.extra)
	}
	return sb.String()
}
