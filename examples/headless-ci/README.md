# Headless CI

```bash
harnix run --mock --json "CI smoke" > events.ndjson
test "${PIPESTATUS[0]}" -eq 0 || exit 1
harnix stats --export json --out stats.json
```

Exit codes: `0` done, `1` fail, `2` config, `3` budget/loop.
