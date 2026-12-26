#!/usr/bin/env bash
# Live end-to-end verification of daemon + Mission Control API flows used by Desktop.
# Uses an isolated home for the daemon so it never touches the developer's real ~/.harnix.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORKDIR="$(mktemp -d /tmp/harnix-e2e-XXXXXX)"
REAL_HOME="${HOME}"
export HOME="$WORKDIR"
BIN="$ROOT/bin/harnix-e2e"
SPACE_DIR="$WORKDIR/project"
mkdir -p "$SPACE_DIR" "$HOME" "$ROOT/bin"
echo "hello from e2e" >"$SPACE_DIR/README.md"

cleanup() {
  if [[ -n "${DAEMON_PID:-}" ]] && kill -0 "$DAEMON_PID" 2>/dev/null; then
    kill "$DAEMON_PID" 2>/dev/null || true
    wait "$DAEMON_PID" 2>/dev/null || true
  fi
  # Do not delete GOPATH caches; only our isolated home.
  rm -rf "$WORKDIR"
}
trap cleanup EXIT

echo "==> building harnix sidecar"
# Build with the real HOME so Go module cache stays usable.
HOME="$REAL_HOME" CGO_ENABLED=0 go build -ldflags "-X github.com/Cole-Z/harnix/cmd/harnix/cli.Version=0.3.0" -o "$BIN" "$ROOT/cmd/harnix"

echo "==> starting daemon"
"$BIN" daemon --addr 127.0.0.1:0 >/tmp/harnix-e2e-daemon.log 2>&1 &
DAEMON_PID=$!

DISC=""
for _ in $(seq 1 80); do
  if [[ -f "$HOME/.harnix/daemon.json" ]]; then
    DISC="$HOME/.harnix/daemon.json"
    break
  fi
  sleep 0.1
done
[[ -n "$DISC" ]] || { echo "daemon.json missing"; cat /tmp/harnix-e2e-daemon.log; exit 1; }

ADDR="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["addr"])' "$DISC")"
TOKEN="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["token"])' "$DISC")"
VER="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("version",""))' "$DISC")"
BASE="http://$ADDR"
auth() { curl -fsS -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" "$@"; }

echo "daemon addr=$ADDR version=$VER"

echo "==> health"
HEALTH="$(auth "$BASE/v1/health")"
echo "$HEALTH" | grep -q '"ok":true'
echo "$HEALTH" | grep -q '0.3'

echo "==> create space"
CREATE1="$(auth -d "{\"name\":\"Project\",\"path\":\"$SPACE_DIR\",\"trust\":\"untrusted\"}" "$BASE/v1/spaces")"
ID="$(echo "$CREATE1" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
TRUST="$(echo "$CREATE1" | python3 -c 'import json,sys; print(json.load(sys.stdin)["trust"])')"
[[ "$TRUST" == "untrusted" ]] || { echo "expected untrusted got $TRUST"; exit 1; }

echo "==> create same path again (must reuse)"
CODE="$(curl -sS -o /tmp/harnix-e2e-create2.json -w '%{http_code}' -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d "{\"name\":\"Project2\",\"path\":\"$SPACE_DIR/\"}" "$BASE/v1/spaces")"
[[ "$CODE" == "200" ]] || { echo "expected 200 reuse got $CODE"; cat /tmp/harnix-e2e-create2.json; exit 1; }
ID2="$(python3 -c 'import json; print(json.load(open("/tmp/harnix-e2e-create2.json"))["id"])')"
[[ "$ID" == "$ID2" ]] || { echo "duplicate space created $ID vs $ID2"; exit 1; }

echo "==> list spaces has exactly one for path"
LIST="$(auth "$BASE/v1/spaces")"
COUNT="$(echo "$LIST" | python3 -c 'import json,sys; p=sys.argv[1]; print(sum(1 for s in json.load(sys.stdin) if s["path"].rstrip("/")==p.rstrip("/")) )' "$SPACE_DIR")"
[[ "$COUNT" == "1" ]] || { echo "expected 1 space, got $COUNT"; echo "$LIST"; exit 1; }

echo "==> trust folder"
TRUSTED="$(auth -d '{"trust":"trusted"}' "$BASE/v1/spaces/$ID/trust")"
echo "$TRUSTED" | grep -q '"trust":"trusted"'

echo "==> trust persists across list"
LIST2="$(auth "$BASE/v1/spaces")"
echo "$LIST2" | python3 -c 'import json,sys; id=sys.argv[1]; spaces=json.load(sys.stdin); s=next(x for x in spaces if x["id"]==id); assert s["trust"]=="trusted", s' "$ID"

echo "==> read_only then back to trusted"
auth -d '{"trust":"read_only"}' "$BASE/v1/spaces/$ID/trust" | grep -q '"trust":"read_only"'
auth -d '{"trust":"trusted"}' "$BASE/v1/spaces/$ID/trust" | grep -q '"trust":"trusted"'

echo "==> untrusted refuses runs"
UNTRUST_DIR="$(mktemp -d /tmp/harnix-locked-XXXXXX)"
UNTRUST_ID="$(auth -d "{\"name\":\"Locked\",\"path\":\"$UNTRUST_DIR\",\"trust\":\"untrusted\"}" "$BASE/v1/spaces" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
RUN_CODE="$(curl -sS -o /tmp/harnix-e2e-run-bad.json -w '%{http_code}' -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" -d "{\"space_id\":\"$UNTRUST_ID\",\"provider\":\"mock\",\"model\":\"mock-demo\",\"prompt\":\"hi\"}" "$BASE/v1/runs")"
[[ "$RUN_CODE" != "201" ]] || { echo "untrusted run should fail"; exit 1; }

echo "==> studio mock chat (multi-turn)"
SESSION="$(python3 -c 'import uuid; print(uuid.uuid4())')"
RUN1="$(auth -d "{\"space_id\":\"$ID\",\"provider\":\"mock\",\"model\":\"mock-demo\",\"prompt\":\"turn one\",\"session_id\":\"$SESSION\"}" "$BASE/v1/runs")"
RID1="$(echo "$RUN1" | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')"
ST=""
for _ in $(seq 1 100); do
  ST="$(auth "$BASE/v1/runs" | python3 -c 'import json,sys; id=sys.argv[1]; runs=json.load(sys.stdin); r=next(x for x in runs if x["id"]==id); print(r["status"])' "$RID1")"
  [[ "$ST" == "done" || "$ST" == "error" || "$ST" == "canceled" ]] && break
  sleep 0.05
done
[[ "$ST" == "done" ]] || { echo "run1 status=$ST"; exit 1; }

RUN2="$(auth -d "{\"space_id\":\"$ID\",\"provider\":\"mock\",\"model\":\"mock-demo\",\"prompt\":\"turn two\",\"session_id\":\"$SESSION\"}" "$BASE/v1/runs")"
SID2="$(echo "$RUN2" | python3 -c 'import json,sys; print(json.load(sys.stdin)["session_id"])')"
[[ "$SID2" == "$SESSION" ]] || { echo "session mismatch"; exit 1; }

echo "==> connections / agents payload"
auth "$BASE/v1/connections" > /tmp/harnix-e2e-conn.json
python3 - <<'PY'
import json
c=json.load(open("/tmp/harnix-e2e-conn.json"))
subs=c.get("subscriptions") or []
ids={s["id"] for s in subs}
for need in ("claude","codex","gemini","opencode"):
    assert need in ids, f"missing subscription {need} in {ids}"
agents=c.get("agents") or []
assert all(a.get("id") not in {"claude","codex","gemini","opencode"} for a in agents), agents
print("subscriptions", sorted(ids))
print("agents", [a.get("id") for a in agents])
PY

echo "==> openrouter oauth_login returns login_argv"
OAUTH="$(auth -d '{"provider":"openrouter","action":"oauth_login","oauth":true}' "$BASE/v1/connections/provider")"
echo "$OAUTH" | python3 -c 'import json,sys; r=json.load(sys.stdin); assert r.get("login_argv"), r; assert "auth" in r["login_argv"] and "login" in r["login_argv"], r'

echo "==> seed v0.2-style duplicates and restart daemon (migration)"
python3 - <<PY
import json, pathlib
home="$HOME"
path=pathlib.Path(home)/".harnix"/"spaces.json"
data=json.loads(path.read_text())
dup_path="$SPACE_DIR"
data["spaces"].extend([
  {"id":"dup1","name":"Project","path":dup_path,"trust":"untrusted","default_provider":"mock","default_model":"mock-demo"},
  {"id":"dup2","name":"Project","path":dup_path+"/","trust":"read_only","default_provider":"mock","default_model":"mock-demo"},
])
path.write_text(json.dumps(data, indent=2))
print("seeded", len(data["spaces"]), "spaces")
PY
kill "$DAEMON_PID"
wait "$DAEMON_PID" 2>/dev/null || true
rm -f "$HOME/.harnix/daemon.json"
"$BIN" daemon --addr 127.0.0.1:0 >/tmp/harnix-e2e-daemon.log 2>&1 &
DAEMON_PID=$!
for _ in $(seq 1 80); do
  [[ -f "$HOME/.harnix/daemon.json" ]] && break
  sleep 0.1
done
ADDR="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["addr"])' "$HOME/.harnix/daemon.json")"
TOKEN="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["token"])' "$HOME/.harnix/daemon.json")"
BASE="http://$ADDR"
LIST3="$(auth "$BASE/v1/spaces")"
COUNT3="$(echo "$LIST3" | python3 -c 'import json,sys; p=sys.argv[1]; print(sum(1 for s in json.load(sys.stdin) if s["path"].rstrip("/")==p.rstrip("/")) )' "$SPACE_DIR")"
[[ "$COUNT3" == "1" ]] || { echo "migration failed, count=$COUNT3"; echo "$LIST3"; exit 1; }

echo
echo "ALL E2E CHECKS PASSED"
