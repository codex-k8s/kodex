#!/usr/bin/env python3
"""Переключение корня персонального k3d на проверенный Vite, без изменения API и SSO."""
import argparse
import json
import os
from pathlib import Path
import subprocess
from urllib.request import build_opener, ProxyHandler, Request

HOST = "control.127.0.0.2.nip.io"
UI = "staff-control-center"
DEV = "kodex-personal-frontend-dev"
KUBE = ["kubectl", "--context", "k3d-kodex", "-n", "kodex-system"]


def read(*args):
    return json.loads(subprocess.check_output(args))


def check(ok, message):
    if not ok:
        raise SystemExit(message)


def patch(kind, name, uid, path, before, after):
    return [kind, name, [
        {"op": "test", "path": "/metadata/uid", "value": uid},
        {"op": "test", "path": path, "value": before},
        {"op": "replace", "path": path, "value": after},
    ]]


def apply(change):
    kind, name, ops = change
    subprocess.run(KUBE + ["patch", kind, name, "--type=json", "-p", json.dumps(ops)], check=True)


def reverse(change):
    kind, name, (uid, previous, current) = change
    return patch(kind, name, uid["value"], current["path"], current["value"], previous["value"])


def routes(address):
    ingress = read(*KUBE, "get", "ingress", UI, "-o", "json")
    endpoint = read(*KUBE, "get", "endpointslice", DEV, "-o", "json")
    root = {"path": "/", "pathType": "Prefix", "backend": {"service": {"name": UI, "port": {"name": "https"}}}}
    rules = ingress["spec"]["rules"]
    check(rules == [{"host": HOST, "http": {"paths": [root]}}], "Unexpected control ingress")
    check(ingress["metadata"]["annotations"].get("traefik.ingress.kubernetes.io/router.middlewares") ==
          "kodex-system-oauth2-control-center-chain@kubernetescrd", "Unexpected authentication chain")
    check(endpoint["metadata"]["labels"]["kubernetes.io/service-name"] == DEV and
          len(endpoint["endpoints"]) == 1 and len(endpoint["endpoints"][0]["addresses"]) == 1,
          "Unexpected development endpoints")
    config = dict(root, path="/config/runtime-config.json", pathType="Exact")
    dev = dict(root, backend={"service": {"name": DEV, "port": {"name": "http"}}})
    return [
        patch("endpointslice", DEV, endpoint["metadata"]["uid"], "/endpoints/0/addresses",
              endpoint["endpoints"][0]["addresses"], [address]),
        patch("ingress", UI, ingress["metadata"]["uid"], "/spec/rules", rules,
              [{"host": HOST, "http": {"paths": [config, dev]}}]),
    ]


def verified_address(container):
    info, = read("docker", "inspect", "--type=container", container)
    source = Path(__file__).resolve().parents[2] / "services/staff/control-center"
    check(info["State"]["Running"] and any(m["Destination"] == "/workspace" and
          m["Source"] == str(source) and not m["RW"] for m in info["Mounts"]), "Wrong Vite source")
    address = info["NetworkSettings"]["Networks"]["k3d-kodex"]["IPAddress"]
    request = Request(f"http://{address}:5173/", headers={"Host": HOST})
    with build_opener(ProxyHandler({})).open(request, timeout=5) as response:
        check(b'src="/@vite/client"' in response.read(65536), "Vite must serve the root")
    return address


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("container")
    parser.add_argument("record", type=Path)
    parser.add_argument("--restore", action="store_true")
    args = parser.parse_args()
    if args.restore:
        # Из файла не исполняются команды. Разрешены только два проверенных объекта.
        data = json.loads(args.record.read_text())
        check(data["container"] == args.container, "Wrong route record")
        changes = data["changes"]
        check([(k, n) for k, n, _ in changes] == [("endpointslice", DEV), ("ingress", UI)], "Wrong targets")
        for change in reversed(changes):
            apply(reverse(change))
        return
    changes = routes(verified_address(args.container))
    os.umask(0o077)
    with args.record.open("x") as output:
        json.dump({"container": args.container, "changes": changes}, output)
    apply(changes[0])
    apply(changes[1])


if __name__ == "__main__":
    main()
