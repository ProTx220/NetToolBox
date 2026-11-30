/* SPDX-License-Identifier: MIT */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "dish.h"
#include "pb.h"

/* Request { oneof request { GetStatusRequest get_status = 1004; ... } } with
 * an empty sub-message: key(field, LEN) + length 0. */
static size_t encode_empty_field(uint8_t *out, uint32_t field)
{
	uint64_t key = ((uint64_t)field << 3) | PB_LEN;
	size_t n = 0;

	while (key >= 0x80) {
		out[n++] = (uint8_t)(key | 0x80);
		key >>= 7;
	}
	out[n++] = (uint8_t)key;
	out[n++] = 0; /* length */
	return n;
}

const uint8_t *dish_req_get_status(size_t *len)
{
	static uint8_t buf[8];
	*len = encode_empty_field(buf, 1004);
	return buf;
}

const uint8_t *dish_req_get_history(size_t *len)
{
	static uint8_t buf[8];
	*len = encode_empty_field(buf, 1007);
	return buf;
}

const uint8_t *dish_req_get_obstruction_map(size_t *len)
{
	static uint8_t buf[8];
	*len = encode_empty_field(buf, 2008);
	return buf;
}

const uint8_t *dish_req_reboot(size_t *len)
{
	static uint8_t buf[8];
	*len = encode_empty_field(buf, 1001);
	return buf;
}

const uint8_t *dish_req_stow(int unstow, size_t *len)
{
	static uint8_t buf[8];
	size_t n = encode_empty_field(buf, 2002); /* key + length 0 */
	if (unstow) {
		buf[n - 1] = 2;    /* DishStowRequest is 2 bytes long: */
		buf[n++] = 0x08;   /*   key: field 1, varint */
		buf[n++] = 0x01;   /*   unstow = true */
	}
	*len = n;
	return buf;
}

/* ------------------------------------------------------------------ status */
static void decode_device_info(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_LEN && f == 1)
			pb_string(&r, st->id, sizeof(st->id));
		else if (w == PB_LEN && f == 2)
			pb_string(&r, st->hardware_version, sizeof(st->hardware_version));
		else if (w == PB_LEN && f == 3)
			pb_string(&r, st->software_version, sizeof(st->software_version));
		else if (w == PB_LEN && f == 4)
			pb_string(&r, st->country_code, sizeof(st->country_code));
		else if (w == PB_VARINT && f == 5)
			st->utc_offset_s = (int32_t)pb_varint(&r);
		else if (w == PB_VARINT && f == 8)
			st->bootcount = (int32_t)pb_varint(&r);
		else
			pb_skip(&r, w);
	}
}

static void decode_device_state(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_VARINT && f == 1)
			st->uptime_s = pb_varint(&r);
		else
			pb_skip(&r, w);
	}
}

static void decode_obstruction(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_I32 && f == 1)
			st->fraction_obstructed = pb_float(&r);
		else if (w == PB_I32 && f == 4)
			st->obstruction_valid_s = pb_float(&r);
		else if (w == PB_VARINT && f == 5)
			st->currently_obstructed = pb_varint(&r) != 0;
		else if (w == PB_I32 && f == 6)
			st->avg_prolonged_obstruction_duration_s = pb_float(&r);
		else if (w == PB_I32 && f == 7)
			st->avg_prolonged_obstruction_interval_s = pb_float(&r);
		else if (w == PB_I32 && f == 9)
			st->time_obstructed = pb_float(&r);
		else
			pb_skip(&r, w);
	}
}

static void decode_alerts(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_VARINT && f < 32) {
			if (pb_varint(&r))
				st->alerts |= 1u << f;
		} else {
			pb_skip(&r, w);
		}
	}
}

static void decode_outage(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	st->has_outage = 1;
	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_VARINT && f == 1)
			st->outage_cause = (int)pb_varint(&r);
		else if (w == PB_VARINT && f == 2)
			st->outage_start_ns = (int64_t)pb_varint(&r);
		else if (w == PB_VARINT && f == 3)
			st->outage_duration_ns = pb_varint(&r);
		else
			pb_skip(&r, w);
	}
}

static void decode_gps(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_VARINT && f == 1)
			st->gps_valid = pb_varint(&r) != 0;
		else if (w == PB_VARINT && f == 2)
			st->gps_sats = (uint32_t)pb_varint(&r);
		else
			pb_skip(&r, w);
	}
}

static void decode_dish_status(pb_reader r, struct dish_status *st)
{
	uint32_t f;
	int w;

	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_LEN) {
			pb_reader s;
			switch (f) {
			case 1:    s = pb_sub(&r); decode_device_info(s, st); break;
			case 2:    s = pb_sub(&r); decode_device_state(s, st); break;
			case 1004: s = pb_sub(&r); decode_obstruction(s, st); break;
			case 1005: s = pb_sub(&r); decode_alerts(s, st); break;
			case 1014: s = pb_sub(&r); decode_outage(s, st); break;
			case 1015: s = pb_sub(&r); decode_gps(s, st); break;
			default:   pb_skip(&r, w);
			}
		} else if (w == PB_I32) {
			float v = pb_float(&r);
			switch (f) {
			case 1002: st->seconds_to_first_nonempty_slot = v; break;
			case 1003: st->pop_ping_drop_rate = v; break;
			case 1007: st->downlink_throughput_bps = v; break;
			case 1008: st->uplink_throughput_bps = v; break;
			case 1009: st->pop_ping_latency_ms = v; break;
			case 1011: st->boresight_azimuth_deg = v; break;
			case 1012: st->boresight_elevation_deg = v; break;
			default: break;
			}
		} else if (w == PB_VARINT) {
			uint64_t v = pb_varint(&r);
			switch (f) {
			case 1010: st->stow_requested = v != 0; break;
			case 1016: st->eth_speed_mbps = (int32_t)v; break;
			case 1017: st->mobility_class = (int)v; break;
			case 1018: st->is_snr_above_noise_floor = v != 0; break;
			case 1020: st->class_of_service = (int)v; break;
			case 1021: st->software_update_state = (int)v; break;
			case 1022: st->is_snr_persistently_low = v != 0; break;
			case 1030: st->swupdate_reboot_ready = v != 0; break;
			default: break;
			}
		} else {
			pb_skip(&r, w);
		}
	}
}

int dish_decode_status(const uint8_t *buf, size_t len, struct dish_status *st, char *err, size_t err_len)
{
	pb_reader r;
	uint32_t f;
	int w, found = 0;

	memset(st, 0, sizeof(*st));
	pb_init(&r, buf, len);
	while (pb_next(&r, &f, &w) > 0) {
		if (w == PB_LEN && f == 2004) {
			pb_reader s = pb_sub(&r);
			decode_dish_status(s, st);
			if (s.err)
				r.err = 1;
			found = 1;
		} else if (w == PB_VARINT && f == 3) {
			st->api_version = (int)pb_varint(&r);
		} else {
			pb_skip(&r, w);
		}
	}
	if (r.err) {
		snprintf(err, err_len, "malformed protobuf in status response");
		return -1;
	}
	if (!found) {
		snprintf(err, err_len, "response has no dish_get_status (not a dish? router-only API?)");
		return -1;
	}
	return 0;
}

/* ----------------------------------------------------------------- history */
static int series_push(struct dish_series *s, float v)
{
	float *p;

	if ((s->n & 255) == 0) {
		p = realloc(s->v, (s->n + 256) * sizeof(*p));
		if (!p)
			return -1;
		s->v = p;
	}
	s->v[s->n++] = v;
	return 0;
}

/* repeated float: packed (LEN) in proto3, but accept unpacked (I32) too */
static void read_floats(pb_reader *r, int wire, struct dish_series *s)
{
	if (wire == PB_I32) {
		if (series_push(s, pb_float(r)))
			r->err = 1;
	} else if (wire == PB_LEN) {
		pb_reader p = pb_sub(r);
		while (!p.err && p.p < p.end)
			if (series_push(s, pb_float(&p)))
				p.err = 1;
		if (p.err)
			r->err = 1;
	} else {
		pb_skip(r, wire);
	}
}

int dish_decode_history(const uint8_t *buf, size_t len, struct dish_history *h, char *err, size_t err_len)
{
	pb_reader r, s;
	uint32_t f;
	int w, found = 0;

	memset(h, 0, sizeof(*h));
	pb_init(&r, buf, len);
	while (pb_next(&r, &f, &w) > 0) {
		if (!(w == PB_LEN && f == 2006)) {
			pb_skip(&r, w);
			continue;
		}
		found = 1;
		s = pb_sub(&r);
		while (pb_next(&s, &f, &w) > 0) {
			switch (f) {
			case 1:
				if (w == PB_VARINT)
					h->current = pb_varint(&s);
				else
					pb_skip(&s, w);
				break;
			case 1001: read_floats(&s, w, &h->drop_rate); break;
			case 1002: read_floats(&s, w, &h->latency_ms); break;
			case 1003: read_floats(&s, w, &h->down_bps); break;
			case 1004: read_floats(&s, w, &h->up_bps); break;
			default: pb_skip(&s, w);
			}
		}
		if (s.err)
			r.err = 1;
	}
	if (r.err) {
		snprintf(err, err_len, "malformed protobuf in history response");
		dish_history_free(h);
		return -1;
	}
	if (!found) {
		snprintf(err, err_len, "response has no dish_get_history");
		return -1;
	}
	return 0;
}

void dish_history_free(struct dish_history *h)
{
	free(h->drop_rate.v);
	free(h->latency_ms.v);
	free(h->down_bps.v);
	free(h->up_bps.v);
	memset(h, 0, sizeof(*h));
}

/* --------------------------------------------------------- obstruction map */
int dish_decode_obstruction_map(const uint8_t *buf, size_t len, struct dish_obstruction_map *m,
				char *err, size_t err_len)
{
	pb_reader r, s;
	uint32_t f;
	int w, found = 0;

	memset(m, 0, sizeof(*m));
	pb_init(&r, buf, len);
	while (pb_next(&r, &f, &w) > 0) {
		if (!(w == PB_LEN && f == 2008)) {
			pb_skip(&r, w);
			continue;
		}
		found = 1;
		s = pb_sub(&r);
		while (pb_next(&s, &f, &w) > 0) {
			if (f == 1 && w == PB_VARINT)
				m->rows = (uint32_t)pb_varint(&s);
			else if (f == 2 && w == PB_VARINT)
				m->cols = (uint32_t)pb_varint(&s);
			else if (f == 3)
				read_floats(&s, w, &m->snr);
			else if (f == 4 && w == PB_I32)
				m->min_elevation_deg = pb_float(&s);
			else if (f == 5 && w == PB_I32)
				m->max_theta_deg = pb_float(&s);
			else if (f == 6 && w == PB_VARINT)
				m->frame = (int)pb_varint(&s);
			else
				pb_skip(&s, w);
		}
		if (s.err)
			r.err = 1;
	}
	if (r.err) {
		snprintf(err, err_len, "malformed protobuf in obstruction map response");
		dish_obstruction_map_free(m);
		return -1;
	}
	if (!found) {
		snprintf(err, err_len, "response has no dish_get_obstruction_map");
		return -1;
	}
	if ((uint64_t)m->rows * m->cols != m->snr.n) {
		snprintf(err, err_len, "obstruction map is %ux%u but has %zu values", m->rows, m->cols, m->snr.n);
		dish_obstruction_map_free(m);
		return -1;
	}
	return 0;
}

void dish_obstruction_map_free(struct dish_obstruction_map *m)
{
	free(m->snr.v);
	memset(m, 0, sizeof(*m));
}

int dish_response_has(const uint8_t *buf, size_t len, uint32_t field)
{
	pb_reader r;
	uint32_t f;
	int w;

	pb_init(&r, buf, len);
	while (pb_next(&r, &f, &w) > 0) {
		if (f == field)
			return 1;
		pb_skip(&r, w);
	}
	return 0;
}

/* ------------------------------------------------------------------- names */
const char *dish_outage_cause_name(int cause)
{
	static const char *const names[] = {
		"UNKNOWN", "BOOTING", "STOWED", "THERMAL_SHUTDOWN", "NO_SCHEDULE",
		"NO_SATS", "OBSTRUCTED", "NO_DOWNLINK", "NO_PINGS", "ACTUATOR_ACTIVITY",
		"CABLE_TEST", "SLEEPING", NULL, "SKY_SEARCH", "INHIBIT_RF",
	};
	if (cause >= 0 && cause < (int)(sizeof(names) / sizeof(names[0])) && names[cause])
		return names[cause];
	return "UNKNOWN";
}

const char *dish_mobility_class_name(int v)
{
	static const char *const names[] = { "STATIONARY", "NOMADIC", "MOBILE" };
	return v >= 0 && v < 3 ? names[v] : "UNKNOWN";
}

const char *dish_class_of_service_name(int v)
{
	static const char *const names[] = {
		"UNKNOWN", "CONSUMER", "BUSINESS", "BUSINESS_PLUS", "COMMERCIAL_AVIATION",
	};
	return v >= 0 && v < 5 ? names[v] : "UNKNOWN";
}

const char *dish_software_update_state_name(int v)
{
	static const char *const names[] = {
		"UNKNOWN", "IDLE", "FETCHING", "PRE_CHECK", "WRITING",
		"POST_CHECK", "REBOOT_REQUIRED", "DISABLED", "FAULTED",
	};
	return v >= 0 && v < 9 ? names[v] : "UNKNOWN";
}

const char *dish_alert_name(int bit)
{
	switch (bit) {
	case 1: return "motors_stuck";
	case 2: return "thermal_shutdown";
	case 3: return "thermal_throttle";
	case 4: return "unexpected_location";
	case 5: return "mast_not_near_vertical";
	case 6: return "slow_ethernet_speeds";
	case 7: return "roaming";
	case 8: return "install_pending";
	case 9: return "is_heating";
	case 10: return "power_supply_thermal_throttle";
	case 11: return "is_power_save_idle";
	case 14: return "dbf_telem_stale";
	case 16: return "low_motor_current";
	case 17: return "lower_signal_than_predicted";
	case 18: return "slow_ethernet_speeds_100";
	case 19: return "obstruction_map_reset";
	case 20: return "dish_water_detected";
	case 21: return "router_water_detected";
	case 22: return "upsu_router_port_slow";
	case 23: return "no_ethernet_link";
	default: return NULL;
	}
}
