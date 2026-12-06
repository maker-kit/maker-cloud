import contextlib
import importlib.util
import io
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("desktop_demo_cloud", Path(__file__).with_name("desktop-demo-cloud.py"))
demo = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = demo
spec.loader.exec_module(demo)


class DeploymentTests(unittest.TestCase):
    def setUp(self):
        self.services = {service.name: service for service in demo.SERVICES}
        self.ids = {name: f"{index + 1:064x}" for index, name in enumerate(self.services)}
        self.states = {
            name: {"Status": "exited" if service.probe == "completed" else "running", "ExitCode": 0,
                   **({"Health": {"Status": "healthy"}} if service.probe in ("health", "s3") else {})}
            for name, service in self.services.items()
        }
        self.calls = []
        self.probe_results = iter(())
        self.foreign_port = None
        with contextlib.ExitStack() as stack:
            stack.enter_context(patch.object(demo, "docker", self.docker))
            stack.enter_context(patch.object(demo, "check_free_port", self.port))
            stack.enter_context(patch.object(demo, "http_probe", self.http))
            stack.enter_context(patch("socket.create_connection", self.mqtt))
            stack.enter_context(contextlib.redirect_stdout(io.StringIO()))
            stack.enter_context(contextlib.redirect_stderr(io.StringIO()))
            stack.enter_context(patch.dict("os.environ", {"DOCKER_CONTEXT": "isolated"}))
            self.addCleanup(stack.pop_all().close)

    def docker(self, *args, **kwargs):
        self.calls.append(args)
        if args[:2] == ("context", "show"):
            return "isolated"
        if args[:2] == ("context", "inspect"):
            return "unix:///isolated.sock"
        if args[:2] == ("volume", "inspect"):
            return args[-1]
        if args[0] == "inspect":
            name = next((name for name, ident in self.ids.items() if ident == args[-1]), args[-1])
            if name not in self.states:
                raise demo.DemoError(demo.DEPLOYMENT_ERROR, "missing container")
            if "IOT_S3_ENDPOINT" in args[-2]:
                return "IOT_S3_ENDPOINT=http://127.0.0.1:9000"
            service = self.services[name]
            target = 8333 if service.probe == "s3" else service.port
            ports = {f"{target}/tcp": [{"HostIp": service.host_ip, "HostPort": str(service.port)}]} if target else {}
            values = (self.ids[name], f"/{name}", "deploy", service.compose_service, {}, ports,
                      self.states[name], [{"Name": service.volume}] if service.volume else [])
            return "\n".join(map(json.dumps, values))
        if args[0] == "start" and len(args) == 2:
            name = next(name for name, ident in self.ids.items() if ident == args[1])
            self.assertEqual(self.states[name]["Status"], "exited")
            self.assertNotEqual(self.services[name].probe, "completed")
            self.states[name]["Status"] = "running"
            return self.ids[name]
        self.fail(f"Unexpected Docker command: {args}")

    def http(self, scheme, host, port, probe, timeout):
        if probe == "user":
            return next(self.probe_results, None)
        return None

    def mqtt(self, address, *, timeout):
        connection = contextlib.nullcontext()

        class Broker:
            def sendall(self, packet):
                self.packet = packet

            def makefile(self, mode):
                return io.BytesIO(b"\x20\x02\x00\x05")

        connection.enter_result = Broker()
        return connection

    def port(self, service):
        if self.foreign_port == service.port:
            raise demo.DemoError(demo.PORT_CONFLICT, "occupied by fixture")

    def invoke(self, *args):
        with patch.object(sys, "argv", ["desktop-demo-cloud.py", "--timeout", "0.025", *args]):
            return demo.main()

    def starts(self):
        return [call[1] for call in self.calls if call[0] == "start"]

    def test_healthy_services_and_completed_initializer_are_reused(self):
        self.assertEqual(self.invoke(), 0)
        self.assertEqual(self.invoke("--check"), 0)
        self.assertEqual(self.starts(), [])

    def test_resume_one_container_once(self):
        name = "maker-user-service"
        self.states[name]["Status"] = "exited"
        self.assertEqual(self.invoke("--check"), demo.NOT_READY)
        self.assertEqual(self.starts(), [])
        self.assertEqual(self.invoke(), 0)
        self.assertEqual(self.invoke(), 0)
        self.assertEqual(self.starts(), [self.ids[name]])

    def test_running_service_waits_without_restart(self):
        self.probe_results = iter(["HTTP 503", None])
        with patch.object(demo.time, "sleep") as sleep:
            self.assertEqual(self.invoke(), 0)
        sleep.assert_called_once()
        self.assertEqual(self.starts(), [])

    def test_running_service_timeout_names_fault(self):
        self.probe_results = iter(["MCP initialize returned HTTP 503"] * 4)
        with contextlib.redirect_stderr(io.StringIO()) as error:
            self.assertEqual(self.invoke(), demo.NOT_READY)
        self.assertIn("maker-user-service: MCP initialize returned HTTP 503", error.getvalue())
        self.assertEqual(self.starts(), [])

    def test_stale_signed_origin_distinguished_from_healthy_local_store(self):
        origin = ("http", "192.168.0.42", 9000)
        def probe(scheme, host, port, route, timeout):
            if host == origin[1]:
                raise TimeoutError()
            self.assertEqual((scheme, host, port, route), ("http", "127.0.0.1", 9000, "s3"))
            return None
        with patch.object(demo, "s3_endpoint", return_value=origin), patch.object(demo, "http_probe", side_effect=probe):
            with contextlib.redirect_stderr(io.StringIO()) as error:
                self.assertEqual(self.invoke("--check"), demo.NOT_READY)
        self.assertIn("signed S3 origin http://192.168.0.42:9000", error.getvalue())
        self.assertIn("mapped SeaweedFS responds on loopback", error.getvalue())
        self.assertEqual(self.starts(), [])

    def test_foreign_port_is_rejected_before_any_start(self):
        self.states["iot-postgres"]["Status"] = "exited"
        self.states["maker-community-service"]["Status"] = "exited"
        self.foreign_port = 8082
        self.assertEqual(self.invoke(), demo.PORT_CONFLICT)
        self.assertEqual(self.starts(), [])

    def test_missing_container_fails_preflight(self):
        self.states["maker-user-service"]["Status"] = "exited"
        del self.states["maker-community-service"]
        self.assertEqual(self.invoke(), demo.DEPLOYMENT_ERROR)
        self.assertEqual(self.starts(), [])

    def test_failed_object_store_initializer_is_not_rerun(self):
        self.states["iot-seaweedfs-init"]["ExitCode"] = 1
        self.assertEqual(self.invoke(), demo.DEPLOYMENT_ERROR)
        self.assertEqual(self.starts(), [])
