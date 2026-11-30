/* Unary gRPC call over libcurl. SPDX-License-Identifier: MIT */
#ifndef GRPC_H
#define GRPC_H

#include <stddef.h>
#include <stdint.h>

struct grpc_target {
	const char *host;
	int port;
	int timeout_ms;
	int web; /* 1 = gRPC-Web over HTTP/1.1 (dish port 9201), 0 = gRPC over h2c (9200) */
};

/*
 * Calls <path> (e.g. "/SpaceX.API.Device.Device/Handle") with a serialized
 * request message. On success returns 0 and a malloc'ed response message in
 * *resp (caller frees). On failure returns -1 and a message in err.
 */
int grpc_unary(const struct grpc_target *t, const char *path,
	       const uint8_t *req, size_t req_len,
	       uint8_t **resp, size_t *resp_len, char *err, size_t err_len);

#endif
