#!/usr/bin/env bash
# Host test of starlinkctl against a mock dish (gRPC h2c + gRPC-Web).
# Needs on the host: cc, libcurl with HTTP/2 (libcurl-devel / libcurl4-openssl-dev),
# python3 with grpcio, grpcio-tools, protobuf (a venv is created in $WORK).
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
WORK="${WORK:-/tmp/starlink-test}"
mkdir -p "$WORK"

echo "== build starlinkctl for the host"
make -s -C "$HERE/../src" clean
make -s -C "$HERE/../src" CFLAGS="-O1 -g -fsanitize=address,undefined" LDFLAGS="-fsanitize=address,undefined"
BIN="$WORK/starlinkctl"
cp "$HERE/../src/starlinkctl" "$BIN"
make -s -C "$HERE/../src" clean

echo "== python env"
if [ ! -x "$WORK/venv/bin/python" ]; then
	python3 -m venv "$WORK/venv"
	"$WORK/venv/bin/pip" -q install grpcio grpcio-tools protobuf
fi
PY="$WORK/venv/bin/python"
"$PY" -m grpc_tools.protoc -I"$HERE" --python_out="$WORK" "$HERE/mock_dish.proto"
cp "$HERE/mock_dish.py" "$HERE/check.py" "$WORK/"

pids=()
cleanup() { kill "${pids[@]}" 2>/dev/null || true; }
trap cleanup EXIT

start_mock() { # port web_port extra-args...
	local p=$1 w=$2
	shift 2
	(cd "$WORK" && exec "$PY" mock_dish.py --port "$p" --web-port "$w" "$@") >"$WORK/mock-$p.log" 2>&1 &
	pids+=($!)
	for _ in $(seq 50); do grep -q ready "$WORK/mock-$p.log" 2>/dev/null && return; sleep 0.1; done
	echo "mock on $p did not start"; cat "$WORK/mock-$p.log"; exit 1
}

start_mock 19200 19201
start_mock 19210 19211 --outage
start_mock 19220 19221 --fail

check() { # case, starlinkctl args...
	local c=$1
	shift
	"$BIN" "$@" >"$WORK/out.json" || true
	"$PY" "$WORK/check.py" "$c" <"$WORK/out.json" || { echo "output was:"; cat "$WORK/out.json"; exit 1; }
}

check status        -H 127.0.0.1 -p 19200 status
check status        -H 127.0.0.1 -w -p 19201 status
check status-outage -H 127.0.0.1 -p 19210 status
check history5      -H 127.0.0.1 -p 19200 history 5
check history5      -H 127.0.0.1 -w -p 19201 history 5
check history900    -H 127.0.0.1 -p 19200 history 900
check grpc-error    -H 127.0.0.1 -p 19220 status
check conn-error    -H 127.0.0.1 -p 1 -t 1 status
check map           -H 127.0.0.1 -p 19200 obstruction-map
check map           -H 127.0.0.1 -w -p 19201 obstruction-map

# actions change the mock's state
start_mock 19230 19231
check action-stow   -H 127.0.0.1 -p 19230 stow
check stowed        -H 127.0.0.1 -p 19230 status
check action-unstow -H 127.0.0.1 -p 19230 unstow
check unstowed      -H 127.0.0.1 -p 19230 status
check action-reboot -H 127.0.0.1 -p 19230 reboot
check rebooted      -H 127.0.0.1 -p 19230 status

# monitor: state changes -> events.json, status.json, hook
start_mock 19240 19241 --sequence
MON="$WORK/mon"
rm -rf "$MON"
cat >"$WORK/hook.sh" <<'EOF'
#!/bin/sh
echo "$1|$2|$STARLINK_EVENT" >> "$(dirname "$0")/hook.log"
EOF
chmod +x "$WORK/hook.sh"
rm -f "$WORK/hook.log"
# (forked hook children trip LeakSanitizer's ptrace check in WSL - leaks are checked elsewhere)
ASAN_OPTIONS=detect_leaks=0 "$BIN" -H 127.0.0.1 -p 19240 -i 0 -c 3 -d "$MON" -x "$WORK/hook.sh" monitor
"$PY" "$WORK/check.py" events-seq <"$MON/events.json" || { cat "$MON/events.json"; exit 1; }
"$PY" "$WORK/check.py" unstowed <"$MON/status.json"
sleep 0.5 # hooks run asynchronously
grep -q '^outage_start|OBSTRUCTED|outage_start$' "$WORK/hook.log" || { echo "hook log:"; cat "$WORK/hook.log"; exit 1; }
echo "PASS monitor hook"

rm -rf "$MON"
ASAN_OPTIONS=detect_leaks=0 "$BIN" -H 127.0.0.1 -p 1 -t 1 -i 0 -c 2 -d "$MON" monitor
"$PY" "$WORK/check.py" events-unreachable <"$MON/events.json" || { cat "$MON/events.json"; exit 1; }
"$PY" "$WORK/check.py" status-cache-error <"$MON/status.json"

# raw-status must be the exact protobuf the dish sent
"$BIN" -H 127.0.0.1 -p 19200 raw-status >"$WORK/raw.bin"
"$PY" - "$WORK/raw.bin" "$WORK" <<'EOF'
import sys
sys.path.insert(0, sys.argv[2])
import mock_dish_pb2 as pb
r = pb.Response.FromString(open(sys.argv[1], "rb").read())
assert r.dish_get_status.pop_ping_latency_ms == 38.75
print("PASS raw-status")
EOF
echo "ALL TESTS PASSED"
