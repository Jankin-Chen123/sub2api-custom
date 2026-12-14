"""Exercise the shipped Nginx snippets against a real local Nginx process."""
import http.client
import http.server
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import threading
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class MockApplication(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        pass

    def do_POST(self):
        # Return auth rejection before consuming a declared, unfinished body.
        if self.headers.get("Authorization") != "Bearer fixture":
            payload = b'{"error":{"code":"INVALID_API_KEY","message":"fixture auth error"}}'
            self.send_response(401)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(payload)
            self.close_connection = True
            return
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        mode = self.headers.get("X-Fixture")
        if mode == "error":
            payload = '{"error":{"code":"fixture_error","message":"应用具体错误"}}'.encode()
            self.send_response(503)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
        elif mode == "timeout":
            time.sleep(1.5)
            self.close_connection = True
        elif mode == "stream":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(b'data: first\n\n')
            self.wfile.flush()
            time.sleep(0.7)
            self.wfile.write(b'data: last\n\n')
            self.close_connection = True
        else:
            payload = json.dumps({"host": self.headers.get("Host"),
                                  "forwarded": self.headers.get("X-Forwarded-Proto")}).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)


@unittest.skipUnless(os.environ.get("NGINX_BINARY"), "Set NGINX_BINARY for real proxy tests")
class ModelIngressTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.app = http.server.ThreadingHTTPServer(("127.0.0.1", 0), MockApplication)
        cls.app.daemon_threads = True
        threading.Thread(target=cls.app.serve_forever, daemon=True).start()
        cls.port, cls.dead_port = free_port(), free_port()
        cls.temp = tempfile.TemporaryDirectory(prefix="gateway-nginx-")
        cls.prefix = Path(cls.temp.name)
        (cls.prefix / "logs").mkdir()
        (cls.prefix / "temp").mkdir()
        location = (ROOT / "deploy/nginx/model-inference.locations.conf").read_text()
        location = location.replace("127.0.0.1:8080", f"127.0.0.1:{cls.app.server_port}")
        (cls.prefix / "locations.conf").write_text(location, encoding="utf-8")
        shutil.copyfile(ROOT / "deploy/nginx/model-inference.errors.conf", cls.prefix / "errors.conf")
        config = f'''
pid nginx.pid;
error_log logs/error.log;
events {{ worker_connections 128; }}
http {{
    access_log off;
    server {{
        listen 127.0.0.1:{cls.port};
        include errors.conf;
        location ^~ / {{
            client_max_body_size 1m;
            proxy_http_version 1.1;
            proxy_set_header Host $http_host;
            proxy_set_header X-Forwarded-Proto $scheme;
            proxy_read_timeout 1s;
            include locations.conf;
            proxy_pass http://127.0.0.1:{cls.app.server_port};
        }}
        location = /fixture/disconnected {{
            proxy_pass http://127.0.0.1:{cls.dead_port};
            error_page 502 = @gateway_openai_502;
        }}
        location = /login {{ return 200 "login unchanged"; }}
    }}
}}'''
        (cls.prefix / "nginx.conf").write_text(config, encoding="utf-8")
        cls.command = [os.environ["NGINX_BINARY"], "-p", cls.prefix.as_posix() + "/", "-c", "nginx.conf"]
        flags = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
        checked = subprocess.run(cls.command + ["-t"], capture_output=True, creationflags=flags)
        if checked.returncode:
            raise RuntimeError(checked.stderr.decode(errors="replace"))
        cls.output = (cls.prefix / "process.log").open("wb")
        cls.process = subprocess.Popen(cls.command + ["-g", "daemon off; master_process off;"],
                                       stdout=cls.output, stderr=cls.output, creationflags=flags)
        for _ in range(100):
            try:
                with socket.create_connection(("127.0.0.1", cls.port), timeout=.1):
                    return
            except OSError:
                time.sleep(.05)
        cls.process.terminate()
        cls.process.wait(timeout=5)
        raise RuntimeError("Local Nginx did not start")

    @classmethod
    def tearDownClass(cls):
        cls.process.terminate()
        cls.process.wait(timeout=10)
        cls.output.close()
        cls.app.shutdown()
        cls.app.server_close()
        cls.temp.cleanup()

    def request(self, path, body=b"{}", headers=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=4)
        conn.request("POST", path, body, headers or {"Authorization": "Bearer fixture"})
        response = conn.getresponse()
        data = response.read()
        result = response.status, dict(response.getheaders()), data
        conn.close()
        return result

    def test_application_error_is_preserved(self):
        for path in ("/v1/messages", "/v1/responses", "/v1/chat/completions"):
            with self.subTest(path=path):
                status, _, body = self.request(path, headers={"Authorization": "Bearer fixture", "X-Fixture": "error"})
                self.assertEqual(status, 503)
                self.assertEqual(json.loads(body)["error"]["message"], "应用具体错误")

    def test_native_413_is_chinese_and_protocol_compatible(self):
        for path in ("/v1/messages", "/v1/responses", "/v1/chat/completions", "/v1/messages/count_tokens"):
            with self.subTest(path=path):
                conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=4)
                conn.putrequest("POST", path)
                conn.putheader("Content-Length", 2 * 1024 * 1024)
                conn.putheader("X-Request-ID", "UNTRUSTED_MARKER")
                conn.endheaders()
                response = conn.getresponse()
                body = response.read().decode()
                obj = json.loads(body)
                self.assertEqual(response.status, 413)
                self.assertIn("数据量过大", obj["error"]["message"])
                self.assertNotIn("UNTRUSTED_MARKER", body)
                self.assertRegex(response.getheader("X-Request-ID"), r"^[a-f0-9]{32}$")
                self.assertIn("application/json", response.getheader("Content-Type"))
                if "/messages" in path:
                    self.assertEqual(obj["type"], "error")
                    self.assertEqual(obj["error"]["type"], "request_too_large")
                conn.close()

    def test_auth_failure_arrives_before_body_upload(self):
        for path in ("/v1/messages", "/v1/responses", "/v1/chat/completions", "/v1/messages/count_tokens"):
            with self.subTest(path=path), socket.create_connection(("127.0.0.1", self.port), timeout=4) as sock:
                request = f"POST {path} HTTP/1.1\r\nHost: localhost\r\nContent-Length: 500000\r\nConnection: close\r\n\r\n"
                sock.sendall(request.encode() + b"{")
                response = b""
                while b"INVALID_API_KEY" not in response:
                    chunk = sock.recv(8192)
                    if not chunk:
                        break
                    response += chunk
                self.assertIn(b"401 Unauthorized", response)
                self.assertIn(b"INVALID_API_KEY", response)

    def test_stream_first_event_does_not_wait_for_completion(self):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=4)
        started = time.monotonic()
        conn.request("POST", "/v1/messages", b"{}", {"Authorization": "Bearer fixture", "X-Fixture": "stream"})
        response = conn.getresponse()
        first = response.readline()
        self.assertEqual(first, b"data: first\n")
        self.assertLess(time.monotonic() - started, .6)
        self.assertIn(b"last", response.read())
        conn.close()

    def test_native_502_and_504_do_not_leak_endpoint(self):
        for path, headers, expected in (
            ("/fixture/disconnected", {"Authorization": "Bearer fixture"}, 502),
            ("/v1/messages", {"Authorization": "Bearer fixture", "X-Fixture": "timeout"}, 504),
        ):
            with self.subTest(status=expected):
                status, response_headers, body = self.request(path, headers=headers)
                self.assertEqual(status, expected)
                self.assertIn("请稍后重试", json.loads(body)["error"]["message"])
                self.assertNotIn(b"127.0.0.1", body)
                self.assertEqual(response_headers["Cache-Control"], "no-store")

    def test_headers_and_unrelated_route_unchanged(self):
        status, _, body = self.request("/v1/messages")
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(body)["forwarded"], "http")
        self.assertEqual(json.loads(body)["host"], f"127.0.0.1:{self.port}")
        self.assertEqual(self.request("/login")[2], b"login unchanged")


if __name__ == "__main__":
    unittest.main(verbosity=2)
