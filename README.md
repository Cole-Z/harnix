# harnix

[![CI](https://github.com/Cole-Z/harnix/actions/workflows/ci.yml/badge.svg)](https://github.com/Cole-Z/harnix/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![CGO](https://img.shields.io/badge/CGO-disabled-success)](https://github.com/Cole-Z/harnix)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey)](https://github.com/Cole-Z/harnix)

**Minimal, cross-platform, vendor-agnostic AI agent harness in pure Go.**

One static binary. Deterministic budgets. Local metrics. MCP + CLI-agent + A2A bridges. Zero API keys required to demo.

```bash
harnix run --mock "What is this repo?"
harnix trace <run-id>
harnix diff <runA> <runB>
harnix stats
```

---

## Why harnix?

Most agent “frameworks” ship a kitchen sink. Harnix is the opposite: a **small, boss-ready harness** that you can actually read, audit, and embed.

| You get | You don’t get |
|---------|----------------|
| Static `CGO_ENABLED=0` binary | RAG / vector DBs |
| OpenAI · Anthropic · Gemini · mock | Workflow DAG DSLs |
| Tool policy + hard budgets | Web dashboard servers |
| Local SQLite metrics + optional OTLP | Vendor lock-in |
| MCP / CLI-agent / A2A peers | Surprise dependencies |

## Architecture

```mermaid
flowchart LR
  CLI[harnix CLI / SDK] --> H[Harness state machine]
  H --> P[Provider stream]
  P --> OAI[openai-compatible]
  P --> ANT[anthropic]
  P --> GEM[google]
  P --> MOCK[mock]
  H --> T[Tools kernel]
  T --> SH[shell]
  T --> RD[read]
  T --> PT[patch]
  T --> SE[search]
  H --> POL[Policy / Budget / Loop]
  H --> CK[Checkpoint events.jsonl + state.json]
  H --> M[metrics.db / OTLP]
  CLI --> C[connect]
  C --> MCP[MCP stdio/HTTP]
  C --> CLIAG[CLI-agent JSONL]
  C --> A2A[A2A/ACP JSON-RPC]
```

**Loop:** `Model → Tool(s) → Policy/Budget → Checkpoint` until done, fail, or trip (exit `3`).

## 30-second zero-key quickstart

```bash
# build
CGO_ENABLED=0 go install github.com/Cole-Z/harnix/cmd/harnix@latest
# or from source
CGO_ENABLED=0 go build -o harnix ./cmd/harnix

./harnix init
./harnix doctor
./harnix run --mock --no-tui "Summarize this repository"
./harnix trace "$(ls -1 .harnix/runs | head -1)"
./harnix run --mock --no-tui "Second pass for comparison"
./harnix diff "$(ls -1 .harnix/runs | sed -n '2p')" "$(ls -1 .harnix/runs | sed -n '1p')"
./harnix stats
```

### Sample output

```
$ harnix run --mock --no-tui "Summarize this repository"
I'll search the workspace for relevant files.
→ search
✓ search
Next I'll read the README.
→ read
✓ read
Harnix is a minimal, cross-platform AI agent harness in pure Go. Demo complete.
run=… status=done exit=0 cost=$0.000086

$ harnix doctor
ok    os/shell
      platform=linux/amd64 shell=bash/sh go=go1.22.x cgo=0
ok    workdir
ok    config
ok    api keys
      none set (mock provider available)

doctor finished in 12ms
```

## Install

**Go**

```bash
CGO_ENABLED=0 go install github.com/Cole-Z/harnix/cmd/harnix@latest
```

**Homebrew** (via goreleaser tap)

```bash
brew install Cole-Z/tap/harnix
```

**Scoop** (Windows)

```powershell
scoop bucket add cole-z https://github.com/Cole-Z/scoop-bucket
scoop install harnix
```

**Release binaries** — see [Releases](https://github.com/Cole-Z/harnix/releases) (linux/macOS/windows × amd64/arm64, SHA-256 checksums).

## CLI

| Command | Purpose |
|---------|---------|
| `harnix init` | Scaffold `harnix.yaml`, detect provider env vars |
| `harnix run [prompt]` | Interactive TUI on TTY; `--no-tui` / `--json`; `--provider` `--model` `--resume` `--mock` |
| `harnix trace <id>` | ASCII waterfall (latency, tokens, cost, backpressure savings) |
| `harnix diff <a> <b>` | Side-by-side run/model comparison |
| `harnix stats` | Aggregates; `--export json\|csv\|otlp` |
| `harnix connect` | Probe MCP / CLI-agent / A2A peers |
| `harnix serve` | Serve a profile over MCP/ACP/A2A |
| `harnix doctor` | ~1s health check |

Exit codes: **`0`** done · **`1`** fail · **`2`** config · **`3`** budget/loop.

## Configuration (`harnix.yaml`)

```yaml
version: "1"
provider:
  name: openai          # openai | anthropic | google | mock
  api_key: ${OPENAI_API_KEY}
  # base_url: https://openrouter.ai/api/v1
model: gpt-4o-mini
budgets:
  max_steps: 32
  max_tokens: 128000
  max_cost_usd: 1.0
  max_wall_s: 600
tools:
  allow: [read, search, shell, patch]
  ask: []
  deny: []
```

`${ENV_VAR}` expansion is built in. OpenAI-compatible base URLs cover OpenAI, xAI, OpenRouter, Ollama, vLLM, LM Studio.

## Providers

- **openai** — Chat Completions SSE; usage + cached/reasoning details when offered
- **anthropic** — Messages SSE; prompt caching beta + thinking/reasoning deltas
- **google** — Gemini `streamGenerateContent` SSE
- **mock** — Deterministic multi-step demo script (no keys)

## Tools & safety

- Kernel: `shell`, `read`, `patch`, `search`
- Windows PowerShell guard rejects bash-isms (`&&`, heredocs, …)
- Allow/ask/deny globs
- **Backpressure:** stdout/stderr >4 KiB → `.harnix/blobs/<sha256>` + head/tail preview

## Connect

- **MCP** — stdio + Streamable HTTP; **lazy `tool_search`** when >8 external tools
- **CLI-agent** — wrap Claude Code / Codex / OpenCode / Pi over JSONL under the same budgets
- **Subagent** — local stdio JSON handoff with inherited `trace_id`
- **A2A/ACP** — JSON-RPC peer client + `harnix serve`

## Metrics

Runs append to `.harnix/runs/<id>/events.jsonl` and checkpoint `state.json`.  
`harnix stats` indexes into `.harnix/metrics.db` (`modernc.org/sqlite`, still `CGO_ENABLED=0`).

Normalized fields: `input_tokens`, `cached_tokens`, `output_tokens`, `reasoning_tokens`,
`ttft_ms`, `latency_ms`, `cost_usd`, `raw_bytes` vs `context_bytes`, retries, tool errors.

Optional OTLP/HTTP JSON exporter (`gen_ai.*` spans) when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

## Embed (Go SDK)

```go
package main

import (
	"context"
	"fmt"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/pkg/sdk"
)

func main() {
	cfg := config.Default()
	cfg.Provider.Name = "mock"
	cfg.Model = "mock-demo"
	res, err := sdk.Run(context.Background(), "hello", sdk.Options{
		Config:   cfg,
		Provider: sdk.NewMockProvider(),
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(res.State.Status, res.ExitCode)
}
```

## Spec & examples

- Protocol: [`spec/protocol.md`](spec/protocol.md)
- Examples: [`examples/`](examples/) — single-agent, multi-agent, headless CI, mock comparison

## License

[MIT](LICENSE) · see [SECURITY.md](SECURITY.md) and [CONTRIBUTING.md](CONTRIBUTING.md)
