#!/usr/bin/env python3
"""Check or resume the existing maker-cloud deployment for the desktop demo."""

import argparse
from dataclasses import dataclass
import http.client
import json
import math
import os
import socket
import subprocess
import sys
import time
from urllib.parse import urlsplit


@dataclass(frozen=True)
class Service:
    name: str
    compose_service: str
    port: int = 0
    host_ip: str = "127.0.0.1"
    probe: str = "health"
    volume: str = ""


# Dependencies precede dependants. Bucket initialization is a historical
# prerequisite. Its successful exit is the expected state.
PROJECT = "deploy"
SERVICES = (
    Service("iot-postgres", "postgres", 5432, volume="deploy_pg-data"),
    Service("maker-user-postgres", "user-postgres", volume="deploy_user-pg-data"),
    Service("maker-community-postgres", "community-postgres", volume="deploy_community-pg-data"),
    Service("iot-seaweedfs", "seaweedfs", 9000, "0.0.0.0", "s3", "deploy_seaweedfs-data"),
    Service("iot-seaweedfs-init", "seaweedfs-init", probe="completed"),
    Service("iot-broker", "broker", 1883, probe="mqtt", volume="deploy_broker-dynsec"),
    Service("maker-user-service", "user-service", 8081, probe="user"),
    Service("iot-server", "iot-server", 8080, probe="http"),
    Service("maker-community-service", "community-service", 8082, probe="http"),
)

DEPLOYMENT_ERROR = 3
PORT_CONFLICT = 4
NOT_READY = 5
START_FAILED = 6
HOST_LOOPBACK = "127.0.0.1"


class DemoError(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = code


def docker(*args, timeout=8, error_code=DEPLOYMENT_ERROR):
    try:
        result = subprocess.run(["docker", *args], capture_output=True, text=True, timeout=timeout)
    except (OSError, subprocess.TimeoutExpired) as err:
        raise DemoError(error_code, f"Docker {args[0]} failed ({type(err).__name__})") from err
    if result.returncode:
        raise DemoError(error_code, f"Docker {args[0]} failed (exit {result.returncode})")
    return result.stdout.strip()


def require_local_docker():
    endpoint = None if os.getenv("DOCKER_CONTEXT") else os.getenv("DOCKER_HOST")
    if not endpoint:
        context = docker("context", "show")
        endpoint = docker("context", "inspect", "--format", "{{.Endpoints.docker.Host}}", context)
    if not endpoint.startswith("unix://"):
        raise DemoError(DEPLOYMENT_ERROR, "Select the local Docker Unix-socket context for this deployment")


def inspect(service, container_id=None):
    template = "{{json .Id}}{{println}}{{json .Name}}{{println}}" \
        '{{json (index .Config.Labels "com.docker.compose.project")}}{{println}}' \
        '{{json (index .Config.Labels "com.docker.compose.service")}}{{println}}' \
        f'{{{{json (index .NetworkSettings.Networks "{PROJECT}_default")}}}}{{{{println}}}}' \
        "{{json .HostConfig.PortBindings}}{{println}}{{json .State}}{{println}}{{json .Mounts}}"
    try:
        fields = docker("inspect", "--type", "container", "--format", template, container_id or service.name)
        ident, name, project, label, network, ports, state, mounts = map(json.loads, fields.splitlines())
    except (DemoError, ValueError) as err:
        raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: existing deployment container unavailable or unreadable") from err
    if name != f"/{service.name}" or project != PROJECT or label != service.compose_service or network is None:
        raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: container identity differs from project {PROJECT}")
    bindings = {(port, item["HostIp"], item["HostPort"]) for port, values in (ports or {}).items() for item in values or []}
    target_port = 8333 if service.probe == "s3" else service.port
    expected = {(f"{target_port}/tcp", service.host_ip, str(service.port))} if service.port else set()
    if bindings != expected:
        raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: container port mapping differs from the demo deployment")
    if service.volume and service.volume not in {mount.get("Name") for mount in mounts or []}:
        raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: required persistent volume {service.volume} is not mounted")
    return ident, state


def s3_endpoint(iot_id):
    template = '{{range .Config.Env}}{{if eq (index (split . "=") 0) "IOT_S3_ENDPOINT"}}{{println .}}{{end}}{{end}}'
    value = docker("inspect", "--type", "container", "--format", template, iot_id).removeprefix("IOT_S3_ENDPOINT=")
    try:
        url = urlsplit(value)
        if url.scheme in ("http", "https") and url.hostname and url.username is None and url.password is None \
                and url.path in ("", "/") and not url.query and not url.fragment:
            return url.scheme, url.hostname, url.port or (443 if url.scheme == "https" else 80)
    except ValueError:
        pass
    raise DemoError(DEPLOYMENT_ERROR, "iot-server: missing or invalid IOT_S3_ENDPOINT origin")


def http_probe(scheme, host, port, probe, timeout):
    connection_type = http.client.HTTPSConnection if scheme == "https" else http.client.HTTPConnection
    connection = connection_type(host, port, timeout=timeout)
    try:
        if probe == "user":
            request = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
                "protocolVersion": "2025-03-26", "clientInfo": {"name": "desktop-demo-cloud", "version": "1"},
                "capabilities": {},
            }}
            connection.request("POST", "/mcp", json.dumps(request), {
                "Content-Type": "application/json", "Accept": "application/json, text/event-stream",
            })
        else:
            connection.request("GET", "/" if probe == "s3" else "/healthz")
        response = connection.getresponse()
        if probe == "s3":
            if response.status in (200, 403) and response.getheader("Server", "").startswith("SeaweedFS") \
                    and response.getheader("X-Amz-Request-Id"):
                return None
            return f"configured S3 origin returned HTTP {response.status} without the expected S3 response"
        if response.status != 200:
            return f"{'MCP initialize' if probe == 'user' else '/healthz'} returned HTTP {response.status}"
        if probe == "http":
            return None if json.loads(response.read(4096)).get("status") == "ok" else "unexpected /healthz response"

        session = response.getheader("Mcp-Session-Id")
        content = response.read(16384)
        if response.getheader("Content-Type", "").startswith("text/event-stream"):
            content = next((line[5:].strip() for line in content.splitlines() if line.startswith(b"data:")), b"")
        message = json.loads(content)
        identity = message.get("result", {}).get("serverInfo", {}).get("name")
        if session and identity == "maker-cloud/user":
            connection.close()
            connection.request("DELETE", "/mcp", headers={"Mcp-Session-Id": session})
            connection.getresponse().close()
        return None if message.get("id") == 1 and identity == "maker-cloud/user" else "unexpected User MCP identity"
    finally:
        connection.close()


def readiness(service, state, endpoint, timeout):
    if service.probe == "completed":
        if state["Status"] == "exited" and state["ExitCode"] == 0:
            return None
        return f"bucket initialization status {state['Status']}, exit {state['ExitCode']}"
    if state["Status"] != "running":
        return f"Docker status {state['Status']}, exit {state['ExitCode']}"
    health = state.get("Health", {}).get("Status", "unconfigured")
    if (service.probe in ("health", "s3") or "Health" in state) and health != "healthy":
        return f"Docker health {health}"
    try:
        if service.probe == "mqtt":
            # Clean anonymous MQTT 3.1.1 handshake. The deployed private broker
            # must answer with CONNACK rejecting credentials, with no publish or subscription.
            packet = b"\x00\x04MQTT\x04\x02\x00\x05\x00\x0cdesktop-demo"
            with socket.create_connection(("127.0.0.1", service.port), timeout=timeout) as connection:
                connection.sendall(bytes((0x10, len(packet))) + packet)
                with connection.makefile("rb") as reader:
                    reply = reader.read(4)
            return None if reply in (b"\x20\x02\x00\x04", b"\x20\x02\x00\x05") else "unexpected MQTT CONNACK"
        if service.probe == "s3":
            return http_probe(*endpoint, service.probe, timeout)
        if service.probe in ("http", "user"):
            return http_probe("http", "127.0.0.1", service.port, service.probe, timeout)
    except (OSError, http.client.HTTPException, ValueError, AttributeError) as err:
        return f"{service.probe} probe failed ({type(err).__name__})"
    return None


def explain_readiness(service, issue, endpoint, timeout):
    if service.probe != "s3" or not issue.startswith(("s3 probe failed", "configured S3 origin")):
        return issue
    scheme, host, port = endpoint
    authority = f"[{host}]" if ":" in host else host
    description = f"signed S3 origin {scheme}://{authority}:{port} failed its readiness probe"
    try:
        if http_probe("http", HOST_LOOPBACK, service.port, "s3", min(2, timeout)) is None:
            return (f"{description}; mapped SeaweedFS responds on loopback. "
                    "Check IOT_S3_ENDPOINT against the address reachable from both the App and device")
    except (OSError, http.client.HTTPException, ValueError):
        pass
    return f"{description} ({issue})"


def check_free_port(service):
    if not service.port:
        return
    # Bind without listening so this also catches listeners that accept no
    # connections. The Docker start itself is authoritative on a race.
    with socket.socket() as probe:
        try:
            probe.bind((service.host_ip, service.port))
        except OSError as err:
            raise DemoError(PORT_CONFLICT, f"{service.name}: cannot claim {service.host_ip}:{service.port} ({err.strerror})") from err


def run(check, timeout):
    require_local_docker()
    inventory = {service.name: inspect(service) for service in SERVICES}
    iot = next(service for service in SERVICES if service.compose_service == "iot-server")
    endpoint = s3_endpoint(inventory[iot.name][0])
    for service in SERVICES:
        _, state = inventory[service.name]
        if service.volume:
            try:
                docker("volume", "inspect", "--format", "{{.Name}}", service.volume)
            except DemoError as err:
                raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: persistent volume {service.volume} unavailable") from err
        if service.probe == "completed":
            issue = readiness(service, state, endpoint, timeout)
            if issue and state["Status"] != "running":
                raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: {issue}. Restore the existing initialized deployment")
        elif state["Status"] == "created":
            raise DemoError(DEPLOYMENT_ERROR, f"{service.name}: container has never run. Restore the existing deployment")
        elif state["Status"] == "exited":
            check_free_port(service)

    for service in SERVICES:
        ident, initial_state = inventory[service.name]
        _, state = inspect(service, ident)
        deadline = time.monotonic() + timeout
        if service.probe != "completed" and initial_state["Status"] == state["Status"] == "exited":
            if check:
                raise DemoError(NOT_READY, f"{service.name}: container is stopped ({state['Status']})")
            check_free_port(service)
            print(f"{service.name}: starting existing container {ident[:12]}", flush=True)
            try:
                docker("start", ident, timeout=timeout, error_code=START_FAILED)
            except DemoError as err:
                raise DemoError(START_FAILED, f"{service.name}: {err}") from err
        else:
            print(f"{service.name}: checking existing {state['Status']} container", flush=True)

        while True:
            _, state = inspect(service, ident)
            remaining = deadline - time.monotonic()
            issue = readiness(service, state, endpoint, max(0.01, min(3, remaining)))
            if issue is None:
                print(f"{service.name}: ready", flush=True)
                break
            if remaining <= 0 or state["Status"] in ("exited", "dead", "removing"):
                raise DemoError(NOT_READY, f"{service.name}: {explain_readiness(service, issue, endpoint, timeout)}")
            time.sleep(max(0, min(1, deadline - time.monotonic())))
    print("Desktop demo Cloud ready", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="readiness checks only")
    parser.add_argument("--timeout", type=float, default=45, help="per-container startup/readiness timeout in seconds (default: 45)")
    args = parser.parse_args()
    if not math.isfinite(args.timeout) or args.timeout <= 0:
        parser.error("--timeout must be a positive finite number")
    try:
        run(args.check, args.timeout)
    except DemoError as err:
        print(f"Desktop demo Cloud: {err}", file=sys.stderr, flush=True)
        return err.code
    except KeyboardInterrupt:
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
