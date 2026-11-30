/*
 * Minimal protobuf wire-format reader (no schema, no allocation).
 * Enough to pick known fields out of Starlink responses and skip the rest.
 * SPDX-License-Identifier: MIT
 */
#ifndef PB_H
#define PB_H

#include <stddef.h>
#include <stdint.h>

enum pb_wire {
	PB_VARINT = 0,
	PB_I64 = 1,
	PB_LEN = 2,
	PB_I32 = 5,
};

typedef struct {
	const uint8_t *p;
	const uint8_t *end;
	int err; /* sticky: set on malformed input */
} pb_reader;

void pb_init(pb_reader *r, const uint8_t *buf, size_t len);

/* Reads the next field key. Returns 1 if a field is available, 0 at end of
 * buffer, -1 on malformed input. */
int pb_next(pb_reader *r, uint32_t *field, int *wire);

uint64_t pb_varint(pb_reader *r);
float pb_float(pb_reader *r);     /* wire type 5 */
uint64_t pb_fixed64(pb_reader *r); /* wire type 1 */

/* Length-delimited field: returns a reader over its bytes and advances r. */
pb_reader pb_sub(pb_reader *r);

/* Copies a length-delimited field as a NUL-terminated string (truncating). */
void pb_string(pb_reader *r, char *dst, size_t dst_len);

/* Skips the value of a field with the given wire type. */
void pb_skip(pb_reader *r, int wire);

#endif
