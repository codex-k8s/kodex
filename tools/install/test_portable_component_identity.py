"""Настоящие этапы установки входа с локальной моделью Kubernetes и запросов Keycloak."""

import base64
import json
import os
from pathlib import Path
import socket
import sys


# Изоляция сохраняет только исходники этапа и материалы текущей проверки.
LAUNCHER = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import os, sys
root = Path(__file__).parent
assert Path(sys.argv[2]).resolve().is_relative_to(root)
binary="/usr/bin/bwrap"
os.execv(binary, [binary,"--unshare-all","--die-with-parent","--ro-bind","/usr","/usr",
    "--symlink","usr/bin","/bin","--symlink","usr/lib","/lib","--symlink","usr/lib64","/lib64",
    "--proc","/proc","--dev","/dev","--tmpfs","/tmp","--bind",str(root),str(root),
    "--ro-bind",str(root/"client"),str(root/"bin/kubectl"),
    "--chdir",str(root),"--clearenv","--setenv","HOME",str(root),"--setenv","PATH",str(root/"bin"),
    "--setenv","OPENSSL_CONF","/dev/null","--setenv","GOMAXPROCS","1",
    str(root/"release/install.sh"),*sys.argv[1:]])
'''


def send(data=None):
    if data is not None:
        sys.stdout.write(data if isinstance(data, str) else json.dumps(data))
    sys.exit(0)


def keycloak(args, store):
    """Проверяет приватный протокол exec, сохраняет результат команд и обслуживает последующее чтение."""
    script = Path("release/tools/deploy/keycloak-private-request.sh").read_text().rstrip()
    assert args[:8] == ["exec", "-i", "deployment/sso", "--", "sh", "-ec", script, "sh"]
    auth, kind, command, *params = args[8:]
    who, credential, body = sys.stdin.read().split("\n", 2)
    material = Path("material/identity")
    prefix = "admin-client-" if auth == "client" else "bootstrap-admin-"
    assert who == (material / (prefix + ("id" if auth == "client" else "username"))).read_text()
    assert credential == (material / (prefix + ("secret" if auth == "client" else "password"))).read_text()
    assert not any(credential in arg or "synthetic-private" in arg for arg in args)
    path = store / "realm"
    original = (material / "bootstrap-admin-username").read_text()
    state = json.loads(path.read_bytes()) if path.exists() else {
        "master": {"users": {"bootstrap": dict(id="bootstrap", username=original)}},
        "kodex": {}, "activated": False, "checks": 0}
    if auth == "client" and not state["activated"]:
        assert command == "get" and params == ["realms"]
        sys.exit(1)
    assert (auth == "client") == state["activated"]

    def save():
        path.write_text(json.dumps(state))
        send()

    def option(key):
        return params[params.index(key)+1]

    tenant = option("-r") if "-r" in params else "master"
    data = state[tenant]
    fields = {}
    for i, flag in enumerate(params):
        if flag == "-s":
            key, value = params[i+1].split("=", 1)
            fields[key] = json.loads(value) if value[:1] in "[{" or value in ("true", "false") or value.isdecimal() else value
    if command == "add-roles":
        role = option("--rolename")
        if "--uid" in params:
            assert tenant == "master" and option("--uid") == "svc" and role == "admin"
            assert data["clients"]["kodex-sso-bootstrap"]["credential"]
            state["activated"] = True
        elif "--rname" in params:
            assert tenant == "kodex" and option("--rname") == "default-roles-kodex"
            data["default"] = [data["roles"][role]]
        else:
            data["users"][option("--uusername")]["roles"] = [dict(name=role)]
        save()
    if command == "set-password":
        assert kind == "password"
        field = "admin" if tenant == "master" else "owner"
        assert body.rstrip("\n") == (material / (field + "-initial-password")).read_text()
        data["users"][option("--username")]["passwordSet"] = True
        save()
    target = params[0]
    if kind == "json":
        assert command == "update" and target.startswith("clients/")
        client = target.split("/")[1]
        source = material / "admin-client-secret" if client == "kodex-sso-bootstrap" else (
            Path("material/management") / ("oauth2-"+client.removeprefix("kodex-").removesuffix("-proxy")) / "client-secret")
        assert json.loads(body) == dict(secret=source.read_text())
        fields["credential"] = True
    else:
        assert kind == "none" and not body
    if target == "realms" and command == "get":
        state["checks"] += 1
        path.write_text(json.dumps(state))
        send(list(data.get("realms", {}).values()))
    if target.startswith("authentication/"):
        if target == "authentication/flows/browser/executions" and command == "get":
            execution = dict(id="form", requirement="REQUIRED", providerId="auth-username-password-form")
            if "form" in data:
                execution["authenticationConfig"] = "amr"
            send([execution])
        if target == "authentication/executions/form/config" and command == "create":
            data["form"] = fields
            save()
        assert target == "authentication/config/amr" and command == "get"
        send(data["form"])
    if target == "roles/default-roles-kodex/composites/realm" and command == "get":
        send(data.get("default", []))
    if target.endswith("/protocol-mappers/models"):
        table = data["clients"][target.split("/")[1]].setdefault("mappers", {})
    else:
        table = data.setdefault(target.split("/")[0], {})
    if command == "create":
        name = next(fields[key] for key in ("username", "clientId", "name", "realm") if key in fields)
        assert name not in table
        if target == "groups":
            fields.update(path="/"+name)
        if target == "realms":
            fields.update(defaultRole=dict(clientRole=False, containerId=name, name="default-roles-"+name))
        if target == "roles":
            fields.update(clientRole=False, containerId=tenant, composite=False)
        table[name] = dict(id=name, **fields)
        save()
    parts = target.split("/")
    if command == "delete":
        assert target == "users/bootstrap" and tenant == "master"
        del table["bootstrap"]
        save()
    if command == "update":
        row = table[parts[1]]
        if parts[2:3] == ["optional-client-scopes"]:
            row["optionalClientScopes"] = [data["client-scopes"][parts[3]]["name"]]
        elif parts[2:3] == ["groups"]:
            row["groups"] = [data["groups"][parts[3]]]
        else:
            row.update(fields)
        save()
    assert command == "get"
    if len(parts) == 1 or parts[-1] == "models":
        send(list(table.values()))
    if parts[1] not in table:
        sys.exit(1)
    row = table[parts[1]]
    if parts[-1] == "service-account-user":
        send(dict(id="svc"))
    if parts[-1] == "groups":
        send(row["groups"])
    if parts[-2:] == ["role-mappings", "realm"]:
        send(row["roles"])
    send(row)


def kubernetes():
    root = Path.cwd()
    if socket.if_nameindex() != [(1, "lo")] or not (root / "bin/kubectl").samefile(root / "client"):
        raise SystemExit("Isolated identity fixture required")
    assert not set(os.environ).intersection({
        "KODEX_KEYCLOAK_ADMIN_INITIAL_PASSWORD", "KODEX_OWNER_INITIAL_PASSWORD",
        "KODEX_RELEASE_REGISTRY_PASSWORD", "KODEX_GITHUB_OWNER_PAT", "KODEX_GITHUB_ARC_TOKEN",
        "KODEX_S3_ACCESS_KEY", "KODEX_S3_SECRET_KEY",
    })
    args = sys.argv[1:]
    assert args[0] == "--kubeconfig" and args[2:4] == ["--context", "fixture"]
    config = Path(args[1])
    assert config.resolve().is_relative_to(root) and config.stat().st_mode & 0o777 == 0o600
    if config != root / "connection":
        assert config.name == "kubeconfig.json" and json.loads(config.read_bytes())["current-context"] == "fixture"
    args = args[4:]
    store = root / "cluster"
    if args == ["config", "view", "--minify", "-o", "jsonpath={.contexts[0].name}"]:
        send("fixture")
    if args in (["get", "--raw=/readyz"], ["get", "namespace", "cert-manager"]):
        send("ok")
    if args[:4] == ["--request-timeout=15s", "get", "namespace", "kodex-system"]:
        send(dict(metadata=dict(name="kodex-system", uid="10000000-0000-4000-8000-000000000002",
                                labels={"app.kubernetes.io/part-of": "kodex"})))
    if args[:2] == ["create", "namespace"]:
        assert args[2] == "identity"
        send(dict(kind="Namespace", metadata=dict(name=args[2])))
    if args == ["apply", "-f", "-"]:
        assert json.load(sys.stdin)["metadata"]["name"] == "identity"
        send()
    if args == ["apply", "--server-side", "--field-manager=kodex-identity-material", "-f", "-"]:
        obj = json.load(sys.stdin)
        file = store / (obj["metadata"]["namespace"]+"."+obj["metadata"]["name"])
        assert file.parent == store and not file.exists()
        file.write_text(json.dumps(obj))
        send()
    if args == ["kustomize", str(root / "release/infra/identity")]:
        binary = str(root / "bin/render")
        os.execve(binary, [binary, *args], {"GOMAXPROCS": "1", "HOME": str(root)})
    if args[:-1] == ["apply", "--dry-run=client", "--validate=false", "-f"]:
        assert Path(args[-1]).is_file()
        send()
    if args[:-1] == ["apply", "--server-side", "--field-manager=kodex-identity", "-f"]:
        sys.path.append("/usr/lib/python3/dist-packages")
        import yaml
        docs = list(yaml.safe_load_all(Path(args[-1]).read_bytes()))
        result = {obj["kind"].lower()+"/"+obj["metadata"]["name"]: obj for obj in docs}
        assert len(result) == len(docs) and "deployment/sso" in result
        (store / "manifest").write_text(json.dumps(result))
        send()
    assert args[0] == "-n" and args[1] in ("identity", "kodex-system")
    ns = args[1]
    a = args[2:]
    if a[0] == "create":
        secret = a[1:3] == ["secret", "generic"]
        assert (secret or a[1] == "configmap") and a[-3:] == ["--dry-run=client", "-o", "yaml"]
        name, *inputs = a[3 if secret else 2:-3]
        data = {}
        for source in inputs:
            flag, key, value = source.split("=", 2)
            file = Path(value)
            assert flag == "--from-file" and file.resolve().is_relative_to(root / "material")
            assert file.stat().st_mode & 0o777 == 0o600 and key not in data
            data[key] = base64.b64encode(file.read_bytes()).decode() if secret else file.read_text()
        send(dict(kind="Secret" if secret else "ConfigMap", metadata=dict(name=name, namespace=ns), data=data))
    if a[0] == "get" and a[1] in ("configmap", "secret"):
        if a[2] == "keycloak-postgresql-tls":
            send("7")
        obj = json.loads((store / (ns+"."+a[2])).read_bytes())
        if a[4] == "json":
            send(obj)
        assert a[4].startswith("jsonpath={.data['")
        send(obj["data"][a[4].split("'")[1]])
    assert ns == "identity"
    if a[0] == "exec":
        if a[1] == "keycloak-postgresql-0":
            assert "PGSSLMODE=verify-full" in a[-1] and "pg_stat_ssl" in a[-1]
            send("t")
        keycloak(a, store)
    docs = json.loads((store / "manifest").read_bytes())
    if a[0] == "wait":
        assert a[1] == "--for=condition=Ready" and a[2] in docs
        send()
    if a[:2] == ["rollout", "status"] and a[2] in docs:
        send()
    if a[:3] == ["patch", "statefulset", "keycloak-postgresql"]:
        revision = json.loads(a[-1])["spec"]["template"]["metadata"]["annotations"]["kodex.io/database-tls-revision"]
        assert revision == "7"
        (store / "revision").write_text(revision)
        send()
    assert a[0] == "get"
    obj = docs[a[1]+"/"+a[2]]
    if a[1] == "ingress":
        rule = obj["spec"]["rules"][0]
        send(rule["host"] if "host" in a[-1] else rule["http"]["paths"][0]["backend"]["service"]["port"]["name"])
    if a[1] == "statefulset":
        send((store / "revision").read_text())
    if a[1] == "serverstransport" and (root / "reject").exists():
        obj["spec"]["insecureSkipVerify"] = True
    send(obj)


def seed(root):
    """Только обязательный остаток предыдущего шага настройки реестра."""
    from test_portable_component_secrets import INTERNAL, PULL

    for name in (*PULL, "registry/release-source/dockerconfig.json"):
        path = root / name
        path.parent.mkdir(parents=True, mode=0o700, exist_ok=True)
        host = INTERNAL if name in PULL else "fixture.invalid"
        path.write_text(json.dumps({"auths": {host: {"auth": "synthetic-private"}}}))


def snapshot(case, store, material):
    """Случайные ключи сверяются со своим источником, затем сравнивается только их назначение."""
    files = {
        "identity.keycloak-bootstrap": {"admin-username": "bootstrap-admin-username",
                                         "admin-password": "bootstrap-admin-password",
                                         "database-password": "database-password", "organization-id": "organization-id"},
        "identity.keycloak-identities": {k: k for k in ("admin-username", "owner-username", "owner-email")},
        "identity.keycloak-initial-passwords": {k: k for k in ("admin-initial-password", "owner-initial-password")},
        "identity.keycloak-admin-client": {"client-id": "admin-client-id", "client-secret": "admin-client-secret"},
        "identity.keycloak-database-ca": {"tls.crt": "database-ca.crt", "tls.key": "database-ca.key"},
        "kodex-system.oauth2-control-center": {k: k for k in ("client-id", "client-secret", "cookie-secret")},
    }
    objects = {p.name: json.loads(p.read_bytes()) for p in store.iterdir()}
    case.assertEqual(objects.pop("revision"), 7)
    for name, mapping in files.items():
        resource = objects.pop(name)
        secret = name != "identity.keycloak-identities"
        case.assertEqual(resource["kind"], "Secret" if secret else "ConfigMap")
        folder = material / ("identity" if name.startswith("identity.") else "management/oauth2-control-center")
        values = {k: (folder / source).read_bytes() for k, source in mapping.items()}
        case.assertTrue(resource["data"] == {k: base64.b64encode(v).decode() if secret else v.decode()
                                            for k, v in values.items()}, "Identity projection differs")
    case.assertEqual(set(objects) - {"realm"}, {"manifest"})
    if "realm" not in objects:
        return objects
    state = objects["realm"]
    case.assertEqual(state["checks"], 2)
    case.assertEqual(set(state["master"]["users"]), {"fixture-admin"})
    case.assertEqual(set(state["kodex"]["users"]), {"fixture-owner"})
    for tenant, name, role in (("master", "fixture-admin", "admin"), ("kodex", "fixture-owner", "kodex-owner")):
        user = state[tenant]["users"][name]
        case.assertTrue(user["passwordSet"])
        case.assertEqual(user["roles"], [{"name": role}])
    case.assertEqual([role["name"] for role in state["kodex"]["default"]], ["kodex-login"])
    case.assertEqual([g["name"] for g in state["kodex"]["users"]["fixture-owner"]["groups"]], ["kodex-owners"])
    clients = state["kodex"]["clients"]
    case.assertEqual(set(clients), {"kodex-control-center", "kodex-control-api", "kodex-control-center-proxy"})
    case.assertTrue(clients["kodex-control-center-proxy"]["credential"])
    mapper = clients["kodex-control-center"]["mappers"]["kodex-organization-id"]["config"]
    case.assertTrue(mapper.pop("claim.value") == (material / "identity/organization-id").read_text())
    return objects


def verify(case, yq, kubectl):
    import shutil
    import subprocess
    import tempfile
    from unittest.mock import patch
    import portable_components as panel
    import portable_operation

    source = panel.INSTALL.parent
    release = case.root / "release"
    for folder, files in (("tools/install", ("target_kubectl.py", "load-env.sh", "ensure_namespace.py",
                                             "reconcile-pull-docker-config.sh")),
                          ("tools/deploy", ("generate-identity-material.sh", "materialize-identity-secrets.sh",
                                            "configure-keycloak.sh", "keycloak-private-request.sh"))):
        (release / folder).mkdir(parents=True)
        for name in files:
            shutil.copy(source / folder / name, release / folder)
    shutil.copy(panel.INSTALL, release)
    identity = source / "infra/identity"
    (release / "infra/identity").mkdir(parents=True)
    for path in (identity / "bootstrap.sh", *identity.glob("*.yaml")):
        case.assertFalse(path.is_symlink())
        shutil.copy(path, release / "infra/identity")
    for command in "jq openssl sha256sum find install cat tr test base64 wc cmp grep".split():
        (case.tools / command).symlink_to(shutil.which(command, path=os.defpath))
    (case.tools / "awk").symlink_to(Path("/usr/bin/awk").resolve())
    launcher = case.root / "launcher"
    launcher.write_text(LAUNCHER)
    launcher.chmod(0o700)
    for name, executable in (("yq", yq), ("render", kubectl)):
        target = case.tools / name
        if Path(executable).resolve().is_relative_to("/usr"):
            target.symlink_to(Path(executable).resolve())
        else:
            shutil.copy(executable, target)
    client = case.root / "client"
    client.write_text("#!/usr/bin/python3 -IS\n" + Path(__file__).read_text())
    client.chmod(0o700)
    case.values.update(MANAGEMENT_SURFACES="control-center", OIDC_HOST="sso.example.test",
                       CONTROL_HOST="control.example.test", GRAFANA_HOST="grafana.example.test",
                       HEADLAMP_HOST="headlamp.example.test", INGRESS_CLASS="traefik", CLUSTER_ISSUER="fixture",
                       INGRESS_NAMESPACE="kube-system", INGRESS_POD_NAME="traefik", KEYCLOAK_ADMIN_USERNAME="fixture-admin",
                       OWNER_USERNAME="fixture-owner", OWNER_EMAIL="owner@example.test",
                       KEYCLOAK_ADMIN_INITIAL_PASSWORD="synthetic-private-admin", OWNER_INITIAL_PASSWORD="synthetic-private-owner")
    valid = case.file("identity", "")
    material = case.root / "material"
    store = case.root / "cluster"
    with patch.object(panel, "INSTALL", launcher), patch.object(tempfile, "tempdir", str(case.root)):
        case.fill("Файл .kodex-env (0600)", valid)
        for mode in ("ready", "reject"):
            history = case.root / ("history-"+mode)
            history.mkdir(mode=0o700)
            case.fill("Личный каталог журнала (0700)", history)
            if mode == "reject":
                (case.root / mode).touch()
            for channel in ("cli", "gui"):
                store.mkdir(mode=0o700)
                seed(material)
                if channel == "cli":
                    command = [launcher, "--env-file", valid, "--non-interactive", "--components", "identity"]
                    output = subprocess.run(command, env=case.env, stdin=subprocess.DEVNULL,
                                            capture_output=True, timeout=90)
                    output_bytes = output.stdout + output.stderr
                    case.assertTrue(b"synthetic-private" not in output_bytes)
                    case.assertFalse(any((material / "identity" / field).read_bytes() in output_bytes
                                         for field in ("bootstrap-admin-password", "database-password",
                                                       "admin-client-secret", "database-ca.key")))
                    if mode == "ready":
                        case.assertEqual(output.returncode, 0)
                        case.assertIn(b"Keycloak bootstrap completed: readback", output.stdout)
                    else:
                        case.assertNotEqual(output.returncode, 0)
                        case.assertIn(b"Keycloak ServersTransport TLS identity mismatch", output.stderr)
                    expected = snapshot(case, store, material)
                    case.assertEqual("realm" in expected, mode == "ready")
                else:
                    case.assertIn("Настроить Keycloak", case.operation("plan"))
                    result = case.operation("apply", "ok")
                    if mode == "ready":
                        case.assertIn("Установщик завершил", result)
                        case.assertIn("Исполнитель подтвердил завершение", case.operation("status"))
                        done, = history.glob("*.done.json")
                        case.assertEqual(json.loads(done.read_bytes())["state"], "VERIFIED")
                    else:
                        case.assertEqual(result, portable_operation.UNKNOWN)
                        case.assertFalse(list(history.glob("*.done.json")))
                    case.assertTrue(snapshot(case, store, material) == expected, "Identity state differs")
                    case.assertFalse(any("synthetic-private" in p.read_text() for p in history.glob("*.json")))
                store.rename(case.root / (mode+"-"+channel))
                material.rename(case.root / ("material-"+mode+"-"+channel))


if __name__ == "__main__":
    kubernetes()
