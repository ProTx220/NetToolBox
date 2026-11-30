/*
 * starlinkctl - Starlink dish telemetry and control over its local gRPC API.
 *
 *   starlinkctl status               state, latency, throughput, obstruction, GPS, alerts (JSON)
 *   starlinkctl history [N]          last N seconds (default 300, max 900) of samples (JSON)
 *   starlinkctl obstruction-map      sky obstruction grid (JSON)
 *   starlinkctl reboot | stow | unstow
 *   starlinkctl monitor [...]        background poller: event log, status cache, hook, SMS
 *   starlinkctl raw-status > s.bin   raw protobuf (decode with: protoc --decode_raw < s.bin)
 *
 * Exit status 0 on success. On failure prints {"ok":false,"error":"..."} and
 * exits 1, so callers (the WebUI API, TeltoBox) always get JSON.
 *
 * SPDX-License-Identifier: MIT
 */
#include <getopt.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <curl/curl.h>

#include "dish.h"
#include "grpc.h"
#include "monitor.h"
#include "out.h"

static int call(const struct grpc_target *t, const uint8_t *req, size_t req_len,
		uint8_t **resp, size_t *resp_len, char *err, size_t err_len)
{
	return grpc_unary(t, DISH_GRPC_PATH, req, req_len, resp, resp_len, err, err_len);
}

static int fail(const char *msg)
{
	out_error(stdout, msg);
	return 1;
}

static int cmd_status(const struct grpc_target *t, int raw)
{
	struct dish_status st;
	char err[256];
	uint8_t *resp;
	size_t req_len, resp_len;
	const uint8_t *req = dish_req_get_status(&req_len);

	if (call(t, req, req_len, &resp, &resp_len, err, sizeof(err)))
		return fail(err);
	if (raw) {
		fwrite(resp, 1, resp_len, stdout);
		free(resp);
		return 0;
	}
	if (dish_decode_status(resp, resp_len, &st, err, sizeof(err))) {
		free(resp);
		return fail(err);
	}
	free(resp);
	out_status(stdout, &st);
	return 0;
}

static int cmd_history(const struct grpc_target *t, size_t want)
{
	struct dish_history h;
	char err[256];
	uint8_t *resp;
	size_t req_len, resp_len;
	const uint8_t *req = dish_req_get_history(&req_len);

	if (call(t, req, req_len, &resp, &resp_len, err, sizeof(err)))
		return fail(err);
	if (dish_decode_history(resp, resp_len, &h, err, sizeof(err))) {
		free(resp);
		return fail(err);
	}
	free(resp);
	out_history(stdout, &h, want);
	dish_history_free(&h);
	return 0;
}

static int cmd_obstruction_map(const struct grpc_target *t)
{
	struct dish_obstruction_map m;
	char err[256];
	uint8_t *resp;
	size_t req_len, resp_len;
	const uint8_t *req = dish_req_get_obstruction_map(&req_len);

	if (call(t, req, req_len, &resp, &resp_len, err, sizeof(err)))
		return fail(err);
	if (dish_decode_obstruction_map(resp, resp_len, &m, err, sizeof(err))) {
		free(resp);
		return fail(err);
	}
	free(resp);
	out_obstruction_map(stdout, &m);
	dish_obstruction_map_free(&m);
	return 0;
}

/* reboot / stow / unstow: success = the dish answered the call with gRPC OK */
static int cmd_action(const struct grpc_target *t, const char *name, const uint8_t *req, size_t req_len)
{
	char err[256];
	uint8_t *resp;
	size_t resp_len;

	if (call(t, req, req_len, &resp, &resp_len, err, sizeof(err)))
		return fail(err);
	free(resp);
	printf("{\"ok\":true,\"action\":\"%s\"}\n", name);
	return 0;
}

static void usage(const char *prog)
{
	fprintf(stderr,
		"usage: %s [options] <command>\n"
		"commands: status | history [N] | obstruction-map | reboot | stow | unstow | monitor | raw-status\n"
		"dish options:\n"
		"  -H host      dish address (default 192.168.100.1)\n"
		"  -p port      9200 for gRPC (default), 9201 for gRPC-Web\n"
		"  -t seconds   timeout (default 3)\n"
		"  -w           use gRPC-Web over HTTP/1.1 instead of gRPC over HTTP/2\n"
		"monitor options:\n"
		"  -i seconds   poll interval (default 10)\n"
		"  -d dir       where status.json / events.json are kept (default /tmp/starlink)\n"
		"  -x script    run on every event: script <event> <detail> (also $STARLINK_EVENT/_DETAIL)\n"
		"  -n number    send SMS (gsmctl) on events listed with -e\n"
		"  -e list      events for SMS, default outage_start,dish_unreachable\n"
		"  -c cycles    stop after N polls (testing)\n",
		prog);
}

int main(int argc, char **argv)
{
	struct grpc_target t = { "192.168.100.1", 0, 3000, 0 };
	struct monitor_opts mo = { 10, "/tmp/starlink", NULL, NULL, 0, 0, 2 };
	const char *sms_events = "outage_start,dish_unreachable";
	const char *cmd;
	int opt, ret;

	while ((opt = getopt(argc, argv, "H:p:t:wi:d:x:n:e:c:h")) != -1) {
		switch (opt) {
		case 'H': t.host = optarg; break;
		case 'p': t.port = atoi(optarg); break;
		case 't': t.timeout_ms = atoi(optarg) * 1000; break;
		case 'w': t.web = 1; break;
		case 'i': mo.interval_s = atoi(optarg); break;
		case 'd': mo.dir = optarg; break;
		case 'x': mo.hook = optarg; break;
		case 'n': mo.sms_number = optarg; break;
		case 'e': sms_events = optarg; break;
		case 'c': mo.max_cycles = atoi(optarg); break;
		default:
			usage(argv[0]);
			return opt == 'h' ? 0 : 2;
		}
	}
	if (optind >= argc) {
		usage(argv[0]);
		return 2;
	}
	if (!t.port)
		t.port = t.web ? 9201 : 9200;
	if (t.port <= 0 || t.port > 65535 || t.timeout_ms <= 0 || mo.interval_s < 0) {
		usage(argv[0]);
		return 2;
	}
	if (monitor_parse_events(sms_events, &mo.sms_mask)) {
		fprintf(stderr, "unknown event in -e '%s'\n", sms_events);
		return 2;
	}
	cmd = argv[optind];

	curl_global_init(CURL_GLOBAL_DEFAULT);
	if (!strcmp(cmd, "status")) {
		ret = cmd_status(&t, 0);
	} else if (!strcmp(cmd, "raw-status")) {
		ret = cmd_status(&t, 1);
	} else if (!strcmp(cmd, "history")) {
		long n = optind + 1 < argc ? strtol(argv[optind + 1], NULL, 10) : 300;
		if (n < 1) n = 1;
		if (n > 900) n = 900;
		ret = cmd_history(&t, (size_t)n);
	} else if (!strcmp(cmd, "obstruction-map")) {
		ret = cmd_obstruction_map(&t);
	} else if (!strcmp(cmd, "reboot")) {
		size_t len;
		const uint8_t *req = dish_req_reboot(&len);
		ret = cmd_action(&t, cmd, req, len);
	} else if (!strcmp(cmd, "stow") || !strcmp(cmd, "unstow")) {
		size_t len;
		const uint8_t *req = dish_req_stow(!strcmp(cmd, "unstow"), &len);
		ret = cmd_action(&t, cmd, req, len);
	} else if (!strcmp(cmd, "monitor")) {
		ret = monitor_run(&t, &mo);
	} else {
		usage(argv[0]);
		ret = 2;
	}
	curl_global_cleanup();
	return ret;
}
