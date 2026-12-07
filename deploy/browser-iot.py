#!/usr/bin/env python3
"""Review/apply an IoT-only compose update, keeping credentials in memory.

--check is the default. --apply is an explicit deployment action requiring
the deployment owner's authorization. The original protected override is read
without printing it; no User private key is read to interpolate unused services.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parent


def captured(command, *, body=None):
    result = subprocess.run(command, input=body, text=True, capture_output=True, cwd=ROOT)
    if result.returncode:
        raise SystemExit("Configuration/inspection command failed; output withheld to protect credentials")
    return result.stdout


def storage_origin(value):
    try:
        url = urlsplit(value)
        if (url.scheme in {"http", "https"} and url.hostname and
                re.fullmatch(r"[A-Za-z0-9.-]+(?::[0-9]+)?|\[[0-9a-fA-F:]+\](?::[0-9]+)?", url.netloc) and
                url.path in {"", "/"} and value == f"{url.scheme}://{url.netloc}{url.path}"):
            if url.port is None or url.port > 0:
                return value
    except ValueError:
        pass
    raise argparse.ArgumentTypeError("S3 endpoint must be an HTTP(S) origin with no path, credentials or query")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image", required=True, help="immutable sha256 image ID")
    parser.add_argument("--origin")
    parser.add_argument("--disable", action="store_true", help="disable WS for rollback")
    parser.add_argument("--s3-endpoint", type=storage_origin, help="change only the IoT S3 origin")
    parser.add_argument("--expect-s3-endpoint", type=storage_origin, help="required current S3 origin for apply or rollback")
    parser.add_argument("--apply", action="store_true", help="replace only iot-server after authorization")
    args = parser.parse_args()
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", args.image):
        raise SystemExit("An immutable image ID is required")
    s3_only = args.s3_endpoint is not None
    if s3_only:
        if not args.expect_s3_endpoint or args.s3_endpoint == args.expect_s3_endpoint or args.origin or args.disable:
            parser.error("S3 mode requires a distinct --expect-s3-endpoint and cannot change WebSocket settings")
    elif args.expect_s3_endpoint:
        parser.error("--expect-s3-endpoint requires --s3-endpoint")
    old = json.loads(captured(["docker", "inspect", "iot-server"]))[0]
    oldenv = dict(value.split("=", 1) for value in old["Config"]["Env"])
    if s3_only and (old["Image"] != args.image or
                    oldenv.get("IOT_S3_ENDPOINT") != args.expect_s3_endpoint or
                    old["Config"]["Labels"].get("com.docker.compose.project") != "deploy" or
                    old["Config"]["Labels"].get("com.docker.compose.service") != "iot-server"):
        raise SystemExit("S3 update precondition failed: current image, endpoint or Compose identity differs")
    if json.loads(captured(["docker", "image", "inspect", args.image]))[0]["Id"] != args.image:
        raise SystemExit("Candidate image mismatch")
    # --no-interpolate avoids requiring an unused User signing private key.
    source = json.loads(captured([
        "docker-compose", "-p", "deploy", "-f", "docker-compose.yml",
        "-f", "secrets/community-resolver-cutover.override.json",
        "config", "--no-interpolate", "--format", "json",
    ]))
    svc = source["services"]["iot-server"]
    if isinstance(svc["environment"], list):
        svc["environment"] = dict(item.split("=", 1) for item in svc["environment"])
    for key in ("build", "depends_on", "profiles"):
        svc.pop(key, None)
    svc["image"] = args.image
    if s3_only:
        # The protected resolver override predates the Browser flags. Keep
        # the live settings, including whether each variable is absent.
        for key in ("IOT_BROWSER_WS_ENABLED", "IOT_BROWSER_ORIGINS"):
            if key in oldenv:
                svc["environment"][key] = oldenv[key]
            else:
                svc["environment"].pop(key, None)
        svc["environment"]["IOT_S3_ENDPOINT"] = args.s3_endpoint
        allowed = {"IOT_S3_ENDPOINT"}
    else:
        svc["environment"].update({
            "IOT_BROWSER_WS_ENABLED": "false" if args.disable else "true",
            "IOT_BROWSER_ORIGINS": args.origin or "http://127.0.0.1:4173",
        })
        allowed = {"IOT_BROWSER_WS_ENABLED", "IOT_BROWSER_ORIGINS"}
    networks = {key: {"name": source["networks"][key]["name"], "external": True} for key in svc["networks"]}
    used_secrets = {entry["source"] for entry in svc.get("secrets", [])}
    spec = {"services": {"iot-server": svc}, "networks": networks,
            "secrets": {key: source["secrets"][key] for key in used_secrets}}
    # Environment values from the protected snapshot are literal, not fresh
    # Compose interpolation expressions (passwords may contain dollar signs).
    svc["environment"] = {key: str(value).replace("$", "$$") for key, value in svc["environment"].items()}
    body = json.dumps(spec)
    command = ["docker-compose", "-p", "deploy", "--project-directory", str(ROOT), "-f", "-"]
    resolved = json.loads(captured(command + ["config", "--format", "json"], body=body))
    candidate = resolved["services"]["iot-server"]
    rollback_verified = False
    if s3_only:
        svc["environment"]["IOT_S3_ENDPOINT"] = args.expect_s3_endpoint
        rollback = json.loads(captured(command + ["config", "--format", "json"], body=json.dumps(spec)))
        rollback_env = rollback["services"]["iot-server"]["environment"]
        rollback_verified = rollback_env == oldenv
        rollback_env["IOT_S3_ENDPOINT"] = args.s3_endpoint
        rollback_verified = rollback_verified and rollback == resolved
    changed = sorted(key for key in set(oldenv) | set(candidate["environment"])
                     if oldenv.get(key) != candidate["environment"].get(key))
    oldmounts = {(item["Destination"], os.path.realpath(item["Source"]), item["RW"]) for item in old["Mounts"]}
    newmounts = {(item["target"], os.path.realpath(item["source"]), not item.get("read_only", False))
                 for item in candidate.get("volumes", [])}
    for item in candidate.get("secrets", []):
        target = item.get("target", item["source"])
        if not target.startswith("/"):
            target = "/run/secrets/" + target
        newmounts.add((target,
                       os.path.realpath(resolved["secrets"][item["source"]]["file"]), False))
    oldports = {(key, item["HostIp"], item["HostPort"])
                for key, bindings in old["HostConfig"]["PortBindings"].items() for item in bindings}
    newports = {(str(item["target"]) + "/" + item.get("protocol", "tcp"), item.get("host_ip", ""), str(item["published"]))
                for item in candidate.get("ports", [])}
    oldnetworks = set(old["NetworkSettings"]["Networks"])
    newnetworks = {resolved["networks"][key]["name"] for key in candidate["networks"]}
    safe = (not (set(changed) - allowed)
            and (not s3_only or (set(changed) == allowed and rollback_verified))
            and oldmounts == newmounts and oldports == newports and oldnetworks == newnetworks
            and candidate.get("restart", "") == old["HostConfig"]["RestartPolicy"]["Name"])
    print(json.dumps({"current_image": old["Image"], "candidate_image": args.image,
                      "changed_environment_names": changed, "mounts_preserved": oldmounts == newmounts,
                      "ports_preserved": oldports == newports, "networks_preserved": oldnetworks == newnetworks,
                      **({"current_s3_endpoint": args.expect_s3_endpoint, "candidate_s3_endpoint": args.s3_endpoint,
                          "rollback_configuration_verified": rollback_verified} if s3_only else {}),
                      "configuration_guard_passed": safe}), flush=True)
    if not safe:
        raise SystemExit("Configuration guard failed; no containers were changed")
    if args.apply:
        locked_id = captured(["docker", "inspect", "--format", "{{.Id}}", "iot-server"]).strip()
        if locked_id != old["Id"]:
            raise SystemExit("IoT container changed since preflight")
        result = subprocess.run(command + ["up", "-d", "--no-deps", "--no-build", "--pull", "never", "iot-server"],
                                input=body, text=True, capture_output=True, cwd=ROOT)
        if result.returncode:
            raise SystemExit("IoT update failed; output withheld to protect credentials. Check current container state before rollback")
        print("iot-server replaced; health and authorized fixture verification required")


if __name__ == "__main__":
    main()
