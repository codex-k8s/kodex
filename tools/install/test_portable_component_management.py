"""Сверка установки отдельной панели Control Center без внешнего OIDC и Kubernetes."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
from unittest.mock import patch

import portable_components as panel
import portable_operation as operation


# В PATH нет действующих клиентов Kubernetes или Helm. Оба независимых запуска
# читают применённые политики из routes.yaml и аргументы прокси из values.
PROXY = r'''#!/usr/bin/python3 -IS
import json, os, subprocess, sys
from pathlib import Path
base = Path(__file__).parent
args = sys.argv[1:]
state = base.parent / "cluster"
mode = (base / "mode").read_text()


def done(obj=None):
    if obj is not None:
        print(json.dumps(obj))
    sys.exit(0)


def record(step):
    with (state / "log").open("a") as out:
        out.write(step+"\n")


def yaml(path, expr):
    return json.loads(subprocess.check_output(["yq","-o=json",expr,path]))


if Path(__file__).name == "helm":
    assert os.environ["HELM_DRIVER"] == "secret"
    assert os.environ["HELM_KUBECONTEXT"] == "fixture"
    assert os.environ["KUBECONFIG"] == os.environ["KODEX_TARGET_KUBECONFIG"]
    if args[:2] == ["pull","oauth2-proxy"]:
        (Path(args[-1]) / "proxy.tgz").write_bytes(b"proxy")
        done()
    if args == ["status","oauth2-control-center","--namespace","kodex-system","-o","json"]:
        done(dict(name="oauth2-control-center", namespace="kodex-system", version=2, info=dict(status="deployed")))
    if args[:3] == ["upgrade","--install","oauth2-control-center"]:
        assert args[4:7] == ["--namespace","kodex-system","--values"]
        assert args[8:] == ["--wait","--timeout","10m"] and (state / "routes").exists()
        values = yaml(args[7], ".")
        assert values["config"]["existingSecret"] == "oauth2-control-center"
        assert "--session-store-type=redis" in values["extraArgs"]
        assert "--oidc-issuer-url=https://sso.example.test/realms/kodex" in values["extraArgs"]
        (state / "values").write_text(json.dumps(values,sort_keys=True))
        record("upgrade")
        done()
elif Path(__file__).name == "go":
    assert args[:1] == ["run"] and Path(args[1]).name == "validate-host-cidr.go"
    assert args[2:] in (["10.43.0.1/32"],["192.0.2.20/32"],["10.43.99.185/32"])
    done()
elif Path(__file__).name == "kubectl":
    assert args[0] == "--kubeconfig" and args[2:4] == ["--context","fixture"]
    a = args[4:]
    if a[:1] == ["--request-timeout=12s"]:
        a = a[1:]
    if a[:1] == ["config"] or a[:2] == ["get","namespace"]:
        os.execv(base / "basic", [str(base / "basic"), *args])
    if a == ["get","--raw=/readyz"]:
        done()
    if a == ["-n","kodex-system","get","secrets","-l","owner=helm,name=oauth2-control-center","-o","name"]:
        print("secret/sh.helm.release.v1.oauth2-control-center.v2")
        print("secret/sh.helm.release.v1.oauth2-control-center.v1")
        done()
    if a == ["-n","default","get","service","kubernetes","-o","json"]:
        done(dict(spec=dict(clusterIP="10.43.0.1")))
    if a == ["-n","default","get","endpoints","kubernetes","-o","json"]:
        done(dict(subsets=[dict(addresses=[dict(ip="192.0.2.20")],ports=[dict(port=6443)])]))
    if a == ["-n","identity","get","service","sso","-o","json"]:
        done(dict(spec=dict(clusterIP="10.43.99.185",ports=[dict(port=443)])))
    if a[:-1] == ["apply","--dry-run=client","--validate=false","-f"]:
        done()
    if a[:-1] == ["apply","--server-side","--field-manager=kodex-management","-f"]:
        routes = Path(a[-1]).read_text()
        assert "namespace: platform-admin" not in routes and "namespace: observability" not in routes
        (state / "routes").write_text(routes)
        record("routes")
        done()
    ns = ["-n","kodex-system"]
    if a == ns + ["get","statefulset","proxy-session-store","-o","json"]:
        done(dict(spec=dict(replicas=1),status=dict(readyReplicas=1)))
    if a == ns + ["get","secret","oauth2-control-center"]:
        done()
    if a == ns + ["rollout","status","deployment/oauth2-control-center","--timeout=3m"]:
        done()
    if a == ns + ["get","deployment","oauth2-control-center","-o","json"]:
        values = json.loads((state / "values").read_bytes())
        proxy = dict(name="oauth2-proxy",args=values["extraArgs"])
        done(dict(spec=dict(template=dict(spec=dict(containers=[proxy],hostAliases=values["hostAliases"])))))
    if a[2:4] == ["get","networkpolicy"] and a[5:] == ["-o","json"]:
        assert a[4] in ("oauth2-control-center-exact-paths","sso-oauth2-proxy-ingress")
        done(yaml(state / "routes", 'select(.kind == "NetworkPolicy" and .metadata.name == "' + a[4] + '")'))
    for resource in (["-n","platform-admin","get","deployment","kodex-headlamp"],
                     ["get","clusterrolebinding","kodex-headlamp-admin"]):
        if a[:len(resource)] == resource:
            record(resource[-1])
            assert a == resource + ["--ignore-not-found","-o","name"]
            if mode == "denied-" + resource[-1]:
                sys.exit(1)
            if mode == "installed-" + resource[-1]:
                print(resource[-2] + "/" + resource[-1])
            done()
    if a == ns + ["get","ingress","staff-control-center","-o","json"]:
        done(dict(metadata=dict(annotations={"traefik.ingress.kubernetes.io/router.middlewares":
                                             "kodex-system-oauth2-control-center-chain@kubernetescrd"})))
    if a == ns + ["get","ingress","staff-control-center-api","-o","json"]:
        record("checked")
        metadata = dict(annotations={"traefik.ingress.kubernetes.io/router.middlewares":
                         "kodex-system-oauth2-control-center-auth@kubernetescrd",
                         "traefik.ingress.kubernetes.io/router.priority":"200"})
        service = dict(name="control-api-gateway",port=dict(name="https"))
        item = dict(path="/api/v1",pathType="Prefix",backend=dict(service=service))
        done(dict(metadata=metadata,spec=dict(rules=[dict(http=dict(paths=[item]))])))
(base / "unexpected").touch()
sys.exit(2)
'''


def verify(case, yq):
    folder = case.root / "release"
    root = panel.INSTALL.parent
    scripts = folder / "tools/install"
    scripts.mkdir(parents=True)
    installer = Path(shutil.copy(panel.INSTALL, folder))
    for name in ("target_kubectl.py", "load-env.sh"):
        shutil.copy(root / "tools/install" / name, scripts)
    surfaces = Path("infra/management-surfaces")
    location = folder / surfaces
    location.mkdir(parents=True)
    for name in ("bootstrap.sh", "control-center-session-store-values.yaml", "oauth2-proxy-values.yaml", "routes.yaml"):
        shutil.copy(root / surfaces / name, location)
    lock = json.loads((root / surfaces / "charts.lock.json").read_bytes())
    for item in lock["charts"]:
        if item["name"] == "oauth2-proxy":
            item["sha256"] = hashlib.sha256(b"proxy").hexdigest()
    (location / "charts.lock.json").write_text(json.dumps(lock))

    # Работа с учётными записями проверяется отдельно. Макет ограничен временным каталогом.
    for name in ("tools/deploy/materialize-identity-secrets.sh", "tools/deploy/configure-keycloak.sh",
                 "infra/identity/bootstrap.sh", "tools/install/reconcile-pull-docker-config.sh"):
        file = folder / name
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text("#!/bin/bash\nexit 0\n")
        file.chmod(0o700)
    for name in ("jq", "sha256sum", "find", "install", "mv", "grep", "wc", "sort", "openssl"):
        (case.tools / name).symlink_to(shutil.which(name, path=os.defpath))
    (case.tools / "yq").symlink_to(yq)
    (case.tools / "kubectl").rename(case.tools / "basic")
    for name in ("helm", "go", "kubectl"):
        binary = case.tools / name
        binary.write_text(PROXY)
        binary.chmod(0o700)
    material = case.root / "material"
    for name in ("identity", "management", "projections", "registry/release-source"):
        (material / name).mkdir(parents=True)
    (material / "registry/release-source/dockerconfig.json").write_text(
        json.dumps({"auths":{case.values["REGISTRY_HOST"]:{"auth":"fixture"}}}))
    case.values.update(MANAGEMENT_SURFACES="control-center", OIDC_HOST="sso.example.test",
                       CONTROL_HOST="control.example.test", GRAFANA_HOST="grafana.example.test",
                       HEADLAMP_HOST="headlamp.example.test", OIDC_CONNECT_ADDRESS="sso.identity.svc.cluster.local:443",
                       OIDC_TARGET_PORT="8443", INGRESS_CLASS="traefik", CLUSTER_ISSUER="fixture",
                       INGRESS_NAMESPACE="kube-system", INGRESS_POD_NAME="traefik")
    valid = case.file("panels", "")
    target = case.root / "cluster"
    with patch.object(panel, "INSTALL", installer):
        case.fill("Файл .kodex-env (0600)", valid)
        for mode in ("ready", "denied-kodex-headlamp", "denied-kodex-headlamp-admin",
                     "installed-kodex-headlamp", "installed-kodex-headlamp-admin"):
            with case.subTest(mode=mode):
                (case.tools / "mode").write_text(mode)
                history = case.root / mode
                history.mkdir(mode=0o700)
                case.fill("Личный каталог журнала (0700)", history)
                target.mkdir()
                command = [installer, "--env-file", valid, "--non-interactive", "--components", "identity,management"]
                direct = subprocess.run(command, env=case.env, capture_output=True, timeout=30)
                case.assertNotIn(b"synthetic-private", direct.stdout + direct.stderr)
                if mode == "ready":
                    case.assertEqual(direct.returncode, 0, direct.stderr[-240:])
                first = case.root / ("cli-" + mode)
                target.rename(first)
                target.mkdir()
                case.assertIn("Компоненты", case.operation("plan"))
                result = case.operation("apply", "ok")
                for name in ("log", "routes", "values"):
                    case.assertEqual((target / name).read_bytes(), (first / name).read_bytes())
                target.rename(case.root / ("gui-" + mode))
                if mode == "ready":
                    case.assertIn("Установщик завершил", result)
                    done, = history.glob("*.done.json")
                    case.assertEqual(json.loads(done.read_bytes())["state"], "VERIFIED")
                    case.assertEqual((first / "log").read_text().splitlines(),
                                     ["routes","upgrade","kodex-headlamp","kodex-headlamp-admin","checked"])
                else:
                    case.assertNotEqual(direct.returncode, 0)
                    reason = b"cannot verify absence" if mode.startswith("denied-") else b"still installed"
                    case.assertIn(reason, direct.stderr)
                    case.assertFalse((first / "log").read_text().endswith("checked\n"))
                    case.assertEqual(result, operation.UNKNOWN)
                    case.assertFalse(list(history.glob("*.done.json")))
    case.assertFalse((case.tools / "unexpected").exists())
