# Security Policy

## Supported versions

| Version | Supported |
|---------|-----------|
| 0.1.x   | ✅        |

## Reporting a vulnerability

Please open a **private** security advisory on GitHub, or email the maintainer listed on the repository profile.

Do **not** file public issues for vulnerabilities that could enable:

- Arbitrary remote code execution beyond intentional `shell` tool use
- Escape from workspace path guards
- Credential leakage via logs/events

## Hardening notes

- Tool policy (`allow` / `ask` / `deny` globs) is enforced before execution.
- Workspace `read`/`patch`/`search` paths cannot escape `workdir`.
- Windows PowerShell rejects common bash-isms that would confuse operators.
- Tool output >4 KiB is spilled to content-addressed blobs to limit prompt injection surface from huge stdout.
- Budgets (`max_steps`, `max_tokens`, `max_cost_usd`, `max_wall_s`) and loop detection are hard stops (exit code `3`).
