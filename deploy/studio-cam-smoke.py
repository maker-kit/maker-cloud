#!/usr/bin/env python3
"""Verify User login and frozen CAM artifacts against local Studio endpoints."""

import argparse
import getpass
import hashlib
import http.client
import json
import secrets
import sys
import time
from pathlib import Path


def require(condition, message):
    if not condition:
        raise ValueError(message)


def request(port, method, path, body=None, headers=None):
    # Fixed loopback destination. http.client does not follow redirects.
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=15)
    try:
        connection.request(method, path, body, headers or {})
        response = connection.getresponse()
        return response.status, response.headers, response.read()
    finally:
        connection.close()


def encode(value):
    return json.dumps(value).encode()


def digest(value):
    return "sha256:" + hashlib.sha256(value).hexdigest()


def login(port, name, disposable):
    headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
    sequence = 0

    def mcp(method, params=None):
        nonlocal sequence
        sequence += 1
        message = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            message["params"] = params
        notification = method == "notifications/initialized"
        if not notification:
            message["id"] = sequence
        status, reply_headers, raw = request(port, "POST", "/mcp", encode(message), headers)
        require(status == (202 if notification else 200), f"User {method}: HTTP {status}")
        if notification:
            return None
        if reply_headers.get("Content-Type", "").startswith("text/event-stream"):
            raw = next((line[5:].strip() for line in raw.splitlines() if line.startswith(b"data:")), b"")
        reply = json.loads(raw)
        require(reply.get("id") == sequence and "error" not in reply, f"User {method}: invalid MCP result")
        return reply_headers, reply["result"]

    def call(tool, arguments):
        _, result = mcp("tools/call", {"name": tool, "arguments": arguments})
        require(not result.get("isError"), f"User {tool}: rejected")
        if "structuredContent" in result:
            return result["structuredContent"]
        return json.loads(result["content"][0]["text"])

    init_headers, initialized = mcp("initialize", {
        "protocolVersion": "2025-03-26",
        "capabilities": {},
        "clientInfo": {"name": "studio-cam-smoke", "version": "1"},
    })
    require(initialized["serverInfo"]["name"] == "maker-cloud/user", "Unexpected User MCP server")
    session_id = init_headers.get("Mcp-Session-Id")
    require(session_id, "User did not return an MCP session ID")
    headers["Mcp-Session-Id"] = session_id
    headers["MCP-Protocol-Version"] = initialized["protocolVersion"]
    try:
        mcp("notifications/initialized")
        password = secrets.token_urlsafe(24) if disposable else getpass.getpass("User password: ")
        credentials = {"name": name, "password": password}
        if disposable:
            call("account.register", credentials)
        session = call("account.login", credentials)
        profile = call("account.get_profile", {"token": session["token"]})
        require(profile["user_id"] == session["user_id"], "User profile/Login identity mismatch")
        return session["token"]
    finally:
        request(port, "DELETE", "/mcp", headers=headers)


def verify_case(port, token, name, case, archive, output_dir):
    headers = {"Authorization": "Bearer " + token}
    mime = "application/vnd.cavo.project+zip"
    if "archive_sha256" in case:
        require(digest(archive) == case["archive_sha256"], f"{name}: sample archive checksum mismatch")

    def cam_json(method, path, expected, value=None):
        request_headers = headers.copy()
        if value is not None:
            request_headers["Content-Type"] = "application/json"
        status, _, response = request(port, method, path, None if value is None else encode(value), request_headers)
        require(status == expected, f"{name} {method} {path}: HTTP {status}")
        return json.loads(response)

    status, _, response = request(port, "POST", "/v1/cam/archives", archive, {**headers, "Content-Type": mime})
    require(status == 201, f"{name} upload: HTTP {status}")
    reference = json.loads(response)["archive"]
    require((reference["sha256"], reference["size_bytes"], reference["mime_type"]) ==
            (digest(archive), len(archive), mime), f"{name} uploaded archive identity mismatch")
    source = case["source"]
    profile = {"id": "cavo-virtual-c-v1", "version": "1"}
    cam_request = {"schemaVersion": 1, "sourceRevision": source["revision"],
                   "machineProfile": profile, "toleranceMm": 0.05, **case["scope"]}
    payload = {"schema_version": 1, "idempotency_key": "studio-smoke-" + secrets.token_hex(16),
               "archive": reference, "source": source, "cam_request": cam_request, "sdk_version": "0.1.0"}
    created = cam_json("POST", "/v1/cam/jobs", 202, payload)
    job_id = created["job"]["job_id"]
    require(job_id.startswith("cam_") and job_id[4:].isalnum(), "Unexpected CAM job ID")
    path = f"/v1/cam/jobs/{job_id}"
    deadline = time.monotonic() + 60
    while True:
        job = cam_json("GET", path, 200)
        if job["status"] not in ("queued", "running"):
            break
        require(time.monotonic() < deadline, f"{name}: CAM task did not finish in 60s")
        time.sleep(0.1)
    require(job["status"] == "succeeded", f"{name}: terminal CAM status {job['status']}")
    imported = job["imported_source"]
    execution = job["execution"]
    require(job["frozen_input"]["source"] == source and imported["head_token"] == source["head_token"] and
            execution["requested"] == cam_request and
            execution["executed"] == {**cam_request, "sourceRevision": imported["revision"]},
            f"{name}: source or executed request mismatch")
    repeated = cam_json("POST", "/v1/cam/jobs", 200, payload)
    require(repeated["reused"] and repeated["job"]["job_id"] == job_id, f"{name}: idempotent request diverged")

    artifacts = {item["kind"]: item for item in job["artifacts"]}
    require(set(artifacts) == {"plan", "preview", "job"}, f"{name}: missing formal artifacts")
    files = {}
    for kind, item in artifacts.items():
        artifact_path = f"{path}/artifacts/{kind}"
        require(item["download"] == {"method": "GET", "url": artifact_path}, f"{name}: invalid {kind} path")
        status, response_headers, data = request(port, "GET", artifact_path, headers=headers)
        require(status == 200 and digest(data) == item["sha256"] and len(data) == item["size_bytes"] and
                response_headers.get("Content-Type") == item["mime_type"], f"{name}: {kind} readback mismatch")
        require(item["physical_machine"] is False, f"{name}: unexpected physical-machine artifact")
        files[kind] = data
    plan = json.loads(files["plan"])
    if "surfaceBindingId" in case["scope"]:
        require(execution["surface_placement"] == plan["surfacePlacement"] and
                execution["job_sha256"] == artifacts["job"]["sha256"] and execution["job_profile"] == profile and
                plan["surfaceBinding"]["id"] == case["scope"]["surfaceBindingId"] and
                execution["job_coordinate_space"] == plan["coordinateSpace"] == "surface-local" and
                execution["job_unit"] == plan["unit"] == "mm",
                f"{name}: surface execution metadata mismatch")
    else:
        require(plan["panelLayoutId"] == case["scope"]["panelLayoutId"] and
                plan["coordinateSpace"] == "sheet-layout" and plan["unit"] == "mm",
                f"{name}: panel execution metadata mismatch")
    if output_dir is not None:
        for kind, ext in (("plan", "json"), ("preview", "cborseq"), ("job", "gcode")):
            (output_dir / f"{job_id}-{kind}.{ext}").write_bytes(files[kind])
    print(json.dumps({
        "sample": name, "job_id": job_id, "status": job["status"], "source": source,
        "imported_source": imported, "worker": job["worker"]["worker_artifact_sha256"],
        "artifacts": {kind: {key: item[key] for key in ("sha256", "size_bytes", "mime_type")}
                      for kind, item in artifacts.items()},
    }))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cases", type=Path, help="JSON manifest with archive/source/scope for each case")
    parser.add_argument("--user-port", type=int, default=8081)
    parser.add_argument("--cam-port", type=int, default=8084)
    parser.add_argument("--output-dir", type=Path, help="existing directory for verified bytes")
    identity = parser.add_mutually_exclusive_group(required=True)
    identity.add_argument("--account", help="existing User name (password is prompted)")
    identity.add_argument("--register-isolated-user", action="store_true", help="register in a disposable User instance")
    args = parser.parse_args()
    if args.register_isolated_user and args.user_port == 8081:
        parser.error("disposable registration requires an isolated User port")
    if args.account is not None and not sys.stdin.isatty():
        parser.error("an interactive terminal is required for the password prompt")
    if args.output_dir is not None and not args.output_dir.is_dir():
        parser.error("--output-dir must be an existing directory")
    try:
        status, _, _ = request(args.cam_port, "GET", "/healthz")
        require(status == 200, f"CAM health: HTTP {status}")
        status, _, _ = request(args.cam_port, "GET", "/v1/cam/jobs/cam_unauthenticated")
        require(status == 401, f"CAM unauthenticated request returned HTTP {status}")
        name = args.account or "studio-smoke-" + secrets.token_hex(8)
        token = login(args.user_port, name, args.register_isolated_user)
        print("User login and profile authorization verified.")
        for case_name, case in json.loads(args.cases.read_bytes()).items():
            archive = (args.cases.parent / case["archive"]).read_bytes()
            verify_case(args.cam_port, token, case_name, case, archive, args.output_dir)
    except json.JSONDecodeError:
        print("Invalid JSON from a manifest or endpoint.", file=sys.stderr)
        return 1
    except (ValueError, OSError, KeyError, http.client.HTTPException) as err:
        print(f"Studio CAM smoke failed: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
