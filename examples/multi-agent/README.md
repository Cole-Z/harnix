# Multi-agent delegation

Terminal A — serve an A2A profile:

```bash
harnix serve --addr 127.0.0.1:7420 --profile researcher
```

Terminal B — probe the peer:

```bash
harnix connect --kind a2a --url http://127.0.0.1:7420/
harnix doctor
```
