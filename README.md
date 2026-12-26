# harnix

[![CI](https://github.com/Cole-Z/harnix/actions/workflows/ci.yml/badge.svg)](https://github.com/Cole-Z/harnix/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![CGO](https://img.shields.io/badge/CGO-disabled-success)](https://github.com/Cole-Z/harnix)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey)](https://github.com/Cole-Z/harnix)

<p align="center">
  <img src="docs/assets/hero-banner.svg" alt="harnix — minimal cross-platform AI agent harness" width="100%"/>
</p>

**Minimal, cross-platform, vendor-agnostic AI agent harness in pure Go — plus a native Desktop Mission Control.**

One static binary. Persistent local daemon. Deterministic budgets. Local metrics. MCP + CLI-agent + A2A bridges. Zero API keys required to demo.

```bash
harnix daemon          # Mission Control backend (survives closing the window)
harnix run --mock "Summarize this repository"
```

---

## Desktop App (v2)

<p align="center">
  <img src="docs/assets/desktop/studio-dark.jpg" alt="Harnix Desktop Studio — dark mode with blocked approval" width="100%"/>
</p>

**Harnix Desktop** is a standalone Tauri v2 + React app: Spaces with workspace trust, continuous multi-turn chats, subscription CLI backends (Claude Code / Codex / Gemini — no API key), guided setup, voice dictation, compare mode, 1-click tool approvals, Connections, Observability (trace / diff / replay), and Guardrails — all talking to a persistent `harnix daemon` over a hardened loopback REST + SSE API.

| Dark · Studio + approval | Light · Studio |
|--------------------------|----------------|
| <img src="docs/assets/desktop/studio-dark.jpg" alt="Studio dark"/> | <img src="docs/assets/desktop/studio-light.jpg" alt="Studio light"/> |

| Connections | Observability |
|-------------|----------------------|
| <img src="docs/assets/desktop/connections.jpg" alt="Connections"/> | <img src="docs/assets/desktop/observability.jpg" alt="Observability"/> |

### Run Desktop

Packaged `.dmg` / `.msi` / `.AppImage` builds bundle the `harnix` daemon next to the app binary, so a first launch can start Mission Control with no separate CLI install.

#### macOS First Launch

Until Apple notarization is added, Gatekeeper / Chrome quarantine may show *“Harnix Desktop is damaged and can’t be opened.”* That usually means the quarantine flag — not a corrupt download. Clear it once:

```bash
xattr -cr "/Applications/Harnix Desktop.app"
```

Then open the app again from Applications (or right-click → Open the first time).

For local development:

```bash
# terminal A — persistent daemon (writes ~/.harnix/daemon.json with addr + token)
CGO_ENABLED=0 go build -o harnix ./cmd/harnix
./harnix daemon --addr 127.0.0.1:17432
# token lives only in ~/.harnix/daemon.json (0o600) — not printed to stderr

# terminal B — UI (browser or Tauri)
cd desktop
npm install
TOKEN=$(python3 -c "import json,os; print(json.load(open(os.path.expanduser('~/.harnix/daemon.json')))['token'])")
VITE_HARNIX_ADDR=http://127.0.0.1:17432 VITE_HARNIX_TOKEN=$TOKEN npm run dev
# native shell (auto-discovers daemon via Tauri ensure_daemon): npm run tauri dev
```

Agents keep running inside the daemon when you close the window. Blocked (`ask`) tools pause cleanly until you Approve / Allow session / Deny in the UI.

---

## Why harnix?

Most agent “frameworks” ship a kitchen sink. Harnix is the opposite: a **small, boss-ready harness** that you can actually read, audit, and embed — with an optional high-craft desktop for vibe coders who shouldn’t need to memorize `-m` flags.

| You get | You don’t get |
|---------|----------------|
| Static `CGO_ENABLED=0` binary | RAG / vector DBs |
| Native Desktop Mission Control | Cloud SaaS lock-in |
| OpenAI · Anthropic · Gemini · mock | Workflow DAG DSLs |
| Tool policy + hard budgets | Surprise dependencies |
| Local SQLite metrics + optional OTLP | Vendor lock-in |
| MCP / CLI-agent / A2A peers | Hand-edited YAML for every MCP toggle |

## Architecture

<p align="center">
  <img src="docs/assets/architecture.svg" alt="harnix architecture diagram" width="100%"/>
</p>

**Loop:** `Model → Tool(s) → Policy/Budget → Checkpoint` until done, fail, or trip (exit `3`).  
Runs are **event-sourced**: every step appends to `events.jsonl`; `harnix replay` folds Seq-ordered events back into state.

## 30-second zero-key quickstart

```bash
# build
CGO_ENABLED=0 go install github.com/Cole-Z/harnix/cmd/harnix@latest
# or from source
CGO_ENABLED=0 go build -o harnix ./cmd/harnix

./harnix init
./harnix doctor
./harnix run --mock --no-tui "Summarize this repository"
./harnix trace latest
./harnix replay latest
./harnix run --mock --no-tui "Second pass for comparison"
./harnix diff prev latest
./harnix stats
```

### Sample session

<p align="center">
  <img src="docs/assets/tui-demo.svg" alt="harnix mock demo session" width="100%"/>
</p>

> Tip: regenerate the terminal GIF with [VHS](https://github.com/charmbracelet/vhs):  
> `vhs docs/assets/demo.tape` → `docs/assets/tui-demo.gif`

```
$ harnix run --mock --no-tui "Summarize this repository"
I'll search the workspace for relevant files.
→ search
✓ search
Harnix is a minimal, cross-platform AI agent harness in pure Go. Demo complete.
run=… status=done exit=0 cost=$0.000105

$ harnix trace latest
$ harnix replay latest
$ harnix doctor
ok    os/shell
ok    workdir
ok    config
ok    api keys
doctor finished in 12ms
```

## Install

**From source** (works today):

```bash
git clone https://github.com/Cole-Z/harnix && cd harnix
CGO_ENABLED=0 go build -o harnix ./cmd/harnix
```

```powershell
git clone https://github.com/Cole-Z/harnix; cd harnix
$env:CGO_ENABLED=0; go build -o harnix.exe ./cmd/harnix
```

**Homebrew, Scoop, and GitHub Releases** ship once `v0.1.0` is tagged. Until then, build from source — those package commands 404 before the first release.

```bash
# available after v0.1.0
brew install Cole-Z/tap/harnix
```

```powershell
# available after v0.1.0
scoop bucket add cole-z https://github.com/Cole-Z/scoop-bucket
scoop install harnix
```

## CLI

| Command | Purpose |
|---------|---------|
| `harnix init` | Scaffold `harnix.yaml`, detect provider env vars |
| `harnix auth login\|status\|logout` | Vendor credentials (OAuth PKCE or browser-assisted API keys) |
| `harnix run [prompt]` | TUI on TTY; `--voice` / `--voice-file`; `--no-tui` / `--json`; `--mock` `--yes` |
| `harnix voice` | Record or `--voice-file` → print transcript |
| `harnix trace <id\|latest\|prev>` | ASCII waterfall (latency, tokens, cost, backpressure) |
| `harnix replay <id\|latest>` | Fold event log → reconstructed state |
| `harnix diff <a\|prev> <b\|latest>` | Side-by-side run/model comparison |
| `harnix stats` | Aggregates; `--export json\|csv\|otlp` |
| `harnix connect` | Probe MCP / CLI-agent / A2A peers |
| `harnix serve` | Serve a profile over MCP/ACP/A2A (`--token` / `HARNIX_SERVE_TOKEN`) |
| `harnix daemon` | Persistent Mission Control API for Desktop (`~/.harnix/daemon.json`) |
| `harnix doctor` | Health check (keys, auth store, recorder, STT) |

**Run selectors:** `latest` = newest run, `prev` = second-newest.  
Exit codes: **`0`** done · **`1`** fail · **`2`** config · **`3`** budget/loop.

## Auth (`harnix auth`)

Credentials live in `~/.config/harnix/auth.json` (`0o700` dir, `0o600` file, atomic rename).  
Resolution order for `harnix run`: **env var → auth store → Google ADC** (when applicable).  
Stored `auth.json` credentials are sent only to the provider's official API host unless `--trust-config` is set. Custom `provider.base_url` values from a repo `harnix.yaml` do not receive those secrets by default.

| Vendor | Login method | Notes |
|--------|--------------|-------|
| **OpenRouter** | OAuth 2.0 **PKCE** + localhost callback | Exchanges code for an API key automatically — no copy-paste |
| **Google** | OAuth 2.0 **PKCE** (when `GOOGLE_OAUTH_CLIENT_ID` / `oauth:` in YAML is set); otherwise browser-assisted API key. Also detects Application Default Credentials under `~/.config/gcloud/` | Gemini still needs an API key or exchanged token |
| **OpenAI** | Browser-assisted **API key** | Opens the API-keys console; no-echo paste |
| **Anthropic** | Browser-assisted **API key** | Opens the console keys page; no-echo paste |
| **xAI / Grok** | Browser-assisted **API key** | Opens the xAI console; stores `base_url=https://api.x.ai/v1` |
| **Custom OIDC** | Generic OAuth2 PKCE (or device flow when `device_url` is set) | Configure under `oauth:` in `harnix.yaml` |

```bash
harnix auth login openrouter     # real PKCE
harnix auth login openai         # browser + paste key
harnix auth status               # secrets redacted
harnix auth logout openai
```

## Voice dictation (`harnix run --voice`)

Pure Go (`CGO_ENABLED=0`) — shells out to OS recorders, never links C audio libs.

- **Recorder:** auto-detects `sox`/`rec`, `ffmpeg`, or `arecord` (Linux); `sox`/`ffmpeg` (macOS); `ffmpeg` or Windows native WinMM via PowerShell. Stop with Enter. `--voice-file <path>` skips capture. `--mock` uses a fake recorder + mock STT.
- **STT:** OpenAI Whisper / `gpt-4o-mini-transcribe`, any OpenAI-compatible `/audio/transcriptions` endpoint (`voice.stt_base_url`), or local `whisper.cpp` / `whisper` CLI (`voice.local_whisper_bin`).
- **TUI:** dictation stays on `--voice` / `--voice-file` (the live TUI does not capture audio).

```bash
harnix run --voice --mock
harnix run --voice-file ./note.wav
harnix voice --mock
```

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
voice:
  stt_provider: openai          # openai | local | mock
  stt_model: whisper-1          # or gpt-4o-mini-transcribe
  # stt_base_url: https://api.openai.com/v1
  # stt_api_key: ${OPENAI_API_KEY}
  # local_whisper_bin: whisper-cli
  recorder: auto                # auto | sox | ffmpeg | arecord | windows | mock
# oauth:                        # optional generic / Google PKCE clients
#   - name: google
#     auth_url: https://accounts.google.com/o/oauth2/v2/auth
#     token_url: https://oauth2.googleapis.com/token
#     client_id: ${GOOGLE_OAUTH_CLIENT_ID}
#     scopes: ["https://www.googleapis.com/auth/cloud-platform"]
#   - name: corp
#     device_url: https://idp.example.com/device
#     token_url: https://idp.example.com/token
#     client_id: ${CORP_OAUTH_CLIENT_ID}
```

`${ENV_VAR}` expansion is built in. OpenAI-compatible base URLs cover OpenAI, xAI, OpenRouter, Ollama, vLLM, LM Studio.

## Providers

- **openai** — Chat Completions SSE; usage + cached/reasoning details when offered
- **anthropic** — Messages SSE; prompt caching beta + coalesced tool results + thinking deltas
- **google** — Gemini `streamGenerateContent` SSE (`x-goog-api-key` header)
- **mock** — Deterministic multi-step demo script (no keys)

## Tools & safety

- Kernel: `shell`, `read`, `patch`, `search`
- Path safety: `EvalSymlinks` + workdir jail; `..foo` filenames allowed; `../` escapes blocked
- Windows PowerShell guard rejects bash-isms (`&&`, heredocs, …)
- Shell timeouts kill the **process tree**
- Allow/ask/deny globs (`--yes` auto-approves ask)
- Secret redaction on logs/errors (`sk-…`, `AIza…`, URL `key=` query params)
- **Backpressure:** stdout/stderr >4 KiB → `.harnix/blobs/<sha256>` + head/tail preview
- **Patch:** multi-hunk unified diffs + search/replace markers

## Connect

- **MCP** — stdio + Streamable HTTP; **lazy `tool_search`** when >8 external tools
- **CLI-agent** — wrap Claude Code / Codex / OpenCode / Pi over JSONL under the same budgets
- **Subagent** — local stdio JSON handoff with inherited `trace_id`
- **A2A/ACP** — JSON-RPC peer client + `harnix serve`
- **Unified router** — built-in tools and remote peers share one policy/budget surface

## Metrics

Runs append to `.harnix/runs/<id>/events.jsonl` and checkpoint `state.json`.  
`harnix stats` indexes into `.harnix/metrics.db` (`modernc.org/sqlite`, still `CGO_ENABLED=0`).

Normalized fields: `input_tokens`, `cached_tokens`, `output_tokens`, `reasoning_tokens`,
`ttft_ms`, `latency_ms`, `cost_usd`, `raw_bytes` vs `context_bytes`, retries, tool errors.

Optional OTLP/HTTP JSON exporter (`gen_ai.*` span trees) when `OTEL_EXPORTER_OTLP_ENDPOINT` is set.

## Embed (Go SDK)

Public API lives in `pkg/sdk` — **no `internal/` imports required**.

```go
package main

import (
	"context"
	"fmt"

	"github.com/Cole-Z/harnix/pkg/sdk"
)

func main() {
	cfg := sdk.DefaultConfig()
	cfg.WorkDir = "."
	res, err := sdk.Run(context.Background(), "hello", cfg, sdk.WithProvider(sdk.NewMockProvider()))
	if err != nil {
		panic(err)
	}
	fmt.Println(res.Status, res.ExitCode)
}
```

## Spec & examples

- Protocol: [`spec/protocol.md`](spec/protocol.md)
- Examples: [`examples/`](examples/) — single-agent, multi-agent, headless CI, mock comparison
- Visual assets: [`docs/assets/`](docs/assets/) — hero, architecture, TUI demo SVG, VHS tape

## License

[MIT](LICENSE) · see [SECURITY.md](SECURITY.md) and [CONTRIBUTING.md](CONTRIBUTING.md)
