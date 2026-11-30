#!/usr/bin/env python3
"""Mock Starlink dish: gRPC (HTTP/2) on --port and gRPC-Web (HTTP/1.1) on --web-port.

    python3 mock_dish.py --port 19200 --web-port 19201 [--outage] [--fail]

Needs: pip install grpcio grpcio-tools protobuf; mock_dish_pb2.py is generated
by run_tests.sh from mock_dish.proto.
"""
import argparse
import struct
import threading
from concurrent import futures
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import grpc

import mock_dish_pb2 as pb

RING = 900
CURRENT = 1234  # newest sample index = (CURRENT - 1) % RING = 333


def status_response(outage: bool) -> pb.Response:
    s = pb.DishGetStatusResponse(
        device_info=pb.DeviceInfo(id="ut01000000-00000000-0042abcd", hardware_version="rev3_proto2",
                                  software_version="2026.11.20.mr12345", country_code="UA",
                                  utc_offset_s=-7200, bootcount=17, build_id="ignored"),
        device_state=pb.DeviceState(uptime_s=86461),
        alerts=pb.DishAlerts(thermal_throttle=True, roaming=True, no_ethernet_link=True),
        gps_stats=pb.DishGpsStats(gps_valid=True, gps_sats=13),
        seconds_to_first_nonempty_slot=0.5,
        pop_ping_drop_rate=0.0125,
        downlink_throughput_bps=123456.5,
        uplink_throughput_bps=23456.25,
        pop_ping_latency_ms=38.75,
        obstruction_stats=pb.DishObstructionStats(currently_obstructed=True, fraction_obstructed=0.0315,
                                                  time_obstructed=0.002, valid_s=3600.0, patches_valid=42,
                                                  avg_prolonged_obstruction_duration_s=2.5,
                                                  avg_prolonged_obstruction_interval_s=900.0,
                                                  avg_prolonged_obstruction_valid=True),
        stow_requested=False,
        boresight_azimuth_deg=-12.5,
        boresight_elevation_deg=64.25,
        eth_speed_mbps=1000,
        mobility_class=1,
        is_snr_above_noise_floor=True,
        class_of_service=2,
        software_update_state=1,
        config=pb.Extra(a="unknown nested", b=[1, 2, 3]),
        connected_routers=["Router-010000000000000000123456"],
        some_double=3.14,
        some_fixed=0xDEADBEEF,
    )
    if outage:
        s.outage.CopyFrom(pb.DishOutage(cause=6, start_timestamp_ns=1795600000000000000,
                                        duration_ns=2_500_000_000, did_switch=True))
    return pb.Response(id=7, api_version=29, dish_get_status=s)


def history_response() -> pb.Response:
    idx = [float(i) for i in range(RING)]
    return pb.Response(api_version=29, dish_get_history=pb.DishGetHistoryResponse(
        current=CURRENT,
        pop_ping_latency_ms=idx,
        pop_ping_drop_rate=[i / 1000.0 for i in range(RING)],
        downlink_throughput_bps=[i * 1000.0 for i in range(RING)],
        uplink_throughput_bps=[i * 100.0 for i in range(RING)],
        outages=[pb.DishOutage(cause=6, duration_ns=1)],
    ))


MAP_N = 8  # real dishes send 123x123; a small grid keeps the test readable


def obstruction_map_response() -> pb.Response:
    # row r, col c: -1 outside the sky circle, else (r*N + c) / (N*N)
    snr = []
    for r in range(MAP_N):
        for c in range(MAP_N):
            snr.append(-1.0 if (r, c) == (0, 0) else (r * MAP_N + c) / (MAP_N * MAP_N))
    return pb.Response(dish_get_obstruction_map=pb.DishGetObstructionMapResponse(
        num_rows=MAP_N, num_cols=MAP_N, snr=snr, min_elevation_deg=25.0, max_theta_deg=65.0,
        map_reference_frame=1))


class State:
    stowed = False
    rebooted = False
    calls = 0


def sequence_status(n: int) -> pb.Response:
    """--sequence: 1 = ok + thermal_throttle, 2 = outage + motors_stuck, 3+ = ok, rebooted, no alerts"""
    r = status_response(outage=(n == 2))
    s = r.dish_get_status
    s.alerts.Clear()
    if n <= 2:
        s.alerts.thermal_throttle = True
    if n == 2:
        s.alerts.motors_stuck = True
    if n >= 3:
        s.device_state.uptime_s = 12
    return r


def handle(req: pb.Request, args) -> pb.Response:
    kind = req.WhichOneof("request")
    if kind == "get_status":
        State.calls += 1
        r = sequence_status(State.calls) if args.sequence else status_response(args.outage)
        r.dish_get_status.stow_requested = State.stowed
        if State.rebooted:
            r.dish_get_status.device_state.uptime_s = 3
        return r
    if kind == "get_history":
        return history_response()
    if kind == "dish_get_obstruction_map":
        return obstruction_map_response()
    if kind == "dish_stow":
        State.stowed = not req.dish_stow.unstow
        return pb.Response(dish_stow=pb.DishStowResponse())
    if kind == "reboot":
        State.rebooted = True
        return pb.Response(reboot=pb.RebootResponse())
    return pb.Response()


class Servicer:
    def __init__(self, args):
        self.args = args

    def Handle(self, request, context):
        if self.args.fail:
            context.abort(grpc.StatusCode.PERMISSION_DENIED, "mock says no")
        return handle(request, self.args)


def grpc_server(args):
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=4))
    handler = grpc.method_handlers_generic_handler("SpaceX.API.Device.Device", {
        "Handle": grpc.unary_unary_rpc_method_handler(
            Servicer(args).Handle,
            request_deserializer=pb.Request.FromString,
            response_serializer=pb.Response.SerializeToString),
    })
    server.add_generic_rpc_handlers((handler,))
    server.add_insecure_port(f"127.0.0.1:{args.port}")
    server.start()
    return server


def web_server(args):
    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def do_POST(self):
            body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
            if self.path != "/SpaceX.API.Device.Device/Handle" or len(body) < 5:
                self.send_error(404)
                return
            (n,) = struct.unpack(">I", body[1:5])
            req = pb.Request.FromString(body[5:5 + n])
            msg = handle(req, args).SerializeToString()
            trailer = b"grpc-status:0\r\ngrpc-message:\r\n"
            out = b"\x00" + struct.pack(">I", len(msg)) + msg + b"\x80" + struct.pack(">I", len(trailer)) + trailer
            self.send_response(200)
            self.send_header("Content-Type", "application/grpc-web+proto")
            self.send_header("Content-Length", str(len(out)))
            self.end_headers()
            self.wfile.write(out)

    srv = ThreadingHTTPServer(("127.0.0.1", args.web_port), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--port", type=int, default=19200)
    ap.add_argument("--web-port", type=int, default=19201)
    ap.add_argument("--outage", action="store_true")
    ap.add_argument("--fail", action="store_true")
    ap.add_argument("--sequence", action="store_true", help="status changes on every call (monitor test)")
    args = ap.parse_args()
    g = grpc_server(args)
    web_server(args)
    print("ready", flush=True)
    g.wait_for_termination()


if __name__ == "__main__":
    main()
