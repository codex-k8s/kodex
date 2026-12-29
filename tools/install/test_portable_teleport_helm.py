"""Настоящие Helm и kubectl, временный HTTPS API и только loopback внутри Bubblewrap."""

import base64
import gzip
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import shutil
import socket
import ssl
import subprocess
import sys
import threading
import unittest
from urllib.parse import parse_qs, urlsplit


ROOT = Path(__file__).resolve().parents[2]
BOOTSTRAP = ROOT / "infra/teleport/bootstrap.sh"
HOME = Path("/tmp/teleport-test")


def encode(raw):
    return base64.b64encode(raw).decode("ascii")


def release(status, storage="secrets"):
    name = "other" if status == "unrelated" else "teleport"
    damaged = status == "damaged"
    revision = "2" if status == "stale" else "1"
    if damaged or status in ("unrelated", "stale"):
        status = "deployed"
    data = dict(name=name, namespace="teleport", version=1, info=dict(status=status),
                chart=dict(metadata=dict(name="teleport", version="1.0.0", apiVersion="v2")))
    raw = encode(gzip.compress(json.dumps(data).encode()))
    if damaged:
        raw = "invalid-fixture-content"
    record = dict(apiVersion="v1", metadata=dict(namespace="teleport", name=f"sh.helm.release.v1.{name}.v{revision}",
                  labels=dict(owner="helm", name=name, status=status, version=revision)))
    if storage == "secrets":
        return record | dict(kind="Secret", type="helm.sh/release.v1", data=dict(release=encode(raw.encode())))
    return record | dict(kind="ConfigMap", data=dict(release=raw))


class Cluster(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def send(self, value, code=200):
        raw = json.dumps(value).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def rejected(self):
        self.server.changes.append(self.command)
        self.send(dict(kind="Status", reason="Forbidden", code=403), 403)

    do_PATCH = do_PUT = do_DELETE = do_POST = rejected

    def do_GET(self):
        url = urlsplit(self.path)
        path = url.path
        if self.headers.get("Authorization") != "Bearer synthetic" or self.headers.get("Impersonate-User"):
            self.server.wrong_identity = True
        other = path.startswith("/other/")
        if other:
            self.server.other.append(path)
            path = path.removeprefix("/other")
        if path == "/version":
            return self.send(dict(major="1", minor="35", gitVersion="v1.35.5"))
        if path == "/api":
            return self.send(dict(kind="APIVersions", versions=["v1"]))
        groups = {"v1": ["Namespace", "Service", "Secret", "ConfigMap"], "apps/v1": ["Deployment", "StatefulSet"],
                  "networking.k8s.io/v1": ["Ingress"], "discovery.k8s.io/v1": ["EndpointSlice"],
                  "cert-manager.io/v1": ["Certificate"], "traefik.io/v1alpha1": ["ServersTransport"],
                  "rbac.authorization.k8s.io/v1": ["ClusterRole", "ClusterRoleBinding"]}
        if path == "/apis":
            rows = []
            for group in list(groups)[1:]:
                name, version = group.split("/")
                item = dict(groupVersion=group, version=version)
                rows.append(dict(name=name, preferredVersion=item, versions=[item]))
            return self.send(dict(kind="APIGroupList", groups=rows))
        if path == "/api/v1/namespaces/teleport":
            manager = dict(manager="kodex-teleport-route", operation="Apply", apiVersion="v1")
            return self.send(dict(kind="Namespace", apiVersion="v1", metadata=dict(name="teleport", uid="test-ns",
                                  resourceVersion="101", managedFields=[manager])))
        for group, kinds in groups.items():
            resources = [dict(kind=kind, name="ingresses" if kind == "Ingress" else kind.lower() + "s", verbs=["get", "list"],
                              namespaced=kind not in ("Namespace", "ClusterRole", "ClusterRoleBinding")) for kind in kinds]
            prefix = "/api/v1" if group == "v1" else "/apis/" + group
            if path == prefix:
                return self.send(dict(kind="APIResourceList", groupVersion=group, resources=resources))
            for resource in resources:
                name, kind = resource["name"], resource["kind"]
                if path == f"{prefix}/namespaces/teleport/{name}":
                    records = []
                    if name in ("secrets", "configmaps") and not other:
                        selector = set(parse_qs(url.query).get("labelSelector", [""])[0].split(","))
                        if self.headers.get("User-Agent", "").lower().startswith("helm"):
                            self.server.helm.add(name)
                        elif selector == {"owner=helm", "name=teleport"}:
                            self.server.history.add(name)
                        else:
                            self.server.broad = True
                        if self.server.status == "denied" or self.server.status == "deny-" + name:
                            return self.send(dict(kind="Status", reason="Forbidden", code=403), 403)
                        if self.server.status and name == self.server.storage and not self.server.status.startswith("deny-"):
                            record = release(self.server.status, name)
                            labels = record["metadata"]["labels"]
                            if selector <= {f"{key}={value}" for key, value in labels.items()}:
                                records.append(record)
                    return self.send(dict(kind=kind + "List", apiVersion=group, metadata=dict(resourceVersion="12"),
                                          items=records))
        self.send(dict(kind="Status", reason="NotFound", status="Failure", code=404), 404)


def check(run):
    if Path.cwd() != Path("/src") or socket.if_nameindex() != [(1, "lo")]:
        raise RuntimeError("Isolation required")
    os.umask(0o077)
    HOME.mkdir()
    key, cert = HOME / "private", HOME / "certificate"
    subprocess.run(["openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "60",
                    "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                    "-keyout", key, "-out", cert], capture_output=True, check=True, timeout=10)
    with HTTPServer(("127.0.0.1", 0), Cluster) as api:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        api.socket = tls.wrap_socket(api.socket, server_side=True)
        origin = f"https://127.0.0.1:{api.server_port}"
        names = {"default": origin, "other": origin + "/other"}
        config = {"kind": "Config", "apiVersion": "v1", "current-context": "default",
                  "users": [dict(name="fixture", user=dict(token="synthetic"))],
                  "contexts": [dict(name=name, context=dict(cluster=name, user="fixture")) for name in names],
                  "clusters": [dict(name=name, cluster={"server": url, "certificate-authority-data": encode(cert.read_bytes())})
                              for name, url in names.items()]}
        (HOME / "config").write_text(json.dumps(config))
        api.other, api.changes, api.broad, api.wrong_identity = [], [], False, False
        thread = threading.Thread(target=api.serve_forever, daemon=True)
        thread.start()
        try:
            run(api, origin, cert)
        finally:
            api.shutdown()
            thread.join()


def exercise(api, origin, cert):
    def run(status, *, mode="inventory", storage="secrets", **settings):
        api.status, api.storage = status, storage
        api.helm, api.history = set(), set()
        cmd = ["bash", BOOTSTRAP, "--mode", mode, "--context", "default", "--backend-address", "10.254.254.1",
               "--backend-ca-file", cert, "--host", "fixture.test", "--ingress-class", "traefik", "--cluster-issuer", "fixture"]
        result = subprocess.run(cmd, capture_output=True, timeout=15, env=dict(os.environ) | settings)
        if api.other or api.changes or api.broad or api.wrong_identity:
            raise AssertionError((status, "wrong target or identity, write or broad inventory"))
        if any(value in result.stderr + result.stdout for value in
               (b"sh.helm.release.v1.", b"invalid-fixture-content", base64.b64encode(b"invalid-fixture-content"))):
            raise AssertionError("Storage payload disclosed")
        if status in (None, "unrelated"):
            if result.returncode or len(result.stdout.strip()) != 64:
                raise AssertionError("Safe namespace rejected")
            if api.helm != {"secrets"} or api.history != {"secrets", "configmaps"}:
                raise AssertionError("Incomplete inventory")
            return
        error = b"existing Helm release requires separate review"
        if settings.get("HELM_DRIVER") in ("memory", "sql"):
            error = b"unsupported Helm storage requires separate review"
        elif status.startswith("deny-"):
            error = b"Helm release inventory unavailable"
        elif status == "damaged" or storage == "configmaps" or settings.get("HELM_DRIVER") == "configmap":
            if api.history != {"secrets", "configmaps"}:
                raise AssertionError((status, "fallback inventory missing"))
        elif api.helm != {"secrets"} or api.history:
            raise AssertionError((status, "expected Helm to detect this release or deny access"))
        if result.returncode == 0 or error not in result.stderr:
            raise AssertionError((status, mode, storage, result.returncode))

    run(None)
    run("unrelated")
    for state in ("deployed", "pending-install", "uninstalled", "failed", "denied", "deny-configmaps"):
        run(state)
    for mode in ("preflight", "apply", "readback"):
        run("deployed", mode=mode)
    run("pending-upgrade", HELM_KUBECONTEXT="other")
    run("pending-upgrade", HELM_KUBEASUSER="other", HELM_KUBETOKEN="other")
    run("pending-upgrade", HELM_KUBEAPISERVER=origin + "/other")
    for driver in ("memory", "sql"):
        run("failed", HELM_DRIVER=driver)
    run("damaged", mode="apply")
    run("pending-rollback", storage="configmaps")
    run("deployed", HELM_DRIVER="configmap")
    run("deny-secrets", HELM_DRIVER="configmap")


def run_fixture(self, entry, *paths):
    args = ["bwrap", "--unshare-all", "--die-with-parent", "--ro-bind", "/usr", "/usr",
            "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
            "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--chdir", "/src", "--clearenv",
            "--setenv", "HOME", HOME, "--setenv", "KUBECONFIG", HOME / "config",
            "--setenv", "PATH", "/tools:/usr/bin:/bin", "--setenv", "GOMAXPROCS", "1"]
    for name in ("helm", "kubectl", "yq"):
        path = shutil.which(name)
        self.assertTrue(path, name)
        args.extend(["--ro-bind", path, "/tools/" + name])
    for path in (*paths, Path(__file__).resolve()):
        args.extend(["--ro-bind", path, "/src/" + str(path.relative_to(ROOT))])
    args.extend(["/usr/bin/python3", "-B", "/src/tools/install/" + entry.name, "--fixture"])
    result = subprocess.run(args, timeout=80, capture_output=True)
    self.assertEqual(result.returncode, 0, result.stderr.decode()[-800:])
    self.assertEqual(result.stdout.strip(), b"PASS")


class PreviousHelm(unittest.TestCase):
    def test_existing_release_is_preserved(self):
        run_fixture(self, Path(__file__), BOOTSTRAP)


if __name__ == "__main__":
    if sys.argv[1:] == ["--fixture"]:
        check(exercise)
        print("PASS")
    else:
        unittest.main()
