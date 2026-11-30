/*
 * starlinkctl monitor - poll the dish, keep the latest status in
 * <dir>/status.json, record state changes in <dir>/events.json (last 100,
 * newest last) and syslog, run a hook script and optionally send SMS.
 *
 * Everything is written to tmpfs: nothing touches the router's flash.
 *
 * SPDX-License-Identifier: MIT
 */
#include <errno.h>
#include <signal.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <syslog.h>
#include <time.h>
#include <unistd.h>

#include "dish.h"
#include "monitor.h"
#include "out.h"

#define MAX_EVENTS 100

static const char *const ev_names[EV__COUNT] = {
	"monitor_started", "dish_unreachable", "dish_reachable", "outage_start",
	"outage_end", "alert_on", "alert_off", "dish_rebooted",
};

struct event {
	time_t ts;
	int ev;
	char detail[96];
};

static volatile sig_atomic_t g_stop;
static struct event g_events[MAX_EVENTS];
static int g_nevents;

static void on_signal(int sig)
{
	(void)sig;
	g_stop = 1;
}

const char *monitor_event_name(int ev)
{
	return ev >= 0 && ev < EV__COUNT ? ev_names[ev] : "unknown";
}

int monitor_parse_events(const char *list, unsigned int *mask)
{
	char buf[256], *tok, *save = NULL;
	int i;

	*mask = 0;
	snprintf(buf, sizeof(buf), "%s", list);
	for (tok = strtok_r(buf, ", ", &save); tok; tok = strtok_r(NULL, ", ", &save)) {
		for (i = 0; i < EV__COUNT && strcmp(tok, ev_names[i]); i++)
			;
		if (i == EV__COUNT)
			return -1;
		*mask |= 1u << i;
	}
	return 0;
}

/* write to <path>.tmp, then rename: readers never see a half-written file */
static FILE *open_tmp(const char *dir, const char *name, char *path, size_t len, char *tmp, size_t tlen)
{
	snprintf(path, len, "%s/%s", dir, name);
	snprintf(tmp, tlen, "%s/.%s.tmp", dir, name);
	return fopen(tmp, "w");
}

static void commit_tmp(FILE *f, const char *tmp, const char *path)
{
	if (fclose(f) == 0)
		rename(tmp, path);
	else
		unlink(tmp);
}

static void write_events(const char *dir)
{
	char path[256], tmp[256];
	FILE *f = open_tmp(dir, "events.json", path, sizeof(path), tmp, sizeof(tmp));
	int i;

	if (!f)
		return;
	fputc('[', f);
	for (i = 0; i < g_nevents; i++) {
		fprintf(f, "%s{\"ts\":%lld,\"event\":", i ? "," : "", (long long)g_events[i].ts);
		out_str(f, ev_names[g_events[i].ev]);
		fputs(",\"detail\":", f);
		out_str(f, g_events[i].detail);
		fputc('}', f);
	}
	fputs("]\n", f);
	commit_tmp(f, tmp, path);
}

static void spawn(char *const argv[], const char *event, const char *detail)
{
	pid_t pid = fork();

	if (pid == 0) {
		setenv("STARLINK_EVENT", event, 1);
		setenv("STARLINK_DETAIL", detail, 1);
		execvp(argv[0], argv);
		_exit(127);
	}
	if (pid < 0)
		syslog(LOG_WARNING, "fork failed: %s", strerror(errno));
	/* SIGCHLD is ignored, so children are reaped automatically */
}

static void emit(const struct monitor_opts *o, int ev, const char *fmt, ...)
	__attribute__((format(printf, 3, 4)));

static void emit(const struct monitor_opts *o, int ev, const char *fmt, ...)
{
	struct event e;
	va_list ap;

	e.ts = time(NULL);
	e.ev = ev;
	va_start(ap, fmt);
	vsnprintf(e.detail, sizeof(e.detail), fmt, ap);
	va_end(ap);

	if (g_nevents == MAX_EVENTS) {
		memmove(g_events, g_events + 1, sizeof(g_events[0]) * (MAX_EVENTS - 1));
		g_nevents--;
	}
	g_events[g_nevents++] = e;
	write_events(o->dir);

	syslog(ev == EV_DISH_UNREACHABLE || ev == EV_OUTAGE_START || ev == EV_ALERT_ON ? LOG_WARNING : LOG_INFO,
	       "%s%s%s", ev_names[ev], e.detail[0] ? ": " : "", e.detail);

	if (o->hook && *o->hook) {
		char *argv[] = { (char *)o->hook, (char *)ev_names[ev], e.detail, NULL };
		spawn(argv, ev_names[ev], e.detail);
	}
	if (o->sms_number && *o->sms_number && (o->sms_mask & (1u << ev))) {
		char text[200];
		char *argv[] = { "gsmctl", "-S", "-s", text, NULL };
		snprintf(text, sizeof(text), "%s Starlink: %s%s%s", o->sms_number, ev_names[ev],
			 e.detail[0] ? " " : "", e.detail);
		spawn(argv, ev_names[ev], e.detail);
	}
}

static void write_status(const struct monitor_opts *o, const struct dish_status *st, const char *err)
{
	char path[256], tmp[256];
	FILE *f = open_tmp(o->dir, "status.json", path, sizeof(path), tmp, sizeof(tmp));

	if (!f)
		return;
	if (st)
		out_status(f, st);
	else
		out_error(f, err);
	commit_tmp(f, tmp, path);
}

static void sleep_interval(int seconds)
{
	struct timespec ts = { seconds, 0 };

	while (!g_stop && nanosleep(&ts, &ts) == -1 && errno == EINTR)
		;
}

static double now_s(void)
{
	struct timespec ts;

	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (double)ts.tv_sec + ts.tv_nsec / 1e9;
}

int monitor_run(const struct grpc_target *t, const struct monitor_opts *o)
{
	struct dish_status prev, st;
	int have_prev = 0, fails = 0, unreachable = 0, cycles = 0;
	int unreachable_after = o->unreachable_after > 0 ? o->unreachable_after : 2;
	double outage_since = 0;
	size_t req_len;
	const uint8_t *req = dish_req_get_status(&req_len);

	signal(SIGTERM, on_signal);
	signal(SIGINT, on_signal);
	signal(SIGCHLD, SIG_IGN);
	signal(SIGPIPE, SIG_IGN);
	openlog("starlink-monitor", LOG_PID, LOG_DAEMON);

	if (mkdir(o->dir, 0755) && errno != EEXIST) {
		syslog(LOG_ERR, "cannot create %s: %s", o->dir, strerror(errno));
		return 1;
	}
	g_nevents = 0;
	emit(o, EV_MONITOR_STARTED, "%s:%d every %ds", t->host, t->port, o->interval_s);

	while (!g_stop && (!o->max_cycles || cycles < o->max_cycles)) {
		char err[256];
		uint8_t *resp = NULL;
		size_t resp_len = 0;
		int ok = grpc_unary(t, DISH_GRPC_PATH, req, req_len, &resp, &resp_len, err, sizeof(err)) == 0 &&
			 dish_decode_status(resp, resp_len, &st, err, sizeof(err)) == 0;

		free(resp);
		cycles++;

		if (!ok) {
			write_status(o, NULL, err);
			if (++fails >= unreachable_after && !unreachable) {
				unreachable = 1;
				emit(o, EV_DISH_UNREACHABLE, "%s", err);
			}
			sleep_interval(o->interval_s);
			continue;
		}
		fails = 0;
		if (unreachable) {
			unreachable = 0;
			emit(o, EV_DISH_REACHABLE, "%s", "");
		}
		write_status(o, &st, NULL);

		if (have_prev && st.uptime_s + 5 < prev.uptime_s)
			emit(o, EV_DISH_REBOOTED, "uptime %llus", (unsigned long long)st.uptime_s);

		/* outages */
		if (st.has_outage && (!have_prev || !prev.has_outage)) {
			outage_since = now_s();
			emit(o, EV_OUTAGE_START, "%s", dish_outage_cause_name(st.outage_cause));
		} else if (!st.has_outage && have_prev && prev.has_outage) {
			emit(o, EV_OUTAGE_END, "%s, %.0fs", dish_outage_cause_name(prev.outage_cause),
			     now_s() - outage_since);
		}

		/* alerts: one event per alert that appeared / cleared */
		{
			unsigned int before = have_prev ? prev.alerts : 0;
			unsigned int on = st.alerts & ~before, off = before & ~st.alerts;
			int i;
			for (i = 0; i < 32; i++) {
				char name[24];
				const char *n = dish_alert_name(i);
				if (!n) {
					snprintf(name, sizeof(name), "alert_%d", i);
					n = name;
				}
				if (on & (1u << i))
					emit(o, EV_ALERT_ON, "%s", n);
				if (off & (1u << i))
					emit(o, EV_ALERT_OFF, "%s", n);
			}
		}

		prev = st;
		have_prev = 1;
		sleep_interval(o->interval_s);
	}
	closelog();
	return 0;
}
