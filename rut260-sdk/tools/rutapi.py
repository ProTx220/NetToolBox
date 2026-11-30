#!/usr/bin/env python3
"""rutapi - tiny client for the RutOS REST API (RUT260 and other Teltonika routers).

Standard library only (Python 3.8+), works on Windows and Linux.

    python rutapi.py -H 192.168.1.1 get /system/device/status
    python rutapi.py get /rut260_hello_f/status
    python rutapi.py put /rut260_hello_c/config/main '{"message":"hi"}'
    python rutapi.py post /rut260_hello_f/actions/set_message '{"message":"hi"}'
    python rutapi.py pm-upload out/00.07.24.8/rut260_hello.tar.gz

Paths may be given with or without the leading /api. For put/post the JSON
argument is the value of "data" (the wrapper {"data": ...} is added).

Password: --password, $RUT_PASSWORD, or an interactive prompt. Never stored.
The router's certificate is self-signed, so TLS verification is off unless
--verify is given.

As a library:

    from rutapi import Router
    r = Router("192.168.1.1", "admin", "secret")
    print(r.get("/system/device/status"))
"""
from __future__ import annotations

import argparse
import getpass
import json
import mimetypes
import os
import ssl
import sys
import time
import uuid
import urllib.error
import urllib.request
from typing import Any, Optional


class ApiError(RuntimeError):
    def __init__(self, status: int, body: Any):
        self.status = status
        self.body = body
        msg = body
        if isinstance(body, dict) and body.get("errors"):
            msg = "; ".join(
                f"{e.get('error')} (code {e.get('code')}, {e.get('source')})" for e in body["errors"]
            )
        super().__init__(f"HTTP {status}: {msg}")


class Router:
    """Session against one router. Logs in lazily and renews the JWT (~5 min TTL)."""

    def __init__(self, host: str, username: str = "admin", password: str = "",
                 https: bool = True, verify: bool = False, timeout: float = 30.0):
        scheme = "https" if https else "http"
        self.base = f"{scheme}://{host}"
        self.username = username
        self.password = password
        self.timeout = timeout
        self._token: Optional[str] = None
        self._token_deadline = 0.0
        self._ctx = ssl.create_default_context()
        if not verify:
            self._ctx.check_hostname = False
            self._ctx.verify_mode = ssl.CERT_NONE

    # -- low level ---------------------------------------------------------
    @staticmethod
    def _path(path: str) -> str:
        path = "/" + path.lstrip("/")
        return path if path.startswith("/api/") or path == "/api" else "/api" + path

    def _send(self, method: str, path: str, body: Optional[bytes] = None,
              headers: Optional[dict] = None, auth: bool = True) -> Any:
        hdrs = {"Accept": "application/json"}
        if headers:
            hdrs.update(headers)
        if auth:
            hdrs["Authorization"] = "Bearer " + self.token()
        req = urllib.request.Request(self.base + self._path(path), data=body, method=method, headers=hdrs)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout, context=self._ctx) as resp:
                raw = resp.read()
                status = resp.status
        except urllib.error.HTTPError as e:
            raw, status = e.read(), e.code
        try:
            parsed = json.loads(raw.decode("utf-8")) if raw else None
        except (UnicodeDecodeError, json.JSONDecodeError):
            parsed = raw  # binary download (e.g. backup)
        if status >= 400 or (isinstance(parsed, dict) and parsed.get("success") is False):
            raise ApiError(status, parsed)
        return parsed

    def token(self) -> str:
        if self._token and time.monotonic() < self._token_deadline:
            return self._token
        body = json.dumps({"username": self.username, "password": self.password}).encode()
        res = self._send("POST", "/login", body, {"Content-Type": "application/json"}, auth=False)
        data = res.get("data", {}) if isinstance(res, dict) else {}
        if not data.get("token"):
            raise ApiError(401, res)
        self._token = data["token"]
        self._token_deadline = time.monotonic() + max(10, int(data.get("expires", 299)) - 15)
        return self._token

    # -- REST verbs -----------------------------------------------------------
    def get(self, path: str) -> Any:
        return self._send("GET", path)

    def _json(self, method: str, path: str, data: Any) -> Any:
        body = json.dumps({"data": data}).encode() if data is not None else None
        return self._send(method, path, body, {"Content-Type": "application/json"})

    def post(self, path: str, data: Any = None) -> Any:
        return self._json("POST", path, data)

    def put(self, path: str, data: Any) -> Any:
        return self._json("PUT", path, data)

    def delete(self, path: str, data: Any = None) -> Any:
        return self._json("DELETE", path, data)

    def upload(self, path: str, file_path: str, field: str = "file", fields: Optional[dict] = None) -> Any:
        boundary = uuid.uuid4().hex
        parts = []
        for k, v in (fields or {}).items():
            parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{k}"\r\n\r\n{v}\r\n'.encode())
        name = os.path.basename(file_path)
        ctype = mimetypes.guess_type(name)[0] or "application/octet-stream"
        with open(file_path, "rb") as f:
            content = f.read()
        parts.append(
            f'--{boundary}\r\nContent-Disposition: form-data; name="{field}"; filename="{name}"\r\n'
            f"Content-Type: {ctype}\r\n\r\n".encode() + content + b"\r\n"
        )
        parts.append(f"--{boundary}--\r\n".encode())
        return self._send("POST", path, b"".join(parts),
                          {"Content-Type": f"multipart/form-data; boundary={boundary}"})

    def logout(self) -> None:
        if self._token:
            try:
                self._send("POST", "/logout")
            finally:
                self._token = None


def _parse_data(text: Optional[str]) -> Any:
    if text is None:
        return None
    if text.startswith("@"):
        with open(text[1:], encoding="utf-8") as f:
            text = f.read()
    return json.loads(text)


def main(argv=None) -> int:
    p = argparse.ArgumentParser(description="RutOS REST API client", epilog=__doc__,
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("-H", "--host", default=os.environ.get("RUT_HOST", "192.168.1.1"))
    p.add_argument("-u", "--user", default=os.environ.get("RUT_USER", "admin"))
    p.add_argument("-p", "--password", default=os.environ.get("RUT_PASSWORD"))
    p.add_argument("--http", action="store_true", help="plain HTTP instead of HTTPS")
    p.add_argument("--verify", action="store_true", help="verify the TLS certificate")
    sub = p.add_subparsers(dest="cmd", required=True)
    g = sub.add_parser("get", help="GET a path")
    g.add_argument("path")
    for verb in ("post", "put", "delete"):
        s = sub.add_parser(verb, help=f"{verb.upper()} a path with JSON data ('@file.json' reads a file)")
        s.add_argument("path")
        s.add_argument("data", nargs="?")
    up = sub.add_parser("upload", help="multipart upload to an endpoint")
    up.add_argument("path")
    up.add_argument("file")
    up.add_argument("--field", default="file")
    pm = sub.add_parser("pm-upload", help="upload a Package Manager archive/ipk and install it")
    pm.add_argument("file")
    sub.add_parser("whoami", help="log in and print device model/firmware")
    a = p.parse_args(argv)

    password = a.password if a.password is not None else getpass.getpass(f"{a.user}@{a.host} password: ")
    r = Router(a.host, a.user, password, https=not a.http, verify=a.verify)
    try:
        if a.cmd == "get":
            res = r.get(a.path)
        elif a.cmd in ("post", "put", "delete"):
            res = getattr(r, a.cmd)(a.path, _parse_data(a.data))
        elif a.cmd == "upload":
            res = r.upload(a.path, a.file, a.field)
        elif a.cmd == "pm-upload":
            # Same flow as the WebUI: upload, then install the uploaded package offline.
            # (Endpoint names from the 7.2x OpenAPI spec; not yet verified on hardware.)
            res = r.upload("/package_manager/actions/upload_package", a.file)
            data = res.get("data") if isinstance(res, dict) else None
            first = data[0] if isinstance(data, list) and data else data if isinstance(data, dict) else {}
            name = first.get("name") or first.get("package") if isinstance(first, dict) else None
            if name:
                res = r.post("/package_manager/actions/install_package", {"package": name, "custom": "1"})
        else:  # whoami
            d = r.get("/system/device/status").get("data", {})
            st = d.get("static", {})
            res = {k: st.get(k) for k in ("device_name", "fw_version", "kernel", "board_name", "system")}
        if isinstance(res, (bytes, bytearray)):
            sys.stdout.buffer.write(res)
        else:
            print(json.dumps(res, indent=2, ensure_ascii=False))
        return 0
    except ApiError as e:
        print(e, file=sys.stderr)
        return 2
    except (urllib.error.URLError, OSError) as e:
        print(f"connection error: {e}", file=sys.stderr)
        return 3
    finally:
        try:
            r.logout()
        except Exception:  # noqa: BLE001 - best effort
            pass


if __name__ == "__main__":
    sys.exit(main())
