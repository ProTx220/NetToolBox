/* SPDX-License-Identifier: MIT */
#include <math.h>
#include <string.h>

#include "out.h"

void out_str(FILE *f, const char *s)
{
	fputc('"', f);
	for (; *s; s++) {
		unsigned char c = (unsigned char)*s;
		if (c == '"' || c == '\\')
			fprintf(f, "\\%c", c);
		else if (c < 0x20)
			fprintf(f, "\\u%04x", c);
		else
			fputc(c, f);
	}
	fputc('"', f);
}

void out_float(FILE *f, double v)
{
	if (isnan(v) || isinf(v))
		fputs("null", f);
	else
		fprintf(f, "%.6g", v);
}

void out_error(FILE *f, const char *msg)
{
	fputs("{\"ok\":false,\"error\":", f);
	out_str(f, msg);
	fputs("}\n", f);
}

static void kv_str(FILE *f, const char *k, const char *v, int comma)
{
	fprintf(f, "%s\"%s\":", comma ? "," : "", k);
	out_str(f, v);
}

static void kv_float(FILE *f, const char *k, double v, int comma)
{
	fprintf(f, "%s\"%s\":", comma ? "," : "", k);
	out_float(f, v);
}

static void kv_int(FILE *f, const char *k, long long v, int comma)
{
	fprintf(f, "%s\"%s\":%lld", comma ? "," : "", k, v);
}

static void kv_bool(FILE *f, const char *k, int v, int comma)
{
	fprintf(f, "%s\"%s\":%s", comma ? "," : "", k, v ? "true" : "false");
}

void out_alert_list(char *buf, size_t len, unsigned int alerts)
{
	size_t used = 0;
	int i;

	if (len)
		buf[0] = '\0';
	for (i = 0; i < 32 && used + 1 < len; i++) {
		char tmp[24];
		const char *name;
		int n;

		if (!(alerts & (1u << i)))
			continue;
		name = dish_alert_name(i);
		if (!name) {
			snprintf(tmp, sizeof(tmp), "alert_%d", i);
			name = tmp;
		}
		n = snprintf(buf + used, len - used, "%s%s", used ? "," : "", name);
		if (n < 0)
			break;
		used += (size_t)n < len - used ? (size_t)n : len - used - 1;
	}
}

void out_status(FILE *f, const struct dish_status *st)
{
	int i, first;

	fputs("{\"ok\":true", f);
	kv_int(f, "api_version", st->api_version, 1);
	fputs(",\"device\":{", f);
	kv_str(f, "id", st->id, 0);
	kv_str(f, "hardware_version", st->hardware_version, 1);
	kv_str(f, "software_version", st->software_version, 1);
	kv_str(f, "country_code", st->country_code, 1);
	kv_int(f, "utc_offset_s", st->utc_offset_s, 1);
	kv_int(f, "bootcount", st->bootcount, 1);
	fputc('}', f);
	kv_int(f, "uptime_s", (long long)st->uptime_s, 1);
	kv_str(f, "state", st->has_outage ? dish_outage_cause_name(st->outage_cause) : "CONNECTED", 1);
	if (st->has_outage) {
		fputs(",\"outage\":{", f);
		kv_str(f, "cause", dish_outage_cause_name(st->outage_cause), 0);
		kv_int(f, "start_ns", (long long)st->outage_start_ns, 1);
		kv_float(f, "duration_s", (double)st->outage_duration_ns / 1e9, 1);
		fputc('}', f);
	} else {
		fputs(",\"outage\":null", f);
	}
	kv_float(f, "pop_ping_latency_ms", st->pop_ping_latency_ms, 1);
	kv_float(f, "pop_ping_drop_rate", st->pop_ping_drop_rate, 1);
	kv_float(f, "downlink_throughput_bps", st->downlink_throughput_bps, 1);
	kv_float(f, "uplink_throughput_bps", st->uplink_throughput_bps, 1);
	kv_float(f, "seconds_to_first_nonempty_slot", st->seconds_to_first_nonempty_slot, 1);
	fputs(",\"obstruction\":{", f);
	kv_bool(f, "currently_obstructed", st->currently_obstructed, 0);
	kv_float(f, "fraction_obstructed", st->fraction_obstructed, 1);
	kv_float(f, "time_obstructed", st->time_obstructed, 1);
	kv_float(f, "valid_s", st->obstruction_valid_s, 1);
	kv_float(f, "avg_prolonged_obstruction_duration_s", st->avg_prolonged_obstruction_duration_s, 1);
	kv_float(f, "avg_prolonged_obstruction_interval_s", st->avg_prolonged_obstruction_interval_s, 1);
	fputc('}', f);
	kv_float(f, "boresight_azimuth_deg", st->boresight_azimuth_deg, 1);
	kv_float(f, "boresight_elevation_deg", st->boresight_elevation_deg, 1);
	fputs(",\"gps\":{", f);
	kv_bool(f, "valid", st->gps_valid, 0);
	kv_int(f, "sats", st->gps_sats, 1);
	fputc('}', f);
	kv_int(f, "eth_speed_mbps", st->eth_speed_mbps, 1);
	kv_str(f, "mobility_class", dish_mobility_class_name(st->mobility_class), 1);
	kv_str(f, "class_of_service", dish_class_of_service_name(st->class_of_service), 1);
	kv_str(f, "software_update_state", dish_software_update_state_name(st->software_update_state), 1);
	kv_bool(f, "is_snr_above_noise_floor", st->is_snr_above_noise_floor, 1);
	kv_bool(f, "is_snr_persistently_low", st->is_snr_persistently_low, 1);
	kv_bool(f, "stow_requested", st->stow_requested, 1);
	kv_bool(f, "swupdate_reboot_ready", st->swupdate_reboot_ready, 1);
	fputs(",\"alerts\":[", f);
	for (i = 0, first = 1; i < 32; i++) {
		char tmp[24];
		const char *name;

		if (!(st->alerts & (1u << i)))
			continue;
		if (!first)
			fputc(',', f);
		first = 0;
		name = dish_alert_name(i);
		if (!name) {
			snprintf(tmp, sizeof(tmp), "alert_%d", i);
			name = tmp;
		}
		out_str(f, name);
	}
	fputs("]}\n", f);
}

static void series(FILE *f, const char *name, const struct dish_series *s, size_t ring,
		   uint64_t current, size_t n)
{
	size_t k;

	fprintf(f, ",\"%s\":[", name);
	for (k = 0; k < n && ring; k++) {
		/* newest sample sits at (current - 1) % ring */
		uint64_t idx = (current - n + k) % ring;
		if (k)
			fputc(',', f);
		out_float(f, s->v[idx]);
	}
	fputc(']', f);
}

void out_history(FILE *f, const struct dish_history *h, size_t want)
{
	size_t ring = h->latency_ms.n, n;

	/* all four rings have the same length; use the shortest to be safe */
	if (h->drop_rate.n < ring) ring = h->drop_rate.n;
	if (h->down_bps.n < ring) ring = h->down_bps.n;
	if (h->up_bps.n < ring) ring = h->up_bps.n;
	n = want < ring ? want : ring;
	if (n > h->current)
		n = (size_t)h->current;

	fputs("{\"ok\":true", f);
	kv_int(f, "current", (long long)h->current, 1);
	kv_int(f, "ring_size", (long long)ring, 1);
	kv_int(f, "samples", (long long)n, 1);
	kv_int(f, "interval_s", 1, 1);
	series(f, "pop_ping_latency_ms", &h->latency_ms, ring, h->current, n);
	series(f, "pop_ping_drop_rate", &h->drop_rate, ring, h->current, n);
	series(f, "downlink_throughput_bps", &h->down_bps, ring, h->current, n);
	series(f, "uplink_throughput_bps", &h->up_bps, ring, h->current, n);
	fputs("}\n", f);
}

void out_obstruction_map(FILE *f, const struct dish_obstruction_map *m)
{
	static const char *const frames[] = { "UNKNOWN", "EARTH", "UT" };
	size_t i;

	fputs("{\"ok\":true", f);
	kv_int(f, "rows", m->rows, 1);
	kv_int(f, "cols", m->cols, 1);
	kv_float(f, "min_elevation_deg", m->min_elevation_deg, 1);
	kv_float(f, "max_theta_deg", m->max_theta_deg, 1);
	kv_str(f, "frame", m->frame >= 0 && m->frame < 3 ? frames[m->frame] : "UNKNOWN", 1);
	/* -1 = no data; otherwise 0..1 rounded to 2 decimals to keep the JSON small */
	fputs(",\"snr\":[", f);
	for (i = 0; i < m->snr.n; i++) {
		float v = m->snr.v[i];
		if (i)
			fputc(',', f);
		if (isnan(v) || v < 0)
			fputs("-1", f);
		else
			fprintf(f, "%.2g", (double)(v > 1 ? 1 : v));
	}
	fputs("]}\n", f);
}
