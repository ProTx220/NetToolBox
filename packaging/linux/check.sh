#!/bin/bash
# Checks an installed desktop package without a screen: the window opens, the page in it works (Quit is
# clicked there), and the program ends. Needs Xvfb and xdotool; for the automatic build.
set -euo pipefail

data=$(mktemp -d)
log=$data/log
export DISPLAY=:97
Xvfb $DISPLAY -screen 0 1500x950x24 > /dev/null 2>&1 &
screen=$!
app=
end() {
  [ -z "$app" ] || kill "$app" 2> /dev/null || true
  kill $screen 2> /dev/null || true
}
trap end EXIT
fail() {
  echo "$1"
  sed 's/token=.*/token=.../' "$log"
  exit 1
}
sleep 2

nettoolbox version
nettoolbox --data "$data/data" > "$log" 2>&1 &
app=$!

window=
for _ in $(seq 60); do
  window=$(xdotool search --onlyvisible --name '^NetToolBox$' 2> /dev/null | head -1) || true
  [ -z "$window" ] || break
  kill -0 $app 2> /dev/null || fail "it ended before there was a window"
  sleep 0.5
done
[ -n "$window" ] || fail "no window"
echo "the window is there"

# The page needs a moment, longer on a slow machine: click until it answers.
for _ in $(seq 30); do
  sleep 1
  if ! kill -0 $app 2> /dev/null; then
    wait $app || fail "it ended with an error"
    app=
    echo "Quit in the page ended it"
    exit 0
  fi
  xdotool mousemove --window "$window" 60 832 click 1 || true
done
fail "Quit in the page does nothing"
