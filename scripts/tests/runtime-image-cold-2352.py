#!/usr/bin/env python3
"""Отдельная загрузка OCI в пустой containerd и повтор её параметров в тесте контроллера."""

import hashlib
import http.client
import http.server
import io
import json
import os
from pathlib import Path
import socket
import ssl
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from contextlib import ExitStack, contextmanager
from urllib.parse import urlsplit


def digest(body):
    return "sha256:" + hashlib.sha256(body).hexdigest()


def encode(value):
    return json.dumps(value, separators=(",", ":"), sort_keys=True).encode()


def image():
    # Только тестовый OCI для передачи байтов. Он не получает допуск RoleImage.
    tool = Path("/usr/bin/busybox").read_bytes()
    layer = io.BytesIO()
    with tarfile.open(fileobj=layer, mode="w") as archive:
        item = tarfile.TarInfo("bin/busybox")
        item.mode, item.size = 0o755, len(tool)
        archive.addfile(item, io.BytesIO(tool))
    layer = layer.getvalue()
    config = encode({
        "architecture": "amd64", "os": "linux",
        "config": {"Entrypoint": ["/bin/busybox", "true"]},
        "rootfs": {"type": "layers", "diff_ids": [digest(layer)]},
    })

    def descriptor(data, kind):
        return {"mediaType": "application/vnd.oci.image." + kind,
                "digest": digest(data), "size": len(data)}

    manifest = encode({
        "schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "layers": [descriptor(layer, "layer.v1.tar")],
        "config": descriptor(config, "config.v1+json"),
    })
    return layer, config, manifest


@contextmanager
def daemon(command, directory, env):
    proc = subprocess.Popen(command, cwd=directory, env=env, stdin=subprocess.DEVNULL,
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        yield proc
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def cold_pull(root, registry):
    layer, config, manifest = image()
    env = {"PATH": "/usr/bin:/bin", "HOME": str(root), "TMPDIR": str(root),
           "GOMAXPROCS": "2", "OTEL_TRACES_EXPORTER": "none"}
    cert, key = root / "tls.crt", root / "tls.key"
    subprocess.run(["openssl", "req", "-newkey", "rsa:2048", "-nodes", "-x509",
                    "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                    "-days", "1", "-keyout", key, "-out", cert],
                   stderr=subprocess.DEVNULL, check=True, timeout=10, env=env)
    client = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    client.load_verify_locations(cafile=str(cert))
    server = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    server.load_cert_chain(cert, key)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    conf = root / "registry.yaml"
    conf.write_text(f"""version: 0.1
storage:
  filesystem:
    rootdirectory: {root}/registry
http:
  addr: 127.0.0.1:{port}
  tls:
    certificate: {cert}
    key: {key}
""")
    address = root / "containerd.sock"
    runtime = root / "containerd.toml"
    runtime.write_text(f"""version = 3
root = "{root}/store"
state = "{root}/state"
disabled_plugins = ["io.containerd.cri.v1.images", "io.containerd.cri.v1.runtime", "io.containerd.grpc.v1.cri", "io.containerd.nri.v1.nri"]
[grpc]
address = "{address}"
uid = {os.getuid()}
gid = {os.getgid()}
[ttrpc]
address = "{address}.ttrpc"
uid = {os.getuid()}
gid = {os.getgid()}
""")

    def ctr(*args):
        return subprocess.check_output(["ctr", "--address", address, "--namespace", "cold",
                                        "--timeout", "95s", "content", *args],
                                       env=env, timeout=100, stderr=subprocess.DEVNULL)

    def request(method, path, body=None, media="application/octet-stream"):
        conn = http.client.HTTPSConnection("127.0.0.1", port, context=client, timeout=8)
        try:
            conn.request(method, path, body, {
                "Content-Type": media, "Accept": "application/vnd.oci.image.manifest.v1+json",
            })
            response = conn.getresponse()
            data = response.read()
            if response.status not in (200, 201, 202):
                raise RuntimeError(f"Local registry returned {response.status}")
            return response, data
        finally:
            conn.close()

    with ExitStack() as stack:
        services = [stack.enter_context(daemon(cmd, root, env)) for cmd in (
            [registry, "serve", conf], ["containerd", "--config", runtime])]
        for _ in range(100):
            if any(service.poll() is not None for service in services):
                raise RuntimeError("Local registry or containerd stopped")
            try:
                if address.exists() and request("GET", "/v2/"):
                    break
            except ConnectionRefusedError:
                pass
            time.sleep(0.1)
        else:
            raise TimeoutError("Local registry or containerd did not start")
        path = "/v2/kodex/cold/"
        for blob in (config, layer):
            reply, _ = request("POST", path + "blobs/uploads/", b"")
            url = urlsplit(reply.getheader("Location"))
            request("PUT", url.path + "?" + url.query + "&digest=" + digest(blob), blob)
        request("PUT", path + "manifests/" + digest(manifest), manifest,
                "application/vnd.oci.image.manifest.v1+json")

        # Прокси доступен только на loopback. Удерживаем окончание передачи слоя,
        # не меняя сеть хоста, Content-Length, содержимое и дайджесты реестра.
        delayed = threading.Event()

        class SlowRegistry(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                response, body = request(self.command, self.path)
                self.send_response(response.status)
                for header in ("Content-Type", "Content-Length", "Docker-Content-Digest"):
                    if response.getheader(header):
                        self.send_header(header, response.getheader(header))
                self.end_headers()
                if body == layer:
                    self.wfile.write(body[:65536])
                    delayed.set()
                    time.sleep(59)
                    body = body[65536:]
                self.wfile.write(body)

            do_HEAD = do_GET

            def log_message(self, *_):
                pass

        proxy = stack.enter_context(http.server.ThreadingHTTPServer(("127.0.0.1", 0), SlowRegistry))
        proxy.socket = server.wrap_socket(proxy.socket, server_side=True)
        thread = threading.Thread(target=proxy.serve_forever, daemon=True)
        thread.start()
        stack.callback(thread.join)
        stack.callback(proxy.shutdown)
        if ctr("ls", "-q").strip():
            raise RuntimeError("Expected empty content store")
        target = f"127.0.0.1:{proxy.server_port}/kodex/cold@{digest(manifest)}"
        start = time.monotonic()
        ctr("fetch", "--tlscacert", cert, target)
        elapsed = int((time.monotonic() - start) * 1000)
        if not delayed.is_set() or not 59000 <= elapsed < 95000:
            raise RuntimeError("Unexpected OCI transfer duration")
        for payload in (manifest, config, layer):
            if ctr("get", digest(payload)) != payload:
                raise RuntimeError("Unexpected OCI content")
        return digest(manifest), elapsed


if __name__ == "__main__":
    if len(sys.argv) != 2 or os.geteuid() == 0:
        raise SystemExit("Run as a non-root user: runtime-image-cold-2352.py /path/to/registry")
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="kodex-cold-", dir="/tmp") as directory:
        actual, duration = cold_pull(Path(directory), Path(sys.argv[1]).resolve(strict=True))
    print(f"Verified cold pull: {actual} in {duration}ms", flush=True)
    # Клиент Kubernetes в этом тесте синтетический. В него передаются только
    # измеренная длительность и проверенный дайджест временного образа.
    controller = Path(__file__).resolve().parents[2] / "services/internal/runtime-controller"
    keys = ("PATH", "HOME", "GOPATH", "GOCACHE", "GOTOOLCHAIN", "GOMEMLIMIT", "TMPDIR")
    environment = {name: os.environ[name] for name in keys if name in os.environ}
    environment.update(GOWORK="off", GOPROXY="off", GOMAXPROCS="2",
                       KODEX_TEST_COLD_PULL_DURATION=f"{duration}ms",
                       KODEX_TEST_COLD_PULL_DIGEST=actual)
    subprocess.run(["go", "test", "-race", "-p", "1", "-count=1", "-v",
                    "-run", "^TestRuntimeImagePreparationColdHandoff$", "./internal/workload"],
                   cwd=controller, env=environment, timeout=600, check=True)
