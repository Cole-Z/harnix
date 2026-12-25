# Harnix Wire Protocol (v1)

Concise contracts for runs, events, peers, and embedding.

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Done |
| 1 | Fail (provider/tool/runtime) |
| 2 | Config error |
| 3 | Budget or loop trip |

## Run layout

```
.harnix/
  runs/<run-id>/
    events.jsonl   # append-only
    state.json     # compaction-safe checkpoint
  blobs/<sha256>   # spilled tool output
  metrics.db       # pure-Go SQLite index
```

## Event envelope

```json
{
  "ts": "2026-01-01T00:00:00Z",
  "type": "tool_end",
  "run_id": "…",
  "trace_id": "…",
  "step": 2,
  "payload": {}
}
```

Event types: `run_start`, `step_start`, `model_delta`, `model_done`, `tool_start`, `tool_end`,
`budget_trip`, `loop_detected`, `subagent_start`, `subagent_end`, `run_end`, `error`.

## Provider stream

Normalized `StreamEvent` types: `text_delta`, `reasoning_delta`, `tool_call_start`,
`tool_call_delta`, `tool_call_end`, `usage`, `done`, `error`.

Usage fields: `input_tokens`, `cached_tokens`, `output_tokens`, `reasoning_tokens`.

## Tool kernel

| Tool | Purpose |
|------|---------|
| `shell` | OS shell (PowerShell on Windows with bash-ism guard) |
| `read` | Read workspace file |
| `patch` | Unified diff / search-replace / create |
| `search` | Literal substring walk |

Outputs larger than 4 KiB spill to `.harnix/blobs/<sha256>` and return head/tail preview.

## MCP lazy schemas

When an MCP server exposes **more than 8 tools**, harnix defers full schemas and exposes a single
`tool_search` tool. Matching tools' schemas are returned for subsequent calls.

## Subagent handoff

```json
{
  "trace_id": "…",
  "parent_run_id": "…",
  "task": "…",
  "context": {},
  "budget": {"max_steps": 8, "max_cost_usd": 0.25}
}
```

## A2A / ACP

JSON-RPC 2.0 over HTTP. Methods: `health`, `initialize`, `message/send` (A2A), `session/prompt` (ACP).

## OTLP

When `OTEL_EXPORTER_OTLP_ENDPOINT` is set, `harnix stats --export otlp` posts OTLP/HTTP JSON
spans named `gen_ai.chat` with `gen_ai.*` attributes.
