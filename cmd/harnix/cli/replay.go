package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Cole-Z/harnix/internal/harness"
)

func replayCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "replay <run-id|latest>",
		Short: "Replay sequenced events for a run (event-sourced truth)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, _ := loadConfigOrDefault()
			store, err := openStore(cfg)
			if err != nil {
				return err
			}
			id, err := resolveRunID(store, args[0])
			if err != nil {
				return err
			}
			evs, corrupt, err := store.LoadEvents(id)
			if err != nil {
				return exitErr(1, fmt.Errorf("run not found — try: harnix trace latest"))
			}
			folded := harness.FoldState(evs)
			if jsonOut {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
					"run_id": id, "events": evs, "folded": folded, "corrupt_lines": len(corrupt),
				})
			}
			if len(corrupt) > 0 {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %d corrupt lines\n", len(corrupt))
			}
			fmt.Printf("replay %s  events=%d  folded_status=%s exit=%d\n\n", id, len(evs), folded.Status, folded.ExitCode)
			printReplay(evs)
			return nil
		},
	}
}

func printReplay(evs []harness.Event) {
	var delta strings.Builder
	flushDelta := func(seq int64, step int) {
		if delta.Len() == 0 {
			return
		}
		text := strings.Join(strings.Fields(delta.String()), " ")
		if len(text) > 96 {
			text = text[:96] + "…"
		}
		fmt.Printf("seq=%-4d %-16s step=%d  %s\n", seq, harness.EventModelDelta, step, text)
		delta.Reset()
	}
	var deltaSeq int64
	var deltaStep int
	for _, ev := range evs {
		if ev.Type == harness.EventModelDelta {
			if t, ok := ev.Payload["text"].(string); ok {
				if delta.Len() == 0 {
					deltaSeq = ev.Seq
					deltaStep = ev.Step
				}
				delta.WriteString(t)
			}
			continue
		}
		flushDelta(deltaSeq, deltaStep)
		name, _ := ev.Payload["name"].(string)
		if name != "" {
			fmt.Printf("seq=%-4d %-16s step=%d  tool=%s\n", ev.Seq, ev.Type, ev.Step, name)
			continue
		}
		fmt.Printf("seq=%-4d %-16s step=%d\n", ev.Seq, ev.Type, ev.Step)
	}
	flushDelta(deltaSeq, deltaStep)
}
