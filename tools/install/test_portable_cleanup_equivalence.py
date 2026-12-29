"""Штатное планирование и адресное удаление одной синтетической службы без доступа к Docker или кластеру."""

import base64
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import secrets
import ssl
import subprocess
import sys
import threading
import unittest
from urllib.parse import urlsplit

import portable_cleanup as panel
from portable_operation import UNKNOWN
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_release_fixture import uid


CONNECTION = BASE / "connection"
NS = "/api/v1/namespaces"
ITEM = "/apis/apps/v1/namespaces/kodex-system/deployments/test-app"
CLIENT = r'''#!/usr/bin/python3 -IS
import json, sys
from pathlib import Path
base = Path("/fixture")
a = sys.argv[1:]
program = Path(sys.argv[0]).name
if program == "k3d" and a == ["node", "list", "-o", "json"]:
    print(json.dumps([dict(role="server", runtimeLabels={"k3d.cluster": "kodex"}, name="node")]))
elif program == "docker" and a[:2] == ["inspect", "--format"]:
    if a[2:] == ["{{json .Id}}", "node"]:
        print(json.dumps("e" * 64))
    elif a[2:] == ['{{index .Config.Labels "k3d.cluster"}}', "e" * 64]:
        print("kodex")
    else:
        sys.exit(1)
elif program == "kubectl" and a[0] == "--kubeconfig" and a[2:4] == ["--context", "k3d-kodex"]:
    assert Path(a[1]).read_bytes() == (base / "connection").read_bytes()
    if a[-7:] == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        sys.stdout.buffer.write(Path(a[1]).read_bytes())
    elif a[5:8] == ["get", "namespace", "kube-system"]:
        print(json.dumps(dict(kind="Namespace", metadata=dict(name="kube-system", uid=(base / "cluster").read_text()))))
    else:
        sys.exit(1)
else:
    (base / "unexpected").touch()
    sys.exit(1)
'''


def metadata(name, n, namespace=None):
    info = dict(name=name, uid=uid(n), resourceVersion="17", managedFields=[dict(manager="kodex-install")])
    if namespace:
        info.update(namespace=namespace)
    return dict(kind="PartialObjectMetadata", apiVersion="meta.k8s.io/v1", metadata=info)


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

    def do_GET(self):
        path = urlsplit(self.path).path
        if self.server.deny or self.headers.get("Authorization") != self.server.auth:
            self.server.denials += 1
            return self.send({"message": "private-diagnostic"}, 403)
        if path == NS + "/kube-system":
            return self.send(metadata("kube-system", 1))
        if path == "/api/v1":
            return self.send(dict(resources=[]))
        if path == "/apis":
            return self.send(dict(groups=[dict(preferredVersion=dict(groupVersion="apps/v1"))]))
        if path == "/apis/apps/v1":
            return self.send(dict(resources=[dict(name="deployments", verbs=["list", "delete"], namespaced=True)]))
        if path == ITEM:
            return self.send(self.server.row or {}, 200 if self.server.row else 404)
        rows = {NS: [metadata("kube-system", 1), metadata("kodex-system", 2), metadata("kodex-trust", 6)],
                "/api/v1/nodes": [metadata("node", 3)], "/api/v1/persistentvolumes": [],
                "/apis/apps/v1/deployments": [self.server.kept] + ([self.server.row] if self.server.row else [])}
        if path in rows:
            return self.send(dict(kind="PartialObjectMetadataList", apiVersion="meta.k8s.io/v1", items=rows[path]))
        self.server.unexpected = True
        self.send({}, 400)

    def do_DELETE(self):
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.requests.append((self.path, data))
        if (self.path != ITEM or self.headers.get("Authorization") != self.server.auth or not self.server.row or
                data.get("preconditions") != {key: self.server.row["metadata"][key] for key in ("uid", "resourceVersion")}):
            self.server.unexpected = True
            return self.send({}, 409)
        self.server.row = None
        if self.server.lose:
            self.close_connection = True
            return
        self.send({"message": "private-diagnostic"})


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class Cleanup(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    def test_workload(self):
        self.sandbox(__file__, "workload", CLIENT, ["--symlink", BASE / "kubectl", BASE / "docker",
                     "--symlink", BASE / "kubectl", BASE / "k3d"])

    def prepare(self):
        self.init_release()
        os.umask(0o077)
        subprocess.run(["/usr/bin/openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048", "-nodes",
                        "-days", "1", "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", "/tmp/key", "-out", "/tmp/crt"], capture_output=True, check=True, timeout=10)
        self.server = HTTPServer(("127.0.0.1", 0), Cluster)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain("/tmp/crt", "/tmp/key")
        self.server.socket = tls.wrap_socket(self.server.socket, server_side=True)
        endpoint = f"https://127.0.0.1:{self.server.server_port}"
        self.server.auth = "Bearer " + secrets.token_hex(16)
        self.server.unexpected = self.server.lose = self.server.deny = False
        self.server.denials = 0
        self.server.kept = metadata("shared", 5, "kodex-trust")
        self.server.requests = []
        self.server.row = metadata("test-app", 4, "kodex-system")
        (BASE / "cluster").write_text(uid(1))
        config = dict(apiVersion="v1", kind="Config", users=[dict(name="fixture", user=dict(token=self.server.auth[7:]))],
                      clusters=[dict(name="fixture", cluster={"server": endpoint,
                                 "certificate-authority-data": base64.b64encode(Path("/tmp/crt").read_bytes()).decode()})],
                      contexts=[dict(name=CONTEXT, context=dict(cluster="fixture", user="fixture"))])
        config["current-context"] = CONTEXT
        panel.wizard.write_json(CONNECTION, config)
        self.folder = BASE / "gui"
        self.folder.mkdir(mode=0o700)

    def direct(self):
        folder = BASE / "direct"
        folder.mkdir(mode=0o700)
        client = ["--kubectl", BASE / "kubectl", "--kubeconfig", CONNECTION, "--context", CONTEXT]
        inventory = folder / "inventory.json"
        plan = folder / "cleanup.json"
        result = json.loads(self.cli([sys.executable, "-B", panel.DEV / "installation_inventory.py", *client,
                                      "--with-k3d-storage", "--output", inventory]))
        self.assertEqual(result["status"], "COMPLETE")
        source = ["--inventory", inventory, "--inventory-sha256", panel.wizard.checksum(inventory.read_bytes())]
        result = json.loads(self.cli([sys.executable, "-B", panel.DEV / "installation_cleanup.py", *source,
                                      "--context", CONTEXT, "--cluster-uid", uid(1), "--node-uid", uid(3),
                                      "--preserve-namespace", "kodex-trust", "--output", plan]))
        self.assertEqual((result["status"], result["candidates"]), ("OWNERSHIP_CLASSIFIED", 1))
        command = [sys.executable, "-B", panel.DEV / "installation_apply.py", *client, *source, "--plan", plan,
                   "--plan-sha256", panel.wizard.checksum(plan.read_bytes()), "--phase", "workloads",
                   "--journal", folder / "cleanup.jsonl"]
        self.server.row["metadata"]["resourceVersion"] = "18"
        phase = folder / "phase.json"
        self.assertEqual(json.loads(self.cli([*command, "--phase-report", phase]))["count"], 1)
        pin = panel.read(phase, True)[0]["digest"]
        result = json.loads(self.cli([*command, "--execute", "--reviewed-phase-sha256", pin]))
        self.assertEqual(result["status"], "PHASE_COMPLETE")
        self.assertEqual(json.loads(self.cli([*command, "--observe"]))["status"], "PHASE_ABSENT")
        self.assertEqual(self.server.requests, [(ITEM, dict(kind="DeleteOptions", apiVersion="v1",
                         propagationPolicy="Orphan", preconditions=dict(uid=uid(4), resourceVersion="18")))])
        self.assertIsNone(self.server.row)
        self.expected = self.server.requests
        self.server.requests = []
        self.server.row = metadata("test-app", 4, "kodex-system")

    def exercise(self):
        self.fill("Планы и журнал (0700)", self.folder)
        self.fill("Сохранить пространства через пробел", "kodex-trust")
        self.fill("Ожидаемый UID kube-system", uid(1))
        self.server.deny = True
        self.assertIn("Проверьте права", self.operation("review"))
        self.assertGreater(self.server.denials, 0)
        self.assertFalse((self.folder / "inventory.json").exists())
        self.server.deny = False
        self.assertIn("Принадлежность подтверждена", self.operation("review"))
        for name in ("inventory.json", "cleanup.json"):
            self.assertTrue((self.folder / name).read_bytes() == (BASE / "direct" / name).read_bytes())
        self.fill("Этап", panel.STEPS["workloads"])
        self.assertIn("Выбрано 1", self.operation("review"))
        self.operation("apply", "cancel")
        self.assertFalse(self.server.requests)
        self.server.row["metadata"]["resourceVersion"] = "18"
        self.assertEqual(self.operation("apply", "ok"), UNKNOWN)
        self.assertFalse(self.server.requests)
        self.assertIn("Выбрано 1", self.operation("review"))
        self.server.lose = True
        self.assertEqual(self.operation("apply", "ok"), UNKNOWN)
        self.assertIsNone(self.server.row)
        self.assertIn("подтвердил завершение", self.operation("readback"))
        self.assertEqual(self.server.requests, self.expected)
        self.assertTrue(self.button("apply").instate(("disabled",)))
        self.assertTrue(self.server.kept == metadata("shared", 5, "kodex-trust"))
        self.assertFalse(self.server.unexpected or (BASE / "unexpected").exists())
        for path in self.folder.iterdir():
            if path.is_file():
                self.assertTrue(self.server.auth[7:].encode() not in path.read_bytes())
                self.safe(path.read_text())


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = Cleanup()
    case.prepare()
    thread = threading.Thread(target=case.server.serve_forever)
    thread.start()
    try:
        case.direct()
        case.open_tool("Очистка прежней установки…", CONTEXT, CONNECTION, case.exercise, tab="Установка")
    finally:
        case.server.shutdown()
        thread.join()
        case.server.server_close()
    print("PASS")
