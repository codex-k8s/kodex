"""Штатный оператор обращается по TLS к модели одноразового кластера внутри Bubblewrap."""

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import shutil
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import unittest
from urllib.parse import urlsplit

import portable_local_secret as panel
from test_portable_observations_equivalence import BASE, CONTEXT, ObservationSandbox


APP = "runtime-secret-maintenance"
SOURCE = panel.wizard.ROOT / "services/internal/control-plane"
SCRIPT = "tools/dev/runtime-secret-maintenance.sh"
NS = "/api/v1/namespaces"
BROKER = "/apis/apps/v1/namespaces/kodex-system/deployments/secret-broker"
REFERENCE = "sec_synthetic"
NAME = "runtime-secret-" + hashlib.sha256(REFERENCE.encode()).hexdigest()[:16] + "-r1"
SECRET = NS + "/kodex-runtime/secrets/" + NAME
CONNECTION = Path("/tmp/connection")
# Разрешён только заранее собранный оператор, команда сборки из аргументов не исполняется.
GO = """#!/bin/bash
set -eu
[[ "$1" == run && "$2" == ./cmd/runtime-secret-maintenance ]] || exit 1
shift 2
exec /fixture/operator "$@"
"""
MARKER = """#!/usr/bin/python3 -IS
from pathlib import Path
import sys
p = Path('/fixture')
if (p / 'mode').read_text() == 'deny':
    (p / 'denied').touch()
    sys.exit(1)
args = sys.argv[1:]
if args[-1] != '/var/lib/kodex-dev/cluster-identity.json':
    sys.exit(1)
if args[:-1] == ['-n', 'stat', '-c', '%u:%g:%a:%F', '--']:
    print('0:0:600:regular file')
elif args[:-1] == ['-n', 'cat', '--']:
    print((p / 'marker').read_text())
else:
    sys.exit(1)
"""
CLIENT = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import json, sys
base = Path('/fixture')
a = sys.argv[1:]
if a[:3] == ["-n", "kodex-system", "exec"]:
    if (a[3:7] != ["-i", "kodex-postgresql-0", "--", "psql"]
        or b"control_plane" not in sys.stdin.buffer.read() or "secret_ref=sec_synthetic" not in a):
        sys.exit(1)
    (base / "references").touch()
    print("t" if (base / "mode").read_text() == "used" else "f")
    sys.exit(0)
if a[0] != "--kubeconfig" or Path(a[1]).read_bytes() != Path("/tmp/connection").read_bytes():
    sys.exit(1)
if a[2:4] != ["--context", "k3d-kodex"]:
    sys.exit(1)
live = json.loads((base / "namespaces").read_bytes())
if a[5:] == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    sys.stdout.buffer.write(Path("/tmp/connection").read_bytes())
elif a[5:] == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
    print(json.dumps(live["kube-system"]))
elif a[5:] == ["get", "namespaces", "-o", "json"]:
    print(json.dumps(dict(items=list(live.values()))))
else:
    sys.exit(1)
'''


def uid(n):
    return f"10000000-0000-4000-8000-{n:012d}"


def metadata(name, n, day):
    return dict(name=name, uid=uid(n), resourceVersion=str(n), creationTimestamp=f"2026-01-0{day}T00:00:00Z")


class Cluster(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send(self, value, code=200):
        body = json.dumps(value).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def missing(self, name):
        self.send(dict(kind="Status", apiVersion="v1", status="Failure", reason="NotFound", code=404,
                       details=dict(name=name)), 404)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == NS:
            self.send(dict(apiVersion="v1", kind="NamespaceList", items=list(self.server.namespaces.values())))
        elif path == SECRET:
            if "as=PartialObjectMetadata" not in self.headers.get("Accept", ""):
                self.send({}, 403)
            elif self.server.secret:
                self.send(self.server.secret)
            else:
                self.missing(NAME)
        elif path == BROKER:
            self.send(self.server.broker)
        elif path.startswith(NS + "/") and path.count("/") == 4:
            name = path.split("/")[-1]
            if name in self.server.namespaces:
                self.send(self.server.namespaces[name])
            else:
                self.missing(name)
        elif path.endswith("/horizontalpodautoscalers"):
            self.send(dict(apiVersion="autoscaling/v2", kind="HorizontalPodAutoscalerList", items=[]))
        elif path.endswith("/pods"):
            self.send(dict(apiVersion="v1", kind="PodList", items=[]))
        elif "/namespaces/kodex-runtime/" in path and path.split("/")[-1] in (
                "serviceaccounts", "deployments", "replicasets", "statefulsets", "daemonsets", "jobs", "cronjobs"):
            self.send(dict(kind="List", items=[]))
        else:
            self.server.unexpected.append("GET")
            self.send({}, 403)

    def body(self):
        return json.loads(self.rfile.read(int(self.headers["Content-Length"])))

    def do_PATCH(self):
        doc = self.server.broker
        meta = doc["metadata"]
        count = 1 - doc["spec"]["replicas"]
        expected = [dict(op="test", path="/metadata/" + key, value=meta[key]) for key in ("uid", "resourceVersion")]
        expected.append(dict(op="replace", path="/spec/replicas", value=count))
        if self.path != BROKER or self.body() != expected:
            self.server.unexpected.append("PATCH")
            self.send({}, 403)
            return
        self.server.effects.append(("scale", count))
        doc["spec"]["replicas"] = count
        doc["status"]["availableReplicas"] = doc["status"]["updatedReplicas"] = count
        meta["resourceVersion"] = str(int(meta["resourceVersion"]) + 1)
        self.send(doc)

    def do_DELETE(self):
        name = self.path.split("/")[-1]
        if self.path == SECRET and self.server.broker["spec"]["replicas"] == 0:
            obj = self.server.secret
        elif self.path == NS + "/" + name and name in panel.TARGETS:
            obj = self.server.namespaces.get(name)
        else:
            obj = None
        if not obj or self.body().get("preconditions") != {k: obj["metadata"][k] for k in ("uid", "resourceVersion")}:
            self.server.unexpected.append("DELETE")
            self.send({}, 403)
            return
        self.server.effects.append(("delete", name))
        if name == NAME:
            self.server.secret = None
        else:
            del self.server.namespaces[name]
            (BASE / "namespaces").write_text(json.dumps(self.server.namespaces))
        self.send(dict(kind="Status", apiVersion="v1", status="Success"))


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class LocalEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.binary = Path(temp.name, "operator")
        env = {k: os.environ[k] for k in ("PATH", "HOME", "GOCACHE", "GOMODCACHE", "GOPATH", "TMPDIR") if k in os.environ}
        env.update(CGO_ENABLED="0", GOTOOLCHAIN="local", GOENV="off", GOWORK="off", GOPROXY="off", GOMAXPROCS="1")
        subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-p=1", "-o", cls.binary, "./cmd/" + APP],
                       cwd=SOURCE, env=env, check=True, capture_output=True, timeout=180)

    def isolated(self, mode):
        mounts = ["--ro-bind", self.binary, BASE / "operator", "--dir", "/src/services/internal/control-plane"]
        for name in ("bash", "dirname", "openssl"):
            mounts.extend(("--ro-bind", shutil.which(name), BASE / name))
        self.sandbox(__file__, mode, CLIENT, mounts,
                     extra_files=("dev/runtime-secret-maintenance.sh", "dev/reset-local.sh"))

    def test_reset(self):
        self.isolated("reset")

    def test_orphan(self):
        self.isolated("orphan")

    def initialize(self):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        self.assertEqual(Path(shutil.which("kubectl")), BASE / "kubectl")
        self.init_release()
        os.umask(0o077)
        for name, value in (("go", GO), ("sudo", MARKER)):
            path = BASE / name
            path.write_text(value)
            path.chmod(0o700)
        self.directory = BASE / "receipts"
        self.directory.mkdir(mode=0o700)
        self.source = self.cli(["git", "rev-parse", "HEAD"]).strip()
        subprocess.run(["openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048", "-nodes",
                        "-days", "1", "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", "/tmp/key", "-out", "/tmp/crt"], capture_output=True, check=True, timeout=10)
        self.server = HTTPServer(("127.0.0.1", 0), Cluster)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain("/tmp/crt", "/tmp/key")
        self.server.socket = tls.wrap_socket(self.server.socket, server_side=True)
        endpoint = f"https://127.0.0.1:{self.server.server_port}"
        cert = Path("/tmp/crt").read_bytes()
        (BASE / "marker").write_text(json.dumps(dict(version=1, apiEndpoint=endpoint, clusterUID=uid(1),
                                                    caSHA256=hashlib.sha256(cert).hexdigest())))
        config = dict(apiVersion="v1", kind="Config", users=[dict(name="fixture", user=dict(token="synthetic"))],
                      clusters=[dict(name="fixture", cluster={"server": endpoint,
                                 "certificate-authority-data": base64.b64encode(cert).decode()})],
                      contexts=[dict(name=CONTEXT, context=dict(cluster="fixture", user="fixture"))])
        config["current-context"] = CONTEXT
        CONNECTION.write_text(json.dumps(config))
        os.environ["KUBECONFIG"] = str(CONNECTION)
        self.server.unexpected = []
        self.reset_model()

    def reset_model(self):
        self.mode("normal")
        live = {}
        for n, name in enumerate(("kube-system", "identity", "kodex-system", "kodex-runtime", "preserved"), 1):
            meta = metadata(name, n, 3 if name == "kodex-system" else 1)
            meta["labels"] = {"app.kubernetes.io/part-of": "kodex", "kodex.dev/local-profile": "hot-reload",
                              "kodex.dev/profile": "web-only", "kodex.dev/capability": "identity"}
            live[name] = dict(apiVersion="v1", kind="Namespace", metadata=meta)
        self.server.namespaces = live
        (BASE / "namespaces").write_text(json.dumps(live))
        meta = metadata(NAME, 6, 2)
        prefix = "runtime-secrets.kodex.dev/"
        annotations = {"revision": "1", "claim-generation": "1", "operation-ref": "secop_synthetic",
                       "secret-ref": REFERENCE, "secret-key": "value", "content-sha256": "a" * 64}
        meta.update(namespace="kodex-runtime", labels={prefix + "managed": "true"},
                    annotations={prefix + k: v for k, v in annotations.items()})
        self.server.secret = dict(kind="PartialObjectMetadata", apiVersion="meta.k8s.io/v1", metadata=meta)
        labels = {"kodex.dev/local-profile": "hot-reload", "kodex.dev/environment": "staging"}
        pod = dict(metadata=dict(labels=labels), spec=dict(serviceAccountName="secret-broker"))
        self.server.broker = dict(kind="Deployment", apiVersion="apps/v1",
                                  metadata=dict(metadata("secret-broker", 7, 1), namespace="kodex-system", generation=1),
                                  spec=dict(replicas=1, template=pod),
                                  status=dict(observedGeneration=1, updatedReplicas=1, availableReplicas=1))
        self.server.effects = []

    def compare(self, mode):
        args = ["bash", SCRIPT, "--context", CONTEXT, "--expected-sha", self.source, "--mode"]
        plan = BASE / "plan"
        if mode == "reset":
            review = args + ["reset", "--inspect"]
            message = "Пространства имён удалены"
        else:
            review = args + ["plan", "--secret-name", NAME, "--plan-file", plan]
            message = "Удаление Secret подтверждено"
        self.mode("deny")
        self.cli(review, ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("normal")
        if mode == "reset":
            pins = json.loads(self.cli(review).splitlines()[0])
            self.assertEqual(set(pins), set(self.server.namespaces))
            apply = args + ["reset", "--reviewed-sha256", panel.digest(pins), "--confirm", "DELETE-KODEX-LOCAL-DATA"]
        else:
            self.mode("used")
            self.cli(review, ok=False)
            self.assertTrue((BASE / "references").exists())
            self.mode("normal")
            self.cli(review)
            original = json.loads(plan.read_bytes())
            self.assertEqual(original["snapshot"]["secret"]["uid"], uid(6))
            apply = args + ["apply", "--reviewed-sha256", panel.wizard.checksum(plan.read_bytes()), "--plan-file", plan]
        self.cli(apply)
        expected = self.server.effects
        if mode == "reset":
            self.assertEqual(expected, [("delete", "kodex-runtime"), ("delete", "kodex-system")])
        else:
            self.assertEqual(expected, [("scale", 0), ("delete", NAME), ("scale", 1)])
        self.reset_model()

        def drive():
            self.fill("Операция", panel.STEPS[mode])
            self.fill("Личный каталог (0700)", self.directory)
            if mode == "orphan":
                self.fill("Имя Secret (для одного объекта)", NAME)
            self.mode("deny")
            self.safe(self.operation("review"))
            self.assertTrue((BASE / "denied").exists())
            self.assertTrue(self.button("apply").instate(("disabled",)))
            if mode == "orphan":
                self.mode("used")
                (BASE / "references").unlink()
                self.safe(self.operation("review"))
                self.assertTrue((BASE / "references").exists())
                self.assertTrue(self.button("apply").instate(("disabled",)))
            self.mode("normal")
            details = self.operation("review")
            if mode == "reset":
                for name in panel.TARGETS:
                    self.assertIn(pins[name], details)
            else:
                self.assertIn(uid(6), details)
                self.assertIn(NAME, details)
            self.operation("apply", "cancel")
            self.assertFalse(self.server.effects)
            obj = self.server.namespaces["kodex-system"] if mode == "reset" else self.server.secret
            old = obj["metadata"]["resourceVersion"]
            obj["metadata"]["resourceVersion"] = "51"
            self.safe(self.operation("apply", "ok"))
            self.assertFalse(self.server.effects)
            obj["metadata"]["resourceVersion"] = old
            self.assertEqual(self.operation("review"), details)
            self.assertIn("Исполнитель завершил", self.operation("apply", "ok"))
            self.assertEqual(self.server.effects, expected)
            saved, = self.directory.glob("*.maintenance.json")
            if mode == "reset":
                self.assertEqual(json.loads(saved.read_bytes()), pins)
            else:
                self.assertEqual(json.loads(saved.read_bytes()), json.loads(plan.read_bytes()))
            self.assertIn(message, self.operation("readback"))
            self.assertEqual(self.server.effects, expected)

        self.open_tool("Секреты локального стенда…", CONTEXT, CONNECTION, drive)
        self.assertFalse(self.server.unexpected)


if __name__ == "__main__":
    case = LocalEquivalence()
    case.initialize()
    with case.server:
        thread = threading.Thread(target=case.server.serve_forever)
        thread.start()
        try:
            case.compare(sys.argv[1])
        finally:
            case.server.shutdown()
            thread.join()
    print("PASS")
