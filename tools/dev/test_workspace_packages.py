"""Локальное зеркало без внешних адресов, настоящие проверки TLS, pip и npm."""
from contextlib import contextmanager
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import json
import os
from pathlib import Path
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
import zipfile

import workspace_packages as packages


def fixtures():
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w") as archive:
        archive.writestr("sample.py", "value = 2519\n")
        info = "sample-1.0.0.dist-info/"
        archive.writestr(info + "WHEEL", "Wheel-Version: 1.0\nGenerator: fixture\nRoot-Is-Purelib: true\nTag: py3-none-any\n")
        archive.writestr(info + "METADATA", "Metadata-Version: 2.1\nName: sample\nVersion: 1.0.0\n")
        archive.writestr(info + "RECORD", "".join(name + ",,\n" for name in archive.namelist()))
    wheel = buffer.getvalue()
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w:gz") as archive:
        for name, body in [("index.js", b"module.exports=2519"),
                           ("package.json", b'{"name":"@test/npm-demo","version":"1.0.0","scripts":{"postinstall":"exit 13"}}')]:
            info = tarfile.TarInfo("package/" + name)
            info.size = len(body)
            archive.addfile(info, io.BytesIO(body))
    return wheel, buffer.getvalue()


@contextmanager
def mirror(root, store, requests):
    key, cert = root / "key.pem", root / "ca.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost",
                    "-keyout", key, "-out", cert], check=True, capture_output=True, timeout=15)

    class Handler(BaseHTTPRequestHandler):
        def handle(self):
            try:
                super().handle()
            except (BrokenPipeError, ConnectionResetError):
                # Отказ до HTTP при несовпадении сертификата.
                pass

        def do_GET(self):
            requests.append((self.path, dict(self.headers)))
            data = store[self.path]
            self.send_response(200 if data else 302)
            if not data:
                self.send_header("Location", "/untrusted")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *args):
            pass

    with HTTPServer(("127.0.0.1", 0), Handler) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        thread = threading.Thread(target=server.serve_forever, args=(0.02,))
        thread.start()
        try:
            yield cert, server.server_port
        finally:
            server.shutdown()
            thread.join()


class PackageTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.profile, self.catalog, self.output = (self.root / key for key in ["profile", "catalog", "result"])
        self.profile.touch(mode=0o600)
        self.catalog.touch(mode=0o600)
        wheel, npm = fixtures()
        wheel_name = "sample-1.0.0-py3-none-any.whl"
        self.plan = {"pip": [{"wheel": wheel_name, "sha256": hashlib.sha256(wheel).hexdigest()}],
                     "npm": [{"name": "@test/npm-demo", "version": "1.0.0", "sha256": hashlib.sha256(npm).hexdigest()}]}
        self.requests = []
        self.store = {"/approved/wheels/" + wheel_name: wheel,
                      "/approved/npm/@test/npm-demo/-/npm-demo-1.0.0.tgz": npm}
        self.cert, port = self.enterContext(mirror(self.root, self.store, self.requests))
        self.config = {"mirror": f"https://localhost:{port}/approved",
                       "certificateSha256": hashlib.sha256(ssl.PEM_cert_to_DER_cert(self.cert.read_text())).hexdigest(),
                       "base": "registry.invalid/runner@sha256:" + "a" * 64, "sourceRevision": "b" * 40}
        self.authorize()
        self.env = {"PATH": os.environ["PATH"], "HOME": str(self.root), "LC_ALL": "C.UTF-8"}
        self.env.update({"HTTPS_PROXY": "http://localhost:1", "SSLKEYLOGFILE": str(self.root / "tls.log"),
                         "NPM_TOKEN": "synthetic-2519", "PIP_INDEX_URL": "https://synthetic-2519@localhost/"})
        (self.root / ".netrc").write_text("machine localhost login fixture password synthetic-2519\n")
        (self.root / ".netrc").chmod(0o600)

    def authorize(self):
        packages.write_json(self.catalog, self.plan)
        self.config["catalogSha256"] = hashlib.sha256(self.catalog.read_bytes()).hexdigest()
        packages.write_json(self.profile, self.config)

    def invoke(self, success=False):
        result = subprocess.run([sys.executable, "-IB", packages.__file__, "--profile", self.profile,
                                 "--catalog", self.catalog, "--output", self.output, "--ca", self.cert],
                                capture_output=True, timeout=15, env=self.env)
        self.assertNotIn(b"synthetic-2519", result.stdout + result.stderr)
        self.assertNotIn(b"Traceback", result.stderr)
        self.assertEqual(result.returncode, 0 if success else 1, result.stderr)
        self.assertEqual(self.output.exists(), success)
        return result.stderr

    def test_https_context_and_offline_install(self):
        self.invoke(True)
        self.assertEqual([x[0] for x in self.requests], list(self.store))
        for _, headers in self.requests:
            self.assertEqual(set(map(str.lower, headers)), {"host", "connection", "accept-encoding"})
        self.assertFalse((self.root / "tls.log").exists())
        for path in self.output.rglob("*"):
            if path.is_file():
                self.assertNotIn(b"synthetic-2519", path.read_bytes())
                self.assertNotIn(b"localhost", path.read_bytes())
        pins = json.loads((self.output / "pins.json").read_text())
        archive = self.output / "context.tar"
        self.assertEqual(hashlib.sha256(archive.read_bytes()).hexdigest(), pins["contextSha256"])
        with tarfile.open(archive) as source:
            self.assertEqual(source.extractfile(".kodex/source.sha256").read().decode(), pins["sourceSha256"])
            self.assertTrue(all(x.isfile() for x in source))
        recipe = (self.output / "Dockerfile").read_text()
        self.assertTrue(recipe.startswith("FROM " + self.config["base"] + "\n"))
        first = self.output
        self.output = self.root / "repeat"
        self.invoke(True)
        for name in ("context.tar", "Dockerfile", "pins.json"):
            self.assertEqual((self.output / name).read_bytes(), (first / name).read_bytes())
        cache = self.output / "offline"
        self.assertIn(hashlib.sha256((cache / "SHA256SUMS").read_bytes()).hexdigest(), recipe)
        self.assertEqual(recipe.count("RUN --network=none"), 2)
        target = self.root / "installed"
        target.mkdir()
        env = {k: self.env[k] for k in ("PATH", "HOME", "LC_ALL")}
        result = subprocess.run(["sh", "install.sh", target], cwd=cache, timeout=60, capture_output=True, env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        subprocess.run([target / "venv/bin/python", "-c", "import sample; assert sample.value == 2519"],
                       check=True, env=env, timeout=10)
        subprocess.run(["node", "-e", "if(require('@test/npm-demo')!==2519) process.exit(1)"],
                       check=True, cwd=target / "node", env=env, timeout=10)
        next(cache.glob("*.tgz")).write_bytes(b"changed")
        empty = self.root / "denied"
        empty.mkdir()
        result = subprocess.run(["sh", "install.sh", empty], cwd=cache, timeout=10, capture_output=True, env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b".tgz: FAILED", result.stdout)
        self.assertFalse(list(empty.iterdir()))

    def test_wrong_digest_or_redirect_leaves_no_output(self):
        path = list(self.store)[-1]
        self.store[path] = b"changed"
        self.assertIn(b"package digest mismatch", self.invoke())
        self.store[path] = b""
        self.assertIn(b"mirror response rejected", self.invoke())
        self.assertEqual([x[0] for x in self.requests], list(self.store) * 2)

    def test_wheel_digest_rejected_without_fetching_npm(self):
        path = next(iter(self.store))
        self.store[path] = b"changed wheel"
        self.assertIn(b"package digest mismatch", self.invoke())
        self.assertEqual([x[0] for x in self.requests], [path])

    def test_no_unknown_files_or_overwrite(self):
        self.plan["pip"][0]["wheel"] = "../sample-1.0.0-py3-none-any.whl"
        self.authorize()
        self.invoke()
        self.plan["pip"] = []
        self.authorize()
        self.output.mkdir()
        with self.assertRaisesRegex(packages.Rejected, "already exists"):
            packages.prepare(self.profile, self.catalog, self.output, self.cert)
        self.assertFalse(self.requests)

    def test_direct_urls_and_duplicate_keys_never_reach_mirror(self):
        self.plan["npm"][0]["version"] = "file:unapproved"
        self.authorize()
        self.invoke()
        self.plan["npm"][0]["version"] = "1.0.0"
        self.authorize()
        self.catalog.write_bytes(b'{"npm":[],' + self.catalog.read_bytes()[1:])
        self.config["catalogSha256"] = hashlib.sha256(self.catalog.read_bytes()).hexdigest()
        packages.write_json(self.profile, self.config)
        self.invoke()
        self.assertFalse(self.requests)

    def test_bad_certificate_and_hostname_before_http(self):
        original = self.config["certificateSha256"]
        self.config["certificateSha256"] = "0" * 64
        self.authorize()
        self.assertIn(b"certificate mismatch", self.invoke())
        self.config["certificateSha256"] = original
        self.config["mirror"] = self.config["mirror"].replace("localhost", "127.0.0.1")
        self.authorize()
        self.invoke()
        self.assertFalse(self.requests)

    def test_approval_scope(self):
        original = self.config["mirror"]
        for url in ["http://localhost", "https://localhost/../bad", "https://synthetic-2519@localhost",
                    "https://localhost?synthetic-2519", "https://localhost/#fragment"]:
            self.config["mirror"] = url
            self.authorize()
            self.invoke()
        self.config["mirror"] = original
        self.authorize()
        self.catalog.write_bytes(self.catalog.read_bytes() + b"\n")
        self.assertIn(b"catalog digest mismatch", self.invoke())
        self.plan["npm"][0]["mirror"] = "https://localhost"
        self.authorize()
        self.invoke()
        self.plan["npm"][0].pop("mirror")
        self.plan["npm"][0]["name"] = "../../bad"
        self.authorize()
        self.invoke()
        self.profile.chmod(0o644)
        self.assertIn(b"0600", self.invoke())
        self.assertFalse(self.requests)


if __name__ == "__main__":
    unittest.main()
