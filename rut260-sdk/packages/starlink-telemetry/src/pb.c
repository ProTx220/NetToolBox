/* SPDX-License-Identifier: MIT */
#include <string.h>

#include "pb.h"

void pb_init(pb_reader *r, const uint8_t *buf, size_t len)
{
	r->p = buf;
	r->end = buf + len;
	r->err = 0;
}

uint64_t pb_varint(pb_reader *r)
{
	uint64_t v = 0;
	int shift = 0;

	while (r->p < r->end && shift < 64) {
		uint8_t b = *r->p++;
		v |= (uint64_t)(b & 0x7f) << shift;
		if (!(b & 0x80))
			return v;
		shift += 7;
	}
	r->err = 1;
	return 0;
}

int pb_next(pb_reader *r, uint32_t *field, int *wire)
{
	uint64_t key;

	if (r->err)
		return -1;
	if (r->p >= r->end)
		return 0;
	key = pb_varint(r);
	if (r->err || (key >> 3) == 0)
		return r->err = 1, -1;
	*field = (uint32_t)(key >> 3);
	*wire = (int)(key & 7);
	return 1;
}

float pb_float(pb_reader *r)
{
	uint32_t u;
	float f;

	if (r->end - r->p < 4) {
		r->err = 1;
		return 0;
	}
	/* wire format is little-endian; assemble bytes so this works on any host */
	u = (uint32_t)r->p[0] | (uint32_t)r->p[1] << 8 | (uint32_t)r->p[2] << 16 | (uint32_t)r->p[3] << 24;
	r->p += 4;
	memcpy(&f, &u, sizeof(f));
	return f;
}

uint64_t pb_fixed64(pb_reader *r)
{
	uint64_t v = 0;
	int i;

	if (r->end - r->p < 8) {
		r->err = 1;
		return 0;
	}
	for (i = 7; i >= 0; i--)
		v = (v << 8) | r->p[i];
	r->p += 8;
	return v;
}

pb_reader pb_sub(pb_reader *r)
{
	pb_reader s = { r->p, r->p, 0 };
	uint64_t len = pb_varint(r);

	if (r->err || len > (uint64_t)(r->end - r->p)) {
		r->err = 1;
		s.err = 1;
		return s;
	}
	s.p = r->p;
	s.end = r->p + len;
	r->p += len;
	return s;
}

void pb_string(pb_reader *r, char *dst, size_t dst_len)
{
	pb_reader s = pb_sub(r);
	size_t n = (size_t)(s.end - s.p);

	if (!dst_len)
		return;
	if (s.err)
		n = 0;
	if (n >= dst_len)
		n = dst_len - 1;
	memcpy(dst, s.p, n);
	dst[n] = '\0';
}

void pb_skip(pb_reader *r, int wire)
{
	switch (wire) {
	case PB_VARINT:
		pb_varint(r);
		break;
	case PB_I64:
		if (r->end - r->p < 8)
			r->err = 1;
		else
			r->p += 8;
		break;
	case PB_LEN:
		pb_sub(r);
		break;
	case PB_I32:
		if (r->end - r->p < 4)
			r->err = 1;
		else
			r->p += 4;
		break;
	default: /* groups (3/4) are not used by proto3 */
		r->err = 1;
	}
}
