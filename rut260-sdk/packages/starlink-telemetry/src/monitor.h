/* starlinkctl monitor: background poller with an event log. SPDX-License-Identifier: MIT */
#ifndef MONITOR_H
#define MONITOR_H

#include "grpc.h"

enum monitor_event {
	EV_MONITOR_STARTED,
	EV_DISH_UNREACHABLE,
	EV_DISH_REACHABLE,
	EV_OUTAGE_START,
	EV_OUTAGE_END,
	EV_ALERT_ON,
	EV_ALERT_OFF,
	EV_DISH_REBOOTED,
	EV__COUNT,
};

struct monitor_opts {
	int interval_s;         /* poll period; 0 = no wait (tests) */
	const char *dir;        /* status.json + events.json go here (tmpfs!) */
	const char *hook;       /* executable run on every event, or NULL */
	const char *sms_number; /* gsmctl SMS on events in sms_mask, or NULL */
	unsigned int sms_mask;  /* 1 << enum monitor_event */
	int max_cycles;         /* 0 = run until SIGTERM */
	int unreachable_after;  /* failed polls before "dish_unreachable" (default 2) */
};

const char *monitor_event_name(int ev);
/* Parses "outage_start,dish_unreachable" into a mask; returns -1 on an unknown name. */
int monitor_parse_events(const char *list, unsigned int *mask);

int monitor_run(const struct grpc_target *t, const struct monitor_opts *o);

#endif
