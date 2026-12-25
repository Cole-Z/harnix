# Mock comparison

Zero-key A/B of two scripted runs:

```bash
harnix run --mock --no-tui "compare A"
# note run id A
harnix run --mock --no-tui "compare B"
# note run id B
harnix diff <runA> <runB>
harnix stats
```
