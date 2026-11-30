/*
 * Unary gRPC over libcurl.
 *
 *  - gRPC:     HTTP/2 cleartext with prior knowledge (no TLS, no upgrade),
 *              Content-Type application/grpc, status in trailers.
 *  - gRPC-Web: HTTP/1.1, application/grpc-web+proto, status in a trailer
 *              frame (flag 0x80) at the end of the body.
 *
 * Both carry messages as 5-byte frames: 1 byte flags + 4 bytes big-endian
 * length + protobuf bytes.
 *
 * SPDX-License-Identifier: MIT
 */
#include <ctype.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>

#include <curl/curl.h>

#include "grpc.h"

#define MAX_BODY (4u * 1024u * 1024u)

struct buf {
	uint8_t *data;
	size_t len;
	int overflow;
};

struct call_state {
	struct buf body;
	int grpc_status;   /* -1 = not seen */
	char grpc_message[160];
};

static size_t on_body(char *ptr, size_t size, size_t nmemb, void *userdata)
{
	struct call_state *st = userdata;
	size_t n = size * nmemb;
	uint8_t *p;

	if (st->body.len + n > MAX_BODY) {
		st->body.overflow = 1;
		return 0; /* abort transfer */
	}
	p = realloc(st->body.data, st->body.len + n);
	if (!p)
		return 0;
	memcpy(p + st->body.len, ptr, n);
	st->body.data = p;
	st->body.len += n;
	return n;
}

/* Parses "name: value" lines, both from HTTP headers/trailers and from the
 * gRPC-Web trailer frame. */
static void parse_meta_line(struct call_state *st, const char *line, size_t len)
{
	const char *colon = memchr(line, ':', len);
	size_t klen, vlen;
	const char *v;

	if (!colon)
		return;
	klen = (size_t)(colon - line);
	v = colon + 1;
	vlen = len - klen - 1;
	while (vlen && isspace((unsigned char)*v))
		v++, vlen--;
	while (vlen && isspace((unsigned char)v[vlen - 1]))
		vlen--;

	if (klen == 11 && !strncasecmp(line, "grpc-status", 11)) {
		char tmp[16] = "";
		memcpy(tmp, v, vlen < sizeof(tmp) - 1 ? vlen : sizeof(tmp) - 1);
		st->grpc_status = atoi(tmp);
	} else if (klen == 12 && !strncasecmp(line, "grpc-message", 12)) {
		size_t n = vlen < sizeof(st->grpc_message) - 1 ? vlen : sizeof(st->grpc_message) - 1;
		memcpy(st->grpc_message, v, n);
		st->grpc_message[n] = '\0';
	}
}

static size_t on_header(char *ptr, size_t size, size_t nmemb, void *userdata)
{
	size_t n = size * nmemb;

	/* libcurl also delivers HTTP/2 trailers through this callback */
	parse_meta_line(userdata, ptr, n);
	return n;
}

static uint32_t be32(const uint8_t *p)
{
	return (uint32_t)p[0] << 24 | (uint32_t)p[1] << 16 | (uint32_t)p[2] << 8 | p[3];
}

int grpc_unary(const struct grpc_target *t, const char *path,
	       const uint8_t *req, size_t req_len,
	       uint8_t **resp, size_t *resp_len, char *err, size_t err_len)
{
	struct call_state st = { { NULL, 0, 0 }, -1, "" };
	struct curl_slist *hdrs = NULL;
	uint8_t *frame = NULL;
	char url[256];
	long http = 0;
	CURLcode rc;
	CURL *c = NULL;
	int ret = -1;
	size_t off;

	*resp = NULL;
	*resp_len = 0;

	if (!t->web && !(curl_version_info(CURLVERSION_NOW)->features & CURL_VERSION_HTTP2)) {
		snprintf(err, err_len, "libcurl has no HTTP/2 support - use gRPC-Web (-w, port 9201)");
		return -1;
	}

	frame = malloc(req_len + 5);
	if (!frame) {
		snprintf(err, err_len, "out of memory");
		return -1;
	}
	frame[0] = 0; /* not compressed */
	frame[1] = (uint8_t)(req_len >> 24);
	frame[2] = (uint8_t)(req_len >> 16);
	frame[3] = (uint8_t)(req_len >> 8);
	frame[4] = (uint8_t)req_len;
	memcpy(frame + 5, req, req_len);

	snprintf(url, sizeof(url), "http://%s:%d%s", t->host, t->port, path);

	c = curl_easy_init();
	if (!c) {
		snprintf(err, err_len, "curl_easy_init failed");
		goto out;
	}
	if (t->web) {
		hdrs = curl_slist_append(hdrs, "Content-Type: application/grpc-web+proto");
		hdrs = curl_slist_append(hdrs, "Accept: application/grpc-web+proto");
		hdrs = curl_slist_append(hdrs, "X-Grpc-Web: 1");
		curl_easy_setopt(c, CURLOPT_HTTP_VERSION, (long)CURL_HTTP_VERSION_1_1);
	} else {
		hdrs = curl_slist_append(hdrs, "Content-Type: application/grpc");
		hdrs = curl_slist_append(hdrs, "TE: trailers");
		curl_easy_setopt(c, CURLOPT_HTTP_VERSION, (long)CURL_HTTP_VERSION_2_PRIOR_KNOWLEDGE);
	}
	hdrs = curl_slist_append(hdrs, "Expect:"); /* no 100-continue round trip */

	curl_easy_setopt(c, CURLOPT_URL, url);
	curl_easy_setopt(c, CURLOPT_HTTPHEADER, hdrs);
	curl_easy_setopt(c, CURLOPT_POST, 1L);
	curl_easy_setopt(c, CURLOPT_POSTFIELDS, (const char *)frame);
	curl_easy_setopt(c, CURLOPT_POSTFIELDSIZE, (long)(req_len + 5));
	curl_easy_setopt(c, CURLOPT_USERAGENT, "starlinkctl/1.0 (RutOS)");
	curl_easy_setopt(c, CURLOPT_WRITEFUNCTION, on_body);
	curl_easy_setopt(c, CURLOPT_WRITEDATA, &st);
	curl_easy_setopt(c, CURLOPT_HEADERFUNCTION, on_header);
	curl_easy_setopt(c, CURLOPT_HEADERDATA, &st);
	curl_easy_setopt(c, CURLOPT_TIMEOUT_MS, (long)t->timeout_ms);
	curl_easy_setopt(c, CURLOPT_CONNECTTIMEOUT_MS, (long)t->timeout_ms);
	curl_easy_setopt(c, CURLOPT_NOSIGNAL, 1L);
	curl_easy_setopt(c, CURLOPT_NOPROXY, "*");

	rc = curl_easy_perform(c);
	if (rc != CURLE_OK) {
		snprintf(err, err_len, "%s%s", curl_easy_strerror(rc),
			 st.body.overflow ? " (response too large)" : "");
		goto out;
	}
	curl_easy_getinfo(c, CURLINFO_RESPONSE_CODE, &http);
	if (http != 200) {
		snprintf(err, err_len, "HTTP %ld from %s", http, url);
		goto out;
	}

	/* Walk the frames: keep the first data frame, read trailer frames. */
	for (off = 0; off + 5 <= st.body.len;) {
		uint8_t flags = st.body.data[off];
		uint32_t len = be32(st.body.data + off + 1);

		if (len > st.body.len - off - 5) {
			snprintf(err, err_len, "truncated gRPC frame");
			goto out;
		}
		if (flags & 0x80) { /* gRPC-Web trailers: "k: v\r\n" lines */
			const char *s = (const char *)st.body.data + off + 5;
			const char *e = s + len;
			while (s < e) {
				const char *nl = memchr(s, '\n', (size_t)(e - s));
				size_t l = nl ? (size_t)(nl - s) : (size_t)(e - s);
				parse_meta_line(&st, s, l);
				s += l + 1;
			}
		} else if (flags & 0x01) {
			snprintf(err, err_len, "compressed gRPC response is not supported");
			goto out;
		} else if (!*resp) {
			*resp = malloc(len ? len : 1);
			if (!*resp) {
				snprintf(err, err_len, "out of memory");
				goto out;
			}
			memcpy(*resp, st.body.data + off + 5, len);
			*resp_len = len;
		}
		off += 5 + len;
	}

	if (st.grpc_status > 0) {
		snprintf(err, err_len, "gRPC status %d%s%s", st.grpc_status,
			 st.grpc_message[0] ? ": " : "", st.grpc_message);
		goto out;
	}
	if (!*resp) {
		snprintf(err, err_len, "empty gRPC response");
		goto out;
	}
	ret = 0;

out:
	if (ret) {
		free(*resp);
		*resp = NULL;
		*resp_len = 0;
	}
	if (c)
		curl_easy_cleanup(c);
	curl_slist_free_all(hdrs);
	free(st.body.data);
	free(frame);
	return ret;
}
