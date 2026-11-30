/* JSON output of starlinkctl data. SPDX-License-Identifier: MIT */
#ifndef OUT_H
#define OUT_H

#include <stdio.h>

#include "dish.h"

void out_str(FILE *f, const char *s);
void out_float(FILE *f, double v);
void out_error(FILE *f, const char *msg); /* {"ok":false,"error":...}\n */

void out_status(FILE *f, const struct dish_status *st);
/* last `n` samples of the history ring, chronological */
void out_history(FILE *f, const struct dish_history *h, size_t n);
void out_obstruction_map(FILE *f, const struct dish_obstruction_map *m);

/* Comma separated alert names of a bitmask into buf. */
void out_alert_list(char *buf, size_t len, unsigned int alerts);

#endif
