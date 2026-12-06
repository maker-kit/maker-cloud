#!/usr/bin/env python3
"""Disposable loopback User, CAM, IoT, object store and virtual device lab."""

import argparse
from contextlib import ExitStack
from http.client import HTTPConnection, HTTPException
from ipaddress import IPv4Address
import json
import os
from pathlib import Path
import secrets
import select
import signal
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parent.parent
HOST = "127.0.0.1"


def run(args, **kwargs):
    result = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=180, **kwargs)
    if result.returncode:
        raise RuntimeError(f"{args[0]} {args[1]} exited {result.returncode}")
    return result.stdout


def wait_for(label, check, seconds=40):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            result = check()
            if result:
                return result
        except (OSError, RuntimeError, HTTPException):
            pass
        time.sleep(0.25)
    raise RuntimeError(f"{label} did not become ready")


def http(port, path, method="GET", body=None, headers=None):
    connection = HTTPConnection(HOST, port, timeout=2)
    try:
        connection.request(method, path, body=body, headers=headers or {})
        reply = connection.getresponse()
        return reply.status, reply.read()
    finally:
        connection.close()


def open_ports(count, host=HOST):
    with ExitStack() as stack:
        ports = []
        for _ in range(count):
            listener = stack.enter_context(socket.socket())
            listener.bind((host, 0))
            ports.append(listener.getsockname()[1])
        return ports


def process(stack, root, name, args, env, *, stdout=None):
    # Runtime diagnostics may contain disposable identity state. Keep them private.
    sink = stack.enter_context((root / f"{name}.log").open("wb"))
    child = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=stdout or sink, stderr=sink, env=env)

    def stop():
        if child.poll() is None:
            child.terminate()
            try:
                child.wait(timeout=8)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()
    stack.callback(stop)
    return child


def expose_storage(stack, host, upstream_port):
    # Docker Desktop cannot publish to a specific macOS LAN IP. Forward TCP
    # on that interface so both namespaces use the same unmodified HTTP Host.
    class Handler(socketserver.BaseRequestHandler):
        def handle(self):
            try:
                with socket.create_connection((HOST, upstream_port), timeout=4) as upstream:
                    sockets = (self.request, upstream)
                    for conn in sockets:
                        conn.settimeout(15)
                    while True:
                        readable, _, _ = select.select(sockets, (), (), 20)
                        if not readable:
                            return
                        for source in readable:
                            data = source.recv(64 * 1024)
                            if not data:
                                return
                            (upstream if source is self.request else self.request).sendall(data)
            except OSError:
                pass

    server = stack.enter_context(socketserver.ThreadingTCPServer((host, 0), Handler))
    server.daemon_threads = True
    threading.Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.shutdown)
    return server.server_address[1]


def launch(args, stack, root):
    endpoint = os.environ.get("DOCKER_HOST") if "DOCKER_CONTEXT" not in os.environ else None
    if not endpoint:
        context = run(["docker", "context", "show"]).decode().strip()
        endpoint = run(["docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}", context]).decode().strip()
    if not endpoint.startswith("unix://"):
        raise RuntimeError("Select a local Docker Unix socket")
    prefix = "cavo-studio-lab-" + secrets.token_hex(6)
    network = run(["docker", "network", "create", prefix]).decode().strip()
    stack.callback(lambda: run(["docker", "network", "rm", network]))
    user_port, cam_port, iot_port, panel_port, gateway_port, pg_port, broker_port, s3_port = open_ports(8)
    storage_host = args.desktop_smoke or HOST
    signed_port = expose_storage(stack, storage_host, s3_port) if args.desktop_smoke else s3_port
    storage_origin = f"http://{storage_host}:{signed_port}"
    origin = lambda port: f"http://{HOST}:{port}"
    # Child services use only the configuration assembled here.
    env = {key: os.environ[key] for key in ("PATH", "TMPDIR", "LANG") if key in os.environ}
    pg_secret, broker_secret, admin_secret, s3_secret = [secrets.token_hex(24) for _ in range(4)]
    s3_access = "lab" + secrets.token_hex(8)
    signing_key = run(["openssl", "genpkey", "-algorithm", "ED25519"])
    public_key = run(["openssl", "pkey", "-pubout"], input=signing_key).decode()

    def container(label, options, image, command=(), extra_env=None, files=(), network_mode=network):
        name = prefix + "-" + label
        variables = extra_env or {}
        flags = [item for key in variables for item in ("-e", key)]
        identifier = run(["docker", "create", "--pull=never", "--name", name, "--network", network_mode, *options, *flags,
                          image, *command], env={**os.environ, **variables}).decode().strip()
        def stop():
            result = subprocess.run(["docker", "rm", "-fv", identifier], capture_output=True, timeout=15)
            if result.returncode and b"No such container" not in result.stderr:
                print(f"Studio lab: Docker cleanup failed for {name}", file=sys.stderr)
        stack.callback(stop)
        for file, target in files:
            run(["docker", "cp", str(file), f"{identifier}:{target}"])
        try:
            run(["docker", "start", identifier])
        except RuntimeError as err:
            raise RuntimeError(f"{label}: {err}") from err
        return identifier

    pg = container("pg", ["--network-alias", "studio-lab-pg", "-p", f"{HOST}:{pg_port}:5432"], "postgres:16.10-alpine",
                   extra_env={"POSTGRES_PASSWORD": pg_secret})
    broker = container("broker", ["--network-alias", "studio-lab-broker", "-p", f"{HOST}:{broker_port}:1883",
                       "--entrypoint", "/bin/sh",
                       "-v", f"{ROOT}/deploy/mosquitto/mosquitto.conf:/mosquitto/config/mosquitto.conf:ro",
                       "-v", f"{ROOT}/deploy/mosquitto/entrypoint.sh:/lab-entrypoint.sh:ro"],
                       "eclipse-mosquitto:2.0.22", ["/lab-entrypoint.sh"],
                       {"MOSQUITTO_ADMIN_USER": "dynsec-admin", "MOSQUITTO_ADMIN_PASSWORD": admin_secret,
                        "MOSQUITTO_CLOUD_USER": "cloud", "MOSQUITTO_CLOUD_PASSWORD": broker_secret})
    s3_config = root / "s3.json"
    s3_config.write_text(json.dumps({"identities": [{"name": "lab-s3",
        "credentials": [{"accessKey": s3_access, "secretKey": s3_secret}],
        "actions": ["Admin", "Read", "List", "Tagging", "Write"]}]}))
    # The host temp directory is private. The copied file is read by the
    # unprivileged user inside this disposable container.
    s3_config.chmod(0o644)
    s3 = container("s3", ["--hostname", "studio-lab-s3", "-p", f"{HOST}:{s3_port}:8333"],
                   "chrislusf/seaweedfs:4.51",
                   ["server", "-ip=studio-lab-s3", "-ip.bind=0.0.0.0", "-dir=/data",
                    "-filer", "-s3", "-s3.config=/lab-s3.json", "-s3.port=8333"],
                   files=[(s3_config, "/lab-s3.json")])
    wait_for("PostgreSQL", lambda: run(["docker", "exec", pg, "pg_isready", "-h", HOST, "-U", "postgres"]))
    run(["docker", "exec", "-i", pg, "psql", "-q", "-v", "ON_ERROR_STOP=1", "-U", "postgres"],
        input=(ROOT / "services/user/migrations/0001_accounts.sql").read_bytes())
    wait_for("Mosquitto dynsec", lambda: broker_ready(broker))
    try:
        wait_for("SeaweedFS", lambda: probe_storage(storage_host, signed_port), seconds=18)
    except RuntimeError as err:
        state = run(["docker", "inspect", "--format", "{{.State.Status}}/{{.State.ExitCode}}", s3]).decode().strip()
        raise RuntimeError(f"SeaweedFS bootstrap failed ({state})") from err
    run(["docker", "exec", "-i", "-e", "SEAWEEDFS_MASTER=127.0.0.1:9333",
         "-e", "SEAWEEDFS_S3_IDENTITY=lab-s3", s3, "/bin/sh", "-s"],
        input=(ROOT / "deploy/seaweedfs/init.sh").read_bytes())
    for label, value in (("broker", broker_secret), ("broker-admin", admin_secret)):
        (root / label).write_text(value)
    pg_url = f"postgres://postgres:{pg_secret}@{HOST}:{pg_port}/postgres?sslmode=disable"
    broker_url = f"mqtt://{HOST}:{broker_port}"
    process(stack, root, "user", [args.user], {**env, "USER_LISTEN_ADDR": f"{HOST}:{user_port}",
            "USER_DATABASE_URL": pg_url, "USER_SIGNING_PRIVATE_KEY": signing_key.decode()})
    process(stack, root, "cam", [args.cam], {**env, "CAM_LISTEN_ADDR": f"{HOST}:{cam_port}",
            "CAM_WORKER_PATH": args.worker, "CAM_OBJECT_ROOT": str(root / "cam-objects"),
            "CAM_STATE_ROOT": str(root / "cam-state"), "CAM_USER_VERIFICATION_PUBLIC_KEY": public_key,
            "CAM_BROWSER_UPLOAD_ENABLED": "1"})
    iot_env = {"IOT_HTTP_ADDR": f"{HOST}:{iot_port}",
            "IOT_DATABASE_URL": pg_url, "IOT_BROKER_URL": broker_url, "IOT_PUBLIC_BROKER_URL": broker_url,
            "IOT_BROKER_USERNAME": "cloud", "IOT_BROKER_PASSWORD_FILE": str(root / "broker"),
            "IOT_BROKER_ADMIN_USERNAME": "dynsec-admin", "IOT_BROKER_ADMIN_PASSWORD_FILE": str(root / "broker-admin"),
            "IOT_USER_VERIFICATION_PUBLIC_KEY": public_key, "IOT_DEVICE_ONBOARDING_ENABLED": "true",
            "IOT_BROWSER_WS_ENABLED": "true", "IOT_S3_ENDPOINT": storage_origin,
            "IOT_S3_BUCKET": "iot-private", "IOT_S3_PATH_STYLE": "true",
            "AWS_ACCESS_KEY_ID": s3_access, "AWS_SECRET_ACCESS_KEY": s3_secret}
    if args.desktop_smoke:
        isolated_mqtt = "mqtt://studio-lab-broker:1883"
        iot_env.update({"IOT_HTTP_ADDR": ":8080", "IOT_BROWSER_WS_ENABLED": "false",
                        "IOT_DATABASE_URL": f"postgres://postgres:{pg_secret}@studio-lab-pg:5432/postgres?sslmode=disable",
                        "IOT_BROKER_URL": isolated_mqtt, "IOT_PUBLIC_BROKER_URL": isolated_mqtt,
                        "IOT_BROKER_PASSWORD_FILE": "/tmp/lab-broker", "IOT_BROKER_ADMIN_PASSWORD_FILE": "/tmp/lab-broker-admin"})
        iot = container("iot", ["-p", f"{HOST}:{iot_port}:8080", "--entrypoint", "/tmp/lab-iot"],
                        "alpine:3.21.2", extra_env=iot_env,
                        files=[(args.iot, "/tmp/lab-iot"), (root / "broker", "/tmp/lab-broker"),
                               (root / "broker-admin", "/tmp/lab-broker-admin")])
    else:
        process(stack, root, "iot", [args.iot], {**env, **iot_env})
    for label, port, path, status in (("User", user_port, "/mcp", 405), ("CAM", cam_port, "/healthz", 200),
                                     ("IoT", iot_port, "/healthz", 200)):
        if label == "User":
            wait_for(label, lambda: http(port, path)[0] in (200, 400, 405, 406))
        else:
            wait_for(label, lambda: http(port, path)[0] == status)
    if args.desktop_smoke:
        panel = container("panel", ["--entrypoint", "/tmp/lab-panel"], "rust:1.99.1-bookworm",
                          network_mode=f"container:{iot}", files=[(args.panel, "/tmp/lab-panel")],
                          extra_env={"IOT_PANEL_CLOUD_URL": "http://127.0.0.1:8080",
                                     "IOT_PANEL_ADDRESS": "127.0.0.1:8787", "IOT_PANEL_TIME_SCALE": "30",
                                     "IOT_PANEL_IDENTITY_PATH": "/tmp/lab-device.json",
                                     "IOT_PANEL_DEVICE_NAME": "Desktop Lab Virtual"})
        return desktop_smoke(panel, origin(user_port), origin(cam_port), origin(iot_port), broker_port, storage_origin, env)

    process(stack, root, "panel", [args.panel], {**env, "IOT_PANEL_CLOUD_URL": origin(iot_port),
            "IOT_PANEL_ADDRESS": f"{HOST}:{panel_port}", "IOT_PANEL_TIME_SCALE": "30",
            "IOT_PANEL_IDENTITY_PATH": str(root / "device.json"), "IOT_PANEL_DEVICE_NAME": "Studio Lab Virtual"})
    wait_for("virtual device panel", lambda: http(panel_port, "/api/state")[0] == 200)
    registered, _ = http(panel_port, "/api/register", "POST", b"{}", {"Content-Type": "application/json"})
    if registered not in (200, 202):
        raise RuntimeError(f"virtual device registration HTTP {registered}")
    wait_for("isolated virtual device claim", lambda: json.loads(http(panel_port, "/api/state")[1]).get("claim"))
    gateway = process(stack, root, "gateway", ["node", ROOT / "deploy/studio-lab-gateway.mjs",
                      *(str(port) for port in (gateway_port, user_port, cam_port, iot_port, panel_port, s3_port)),
                      "smoke" if args.chrome else "client"], env)
    wait_for("gateway", lambda: http(gateway_port, "/healthz")[0] == 200)
    print(json.dumps({"user_mcp": origin(user_port) + "/mcp", "cam": origin(cam_port),
                      "iot": origin(iot_port), "browser": origin(gateway_port), "panel": origin(panel_port),
                      "mqtt": broker_url, "signed_origin": origin(s3_port)}), flush=True)
    if args.chrome:
        browser = process(stack, root, "chrome", [args.chrome, "--headless", "--no-first-run",
                          "--no-default-browser-check", "--disable-background-networking",
                          f"--user-data-dir={root / 'chrome'}", origin(gateway_port) + "/__smoke"], env)
        process_result = wait_for("browser smoke result", lambda: read_smoke(gateway_port, browser), seconds=100)
        print(json.dumps(process_result), flush=True)
        if not process_result.get("ok"):
            raise RuntimeError("Browser smoke failed")
    else:
        while gateway.poll() is None:
            time.sleep(1)
        raise RuntimeError("gateway exited")


def probe_storage(host, port):
    with ExitStack() as stack:
        connection = HTTPConnection(host, port, timeout=2)
        stack.callback(connection.close)
        connection.request("GET", "/")
        response = connection.getresponse()
        return response.status in (200, 403) and response.getheader("X-Amz-Request-Id")


def desktop_smoke(panel, user, cam, iot, broker_port, storage_origin, env):
    def panel_api(path, *flags):
        return run(["docker", "exec", panel, "curl", "-fsS", "--max-time", "3", *flags,
                    f"http://127.0.0.1:8787/api/{path}"])

    wait_for("container virtual device panel", lambda: panel_api("state"))
    panel_api("register", "-H", "Content-Type: application/json", "-d", "{}")
    claim = wait_for("container virtual device registration", lambda: virtual_claim(panel_api("state")))
    result = subprocess.run(["node", ROOT / "deploy/desktop-engrave-smoke.mjs"],
                            input=json.dumps({**claim, "user": user, "cam": cam, "iot": iot,
                                              "storage_origin": storage_origin, "broker_port": broker_port}).encode(),
                            capture_output=True, env=env, timeout=110)
    try:
        evidence = json.loads(result.stdout)
    except ValueError as err:
        raise RuntimeError("desktop smoke runner exited without structured evidence") from err
    print(json.dumps(evidence), flush=True)
    if result.returncode or not evidence.get("ok"):
        raise RuntimeError("desktop smoke failed")


def virtual_claim(raw):
    state = json.loads(raw)
    if state.get("simulated") is True and state.get("claim"):
        return {"device_id": state["device_id"], "claim_token": state["claim"]["token"]}
    return None


def broker_ready(identifier):
    result = subprocess.run(["docker", "logs", identifier], capture_output=True, timeout=5)
    return b"dynsec ready" in result.stdout


def read_smoke(port, browser):
    if browser.poll() is not None:
        raise ValueError("headless browser exited")
    status, body = http(port, "/__result")
    return json.loads(body) if status == 200 else None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("user", "cam", "iot", "worker", "panel", "chrome"):
        parser.add_argument("--" + name, type=lambda raw: str(Path(raw).resolve()), required=name != "chrome")
    parser.add_argument("--desktop-smoke", metavar="LAN_IP", type=IPv4Address,
                        help="run native MQTT and containerized device with S3 on this host LAN IPv4")
    args = parser.parse_args()
    if args.desktop_smoke:
        if args.chrome or not args.desktop_smoke.is_private or args.desktop_smoke.is_loopback or args.desktop_smoke.is_unspecified:
            parser.error("--desktop-smoke requires a local private LAN IPv4, without --chrome")
        args.desktop_smoke = str(args.desktop_smoke)
    os.umask(0o077)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(130))
    try:
        with tempfile.TemporaryDirectory(prefix="cavo-studio-lab-") as directory, ExitStack() as stack:
            launch(args, stack, Path(directory))
    except KeyboardInterrupt:
        return 130
    except (RuntimeError, ValueError, OSError, subprocess.TimeoutExpired) as err:
        print(f"Studio lab: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
