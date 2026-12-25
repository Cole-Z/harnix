# Single-agent example

```bash
cd examples/single-agent
harnix run --mock --no-tui "Summarize this repo"
harnix trace $(ls -1 ../../.harnix/runs | head -1)
```
