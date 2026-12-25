# Contributing to harnix

Thanks for helping keep harnix **minimal**. Before adding a dependency or feature, ask: does this belong in the harness kernel, or in a user tool/MCP server?

## Principles

1. **`CGO_ENABLED=0` forever** — pure Go only (including SQLite via `modernc.org/sqlite`).
2. **Anti-bloat** — no RAG/vector DBs, workflow DAG DSLs, or web dashboards in-tree.
3. **Deterministic harness** — budgets, loop detection, and exit codes are sacred.
4. **Cross-platform** — Windows PowerShell + Unix shells must both work; add tests.

## Dev loop

```bash
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -o harnix ./cmd/harnix
./harnix run --mock --no-tui "hello"
```

## PR checklist

- [ ] Tests for new behavior (unit + integration where applicable)
- [ ] `go test -race ./...` and `go vet ./...` clean
- [ ] Cross-compile smoke (`linux/amd64`, `darwin/arm64`, `windows/amd64`) when touching build tags or syscalls
- [ ] Docs / examples updated if CLI surface changes

## Style

- Idiomatic Go; packages under `internal/` stay unexported to consumers.
- Prefer small files and clear names over cleverness.
- Exhaustive switches over enums/unions with a `never`-style default where applicable.
