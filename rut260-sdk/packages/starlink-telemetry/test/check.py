#!/usr/bin/env python3
"""Assertions on starlinkctl JSON output. Usage: check.py <case> < output.json"""
import json
import math
import sys


def close(a, b, rel=1e-5):
    assert a is not None and math.isclose(a, b, rel_tol=rel, abs_tol=1e-9), f"{a} != {b}"


def status_common(d):
    assert d["ok"] is True, d
    assert d["api_version"] == 29
    dev = d["device"]
    assert dev["id"] == "ut01000000-00000000-0042abcd"
    assert dev["hardware_version"] == "rev3_proto2"
    assert dev["software_version"] == "2026.11.20.mr12345"
    assert dev["country_code"] == "UA"
    assert dev["utc_offset_s"] == -7200, dev["utc_offset_s"]
    assert dev["bootcount"] == 17
    assert d["uptime_s"] == 86461
    close(d["pop_ping_latency_ms"], 38.75)
    close(d["pop_ping_drop_rate"], 0.0125)
    close(d["downlink_throughput_bps"], 123456.5)
    close(d["uplink_throughput_bps"], 23456.25)
    close(d["seconds_to_first_nonempty_slot"], 0.5)
    o = d["obstruction"]
    assert o["currently_obstructed"] is True
    close(o["fraction_obstructed"], 0.0315)
    close(o["time_obstructed"], 0.002)
    close(o["valid_s"], 3600.0)
    close(o["avg_prolonged_obstruction_duration_s"], 2.5)
    close(o["avg_prolonged_obstruction_interval_s"], 900.0)
    close(d["boresight_azimuth_deg"], -12.5)
    close(d["boresight_elevation_deg"], 64.25)
    assert d["gps"] == {"valid": True, "sats": 13}
    assert d["eth_speed_mbps"] == 1000
    assert d["mobility_class"] == "NOMADIC"
    assert d["class_of_service"] == "BUSINESS"
    assert d["software_update_state"] == "IDLE"
    assert d["is_snr_above_noise_floor"] is True
    assert d["stow_requested"] is False
    assert sorted(d["alerts"]) == ["no_ethernet_link", "roaming", "thermal_throttle"], d["alerts"]


def main():
    case = sys.argv[1]
    raw = sys.stdin.read()
    d = json.loads(raw)
    if case == "status":
        status_common(d)
        assert d["state"] == "CONNECTED" and d["outage"] is None
    elif case == "status-outage":
        status_common(d)
        assert d["state"] == "OBSTRUCTED", d["state"]
        assert d["outage"]["cause"] == "OBSTRUCTED"
        assert d["outage"]["start_ns"] == 1795600000000000000
        close(d["outage"]["duration_s"], 2.5)
    elif case == "history5":
        assert d["ok"] and d["current"] == 1234 and d["ring_size"] == 900 and d["samples"] == 5, d
        # newest sample is ring index 333 -> chronological 329..333
        assert d["pop_ping_latency_ms"] == [329, 330, 331, 332, 333], d["pop_ping_latency_ms"]
        for got, want in zip(d["pop_ping_drop_rate"], [0.329, 0.33, 0.331, 0.332, 0.333]):
            close(got, want)
        assert d["downlink_throughput_bps"] == [329000, 330000, 331000, 332000, 333000]
        assert d["uplink_throughput_bps"] == [32900, 33000, 33100, 33200, 33300]
    elif case == "history900":
        assert d["samples"] == 900 and len(d["pop_ping_latency_ms"]) == 900
        # wraps around the ring: oldest = 334, newest = 333
        assert d["pop_ping_latency_ms"][0] == 334 and d["pop_ping_latency_ms"][-1] == 333
    elif case == "grpc-error":
        assert d["ok"] is False and "gRPC status 7" in d["error"] and "mock says no" in d["error"], d
    elif case == "conn-error":
        assert d["ok"] is False and d["error"], d
    elif case == "map":
        assert d["ok"] and d["rows"] == 8 and d["cols"] == 8 and d["frame"] == "EARTH", d
        assert len(d["snr"]) == 64 and d["snr"][0] == -1
        close(d["snr"][9], 9 / 64, rel=0.05)  # 2 significant digits
        close(d["min_elevation_deg"], 25.0)
        close(d["max_theta_deg"], 65.0)
    elif case.startswith("action-"):
        assert d == {"ok": True, "action": case[len("action-"):]}, d
    elif case == "stowed":
        assert d["ok"] and d["stow_requested"] is True, d
    elif case == "unstowed":
        assert d["ok"] and d["stow_requested"] is False, d
    elif case == "rebooted":
        assert d["ok"] and d["uptime_s"] == 3, d
    elif case == "events-seq":
        got = [(e["event"], e["detail"]) for e in d]
        want = [
            ("alert_on", "thermal_throttle"),
            ("outage_start", "OBSTRUCTED"),
            ("alert_on", "motors_stuck"),
            ("dish_rebooted", "uptime 12s"),
            ("alert_off", "motors_stuck"),
            ("alert_off", "thermal_throttle"),
        ]
        assert got[0][0] == "monitor_started", got
        # outage_end carries the measured duration; check it separately
        ends = [g for g in got if g[0] == "outage_end"]
        assert len(ends) == 1 and ends[0][1].startswith("OBSTRUCTED, "), got
        rest = [g for g in got[1:] if g[0] != "outage_end"]
        assert rest == want, rest
        assert all(isinstance(e["ts"], int) and e["ts"] > 1.7e9 for e in d)
    elif case == "events-unreachable":
        got = [e["event"] for e in d]
        assert got == ["monitor_started", "dish_unreachable"], got
    elif case == "status-cache-error":
        assert d["ok"] is False and d["error"], d
    else:
        raise SystemExit(f"unknown case {case}")
    print(f"PASS {case}")


if __name__ == "__main__":
    main()
