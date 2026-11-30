/*
 * rut260-hello - minimal RutOS daemon: a ubus object driven by uloop.
 *
 *   ubus call rut260.hello status
 *   ubus call rut260.hello set_message '{"message":"hi"}'
 *   ubus call rut260.hello io            # reads DIN1 through iomand
 *   ubus listen rut260.hello             # "rut260.hello.tick" events
 *
 * Shows the pieces almost every RutOS service needs: uloop timers, a ubus
 * object with typed arguments (blobmsg policies), calling another ubus
 * object (iomand), broadcasting events and logging to syslog (logread).
 *
 * SPDX-License-Identifier: MIT
 */
#include <errno.h>
#include <getopt.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <syslog.h>
#include <time.h>

#include <libubox/blobmsg.h>
#include <libubox/uloop.h>
#include <libubus.h>

#define OBJ_NAME "rut260.hello"
#define MSG_MAX 128

static struct ubus_context *ctx;
static struct blob_buf reply;
static char message[MSG_MAX] = "Hello from RUT260";
static unsigned int interval_s = 60;
static unsigned long ticks;
static time_t started;

/* ------------------------------------------------------------------ status */
static int method_status(struct ubus_context *c, struct ubus_object *obj,
			 struct ubus_request_data *req, const char *method,
			 struct blob_attr *msg)
{
	(void)obj; (void)method; (void)msg;

	blob_buf_init(&reply, 0);
	blobmsg_add_string(&reply, "message", message);
	blobmsg_add_u32(&reply, "interval", interval_s);
	blobmsg_add_u64(&reply, "ticks", ticks);
	blobmsg_add_u64(&reply, "running_s", (uint64_t)(time(NULL) - started));
	return ubus_send_reply(c, req, reply.head);
}

/* ------------------------------------------------------------- set_message */
enum { SET_MESSAGE, __SET_MAX };

static const struct blobmsg_policy set_policy[__SET_MAX] = {
	[SET_MESSAGE] = { .name = "message", .type = BLOBMSG_TYPE_STRING },
};

static int method_set_message(struct ubus_context *c, struct ubus_object *obj,
			      struct ubus_request_data *req, const char *method,
			      struct blob_attr *msg)
{
	struct blob_attr *tb[__SET_MAX];
	(void)obj; (void)method;

	blobmsg_parse(set_policy, __SET_MAX, tb, blob_data(msg), blob_len(msg));
	if (!tb[SET_MESSAGE])
		return UBUS_STATUS_INVALID_ARGUMENT;

	/* Runtime only: the persistent value lives in UCI (rut260_hello.main.message). */
	snprintf(message, sizeof(message), "%s", blobmsg_get_string(tb[SET_MESSAGE]));
	syslog(LOG_INFO, "message changed to '%s'", message);
	return method_status(c, obj, req, method, msg);
}

/* --------------------------------------------------------------------- io */
enum { IO_VALUE, __IO_MAX };

static const struct blobmsg_policy io_policy[__IO_MAX] = {
	[IO_VALUE] = { .name = "value", .type = BLOBMSG_TYPE_STRING },
};

static void io_status_cb(struct ubus_request *r, int type, struct blob_attr *msg)
{
	struct blob_attr *tb[__IO_MAX];
	char *out = r->priv;
	(void)type;

	if (!msg)
		return;
	blobmsg_parse(io_policy, __IO_MAX, tb, blob_data(msg), blob_len(msg));
	if (tb[IO_VALUE])
		snprintf(out, 8, "%s", blobmsg_get_string(tb[IO_VALUE]));
}

static int method_io(struct ubus_context *c, struct ubus_object *obj,
		     struct ubus_request_data *req, const char *method,
		     struct blob_attr *msg)
{
	static struct blob_buf args;
	char din[8] = "";
	uint32_t id;
	int ret;
	(void)obj; (void)method; (void)msg;

	/* iomand publishes one object per pin: ioman.gpio.din1, ioman.gpio.dout1 */
	ret = ubus_lookup_id(c, "ioman.gpio.din1", &id);
	if (ret == UBUS_STATUS_OK) {
		blob_buf_init(&args, 0);
		ret = ubus_invoke(c, id, "status", args.head, io_status_cb, din, 2000);
	}

	blob_buf_init(&reply, 0);
	if (ret == UBUS_STATUS_OK) {
		blobmsg_add_string(&reply, "din1", din);
	} else {
		blobmsg_add_string(&reply, "error", ubus_strerror(ret));
	}
	return ubus_send_reply(c, req, reply.head);
}

static const struct ubus_method hello_methods[] = {
	UBUS_METHOD_NOARG("status", method_status),
	UBUS_METHOD("set_message", method_set_message, set_policy),
	UBUS_METHOD_NOARG("io", method_io),
};

static struct ubus_object_type hello_type =
	UBUS_OBJECT_TYPE(OBJ_NAME, hello_methods);

static struct ubus_object hello_obj = {
	.name = OBJ_NAME,
	.type = &hello_type,
	.methods = hello_methods,
	.n_methods = ARRAY_SIZE(hello_methods),
};

/* ------------------------------------------------------------------- timer */
static void tick_cb(struct uloop_timeout *t)
{
	static struct blob_buf ev;

	ticks++;
	blob_buf_init(&ev, 0);
	blobmsg_add_u64(&ev, "ticks", ticks);
	blobmsg_add_string(&ev, "message", message);
	ubus_send_event(ctx, OBJ_NAME ".tick", ev.head);

	uloop_timeout_set(t, (int)interval_s * 1000);
}

static struct uloop_timeout tick_timer = { .cb = tick_cb };

/* -------------------------------------------------------------------- main */
static void usage(const char *prog)
{
	fprintf(stderr, "usage: %s [-m message] [-i interval_s] [-s ubus_socket]\n", prog);
}

int main(int argc, char **argv)
{
	const char *socket = NULL;
	int opt, ret;

	while ((opt = getopt(argc, argv, "m:i:s:h")) != -1) {
		switch (opt) {
		case 'm':
			snprintf(message, sizeof(message), "%s", optarg);
			break;
		case 'i':
			interval_s = (unsigned int)strtoul(optarg, NULL, 10);
			if (interval_s == 0)
				interval_s = 1;
			break;
		case 's':
			socket = optarg;
			break;
		default:
			usage(argv[0]);
			return opt == 'h' ? 0 : 1;
		}
	}

	openlog("rut260-hello", LOG_PID, LOG_DAEMON);
	started = time(NULL);

	uloop_init();
	signal(SIGPIPE, SIG_IGN);

	ctx = ubus_connect(socket);
	if (!ctx) {
		syslog(LOG_ERR, "cannot connect to ubus");
		return 1;
	}
	ubus_add_uloop(ctx);

	ret = ubus_add_object(ctx, &hello_obj);
	if (ret) {
		syslog(LOG_ERR, "ubus_add_object: %s", ubus_strerror(ret));
		ubus_free(ctx);
		return 1;
	}

	syslog(LOG_INFO, "started, interval %us, message '%s'", interval_s, message);
	uloop_timeout_set(&tick_timer, (int)interval_s * 1000);
	uloop_run(); /* returns on SIGTERM/SIGINT (uloop installs the handlers) */

	syslog(LOG_INFO, "stopping");
	ubus_free(ctx);
	uloop_done();
	closelog();
	return 0;
}
