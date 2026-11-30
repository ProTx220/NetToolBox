#!/bin/sh
# @PKG@ - long-running shell service (started by procd, see /etc/init.d/@PKG@)
. /usr/share/libubox/jshn.sh

INTERVAL=${1:-30}

log() { logger -t @PKG@ "$*"; }

log "started, interval ${INTERVAL}s"
while true; do
	# Example: read uptime from ubus and log it
	json_load "$(ubus call system info)"
	json_get_var uptime uptime
	log "uptime ${uptime}s"
	sleep "$INTERVAL"
done
