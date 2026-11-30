/*
 * @PKG@ - RutOS daemon skeleton (uloop + ubus object "@PKG@").
 *   ubus call @PKG@ status
 */
#include <stdio.h>
#include <syslog.h>
#include <time.h>
#include <unistd.h>

#include <libubox/blobmsg.h>
#include <libubox/uloop.h>
#include <libubus.h>

static struct ubus_context *ctx;
static struct blob_buf reply;
static time_t started;

static int method_status(struct ubus_context *c, struct ubus_object *obj,
			 struct ubus_request_data *req, const char *method,
			 struct blob_attr *msg)
{
	(void)obj; (void)method; (void)msg;
	blob_buf_init(&reply, 0);
	blobmsg_add_u64(&reply, "running_s", (uint64_t)(time(NULL) - started));
	return ubus_send_reply(c, req, reply.head);
}

static const struct ubus_method methods[] = {
	UBUS_METHOD_NOARG("status", method_status),
};

static struct ubus_object_type obj_type = UBUS_OBJECT_TYPE("@PKG@", methods);

static struct ubus_object obj = {
	.name = "@PKG@",
	.type = &obj_type,
	.methods = methods,
	.n_methods = ARRAY_SIZE(methods),
};

static void work_cb(struct uloop_timeout *t)
{
	/* periodic work goes here */
	uloop_timeout_set(t, 10 * 1000);
}

static struct uloop_timeout work = { .cb = work_cb };

int main(int argc, char **argv)
{
	int opt;

	while ((opt = getopt(argc, argv, "h")) != -1) {
		fprintf(stderr, "usage: %s\n", argv[0]);
		return opt == 'h' ? 0 : 1;
	}

	openlog("@PKG@", LOG_PID, LOG_DAEMON);
	started = time(NULL);
	uloop_init();

	ctx = ubus_connect(NULL);
	if (!ctx) {
		syslog(LOG_ERR, "cannot connect to ubus");
		return 1;
	}
	ubus_add_uloop(ctx);
	if (ubus_add_object(ctx, &obj)) {
		syslog(LOG_ERR, "cannot register ubus object");
		return 1;
	}

	uloop_timeout_set(&work, 1000);
	syslog(LOG_INFO, "started");
	uloop_run();

	ubus_free(ctx);
	uloop_done();
	return 0;
}
