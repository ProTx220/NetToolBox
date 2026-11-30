/*
 * Starlink dish telemetry: request encoding and response decoding.
 *
 * Field numbers come from SpaceX.API.Device (device.proto / dish.proto) as
 * published by the dish's own gRPC reflection service:
 *   Request.get_status = 1004        Response.dish_get_status = 2004
 *   Request.get_history = 1007       Response.dish_get_history = 2006
 *
 * SPDX-License-Identifier: MIT
 */
#ifndef DISH_H
#define DISH_H

#include <stddef.h>
#include <stdint.h>

#define DISH_GRPC_PATH "/SpaceX.API.Device.Device/Handle"

struct dish_status {
	/* DeviceInfo (1) */
	char id[96];
	char hardware_version[48];
	char software_version[96];
	char country_code[8];
	int32_t utc_offset_s;
	int32_t bootcount;
	/* DeviceState (2) */
	uint64_t uptime_s;

	float seconds_to_first_nonempty_slot; /* 1002 */
	float pop_ping_drop_rate;             /* 1003 */
	float downlink_throughput_bps;        /* 1007 */
	float uplink_throughput_bps;          /* 1008 */
	float pop_ping_latency_ms;            /* 1009 */
	int stow_requested;                   /* 1010 */
	float boresight_azimuth_deg;          /* 1011 */
	float boresight_elevation_deg;        /* 1012 */
	int32_t eth_speed_mbps;               /* 1016 */
	int mobility_class;                   /* 1017 */
	int is_snr_above_noise_floor;         /* 1018 */
	int class_of_service;                 /* 1020 */
	int software_update_state;            /* 1021 */
	int is_snr_persistently_low;          /* 1022 */
	int swupdate_reboot_ready;            /* 1030 */

	/* DishObstructionStats (1004) */
	int currently_obstructed;
	float fraction_obstructed;
	float time_obstructed;
	float obstruction_valid_s;
	float avg_prolonged_obstruction_duration_s;
	float avg_prolonged_obstruction_interval_s;

	/* DishAlerts (1005): bit N = alert field N */
	uint32_t alerts;

	/* DishOutage (1014) */
	int has_outage;
	int outage_cause;
	int64_t outage_start_ns;
	uint64_t outage_duration_ns;

	/* DishGpsStats (1015) */
	int gps_valid;
	uint32_t gps_sats;

	int api_version; /* Response.api_version (3) */
};

struct dish_series {
	float *v;
	size_t n;
};

struct dish_history {
	uint64_t current; /* total samples taken; ring index = current % len */
	struct dish_series drop_rate;  /* 1001 */
	struct dish_series latency_ms; /* 1002 */
	struct dish_series down_bps;   /* 1003 */
	struct dish_series up_bps;     /* 1004 */
};

struct dish_obstruction_map {
	uint32_t rows, cols;
	struct dish_series snr; /* rows*cols, row-major; -1 = no data, 0..1 = signal quality */
	float min_elevation_deg;
	float max_theta_deg;
	int frame; /* 0 unknown, 1 earth, 2 UT (dish) */
};

/* Serialized Request messages (static buffers). */
const uint8_t *dish_req_get_status(size_t *len);
const uint8_t *dish_req_get_history(size_t *len);
const uint8_t *dish_req_get_obstruction_map(size_t *len); /* dish_get_obstruction_map = 2008 */
const uint8_t *dish_req_reboot(size_t *len);               /* reboot = 1001 */
const uint8_t *dish_req_stow(int unstow, size_t *len);     /* dish_stow = 2002 {unstow = 1} */

int dish_decode_obstruction_map(const uint8_t *buf, size_t len, struct dish_obstruction_map *m,
				char *err, size_t err_len);
void dish_obstruction_map_free(struct dish_obstruction_map *m);
/* 1 if the Response carries oneof field `field` (e.g. 1001 for reboot). */
int dish_response_has(const uint8_t *buf, size_t len, uint32_t field);

/* Decode a Response. Return 0 on success, -1 if malformed or the expected
 * oneof is missing (err gets a message). */
int dish_decode_status(const uint8_t *buf, size_t len, struct dish_status *st, char *err, size_t err_len);
int dish_decode_history(const uint8_t *buf, size_t len, struct dish_history *h, char *err, size_t err_len);
void dish_history_free(struct dish_history *h);

const char *dish_outage_cause_name(int cause);
const char *dish_mobility_class_name(int v);
const char *dish_class_of_service_name(int v);
const char *dish_software_update_state_name(int v);
/* Name of alert bit N, or NULL if unknown. */
const char *dish_alert_name(int bit);

#endif
