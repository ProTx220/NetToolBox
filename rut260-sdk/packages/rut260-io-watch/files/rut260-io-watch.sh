#!/bin/sh
# rut260-io-watch: watch the RUT260 digital input (DIN1, 4-pin connector pin 3)
# and react to changes: syslog, mirror to DOUT1, SMS, user script.
#
# Arguments come from the procd init script (UCI rut260_io_watch.main.*):
#   -i <poll interval s>  -m <0|1 mirror to dout1>  -n <sms number>  -x <script>
#
# The I/O pins belong to iomand; we only talk to it over ubus:
#   ubus call ioman.gpio.din1 status   -> {"value":"0", ...}
#   ubus call ioman.gpio.dout1 update '{"value":"1"}'

. /usr/share/libubox/jshn.sh

INTERVAL=1
MIRROR=0
SMS_NUMBER=""
SCRIPT=""
STATE_FILE=/var/run/rut260-io-watch.state   # tmpfs - never write state to flash

while getopts "i:m:n:x:" opt; do
	case "$opt" in
	i) INTERVAL="$OPTARG" ;;
	m) MIRROR="$OPTARG" ;;
	n) SMS_NUMBER="$OPTARG" ;;
	x) SCRIPT="$OPTARG" ;;
	*) echo "usage: $0 [-i s] [-m 0|1] [-n number] [-x script]" >&2; exit 1 ;;
	esac
done

log() { logger -t rut260-io-watch "$*"; }

read_din() {
	local out value
	out="$(ubus -t 3 call ioman.gpio.din1 status 2>/dev/null)" || return 1
	json_init
	json_load "$out" || return 1
	json_get_var value value
	[ -n "$value" ] || return 1
	echo "$value"
}

set_dout() {
	ubus -t 3 call ioman.gpio.dout1 update "{\"value\":\"$1\"}" >/dev/null 2>&1 ||
		log "failed to set dout1=$1"
}

on_change() { # $1 = new value, $2 = old value
	log "din1 changed: $2 -> $1"
	[ "$MIRROR" = "1" ] && set_dout "$1"
	if [ -n "$SMS_NUMBER" ]; then
		# gsmctl is RutOS' modem CLI; -S -s "<number> <text>" sends an SMS.
		gsmctl -S -s "$SMS_NUMBER RUT260 din1=$1" >/dev/null 2>&1 || log "SMS to $SMS_NUMBER failed"
	fi
	if [ -n "$SCRIPT" ] && [ -x "$SCRIPT" ]; then
		DIN1="$1" DIN1_OLD="$2" "$SCRIPT" &
	fi
}

# Wait for iomand to publish its objects after boot.
tries=0
until ubus -t 1 list ioman.gpio.din1 >/dev/null 2>&1; do
	tries=$((tries + 1))
	[ "$tries" -gt 60 ] && { log "ioman.gpio.din1 not available, giving up"; exit 1; }
	sleep 1
done

last="$(cat "$STATE_FILE" 2>/dev/null)"
log "started (interval ${INTERVAL}s, mirror=$MIRROR${SMS_NUMBER:+, sms=$SMS_NUMBER})"

while true; do
	if cur="$(read_din)"; then
		if [ -z "$last" ]; then
			log "din1 initial value: $cur"
			[ "$MIRROR" = "1" ] && set_dout "$cur"
		elif [ "$cur" != "$last" ]; then
			on_change "$cur" "$last"
		fi
		last="$cur"
		echo "$cur" >"$STATE_FILE"
	fi
	sleep "$INTERVAL"
done
