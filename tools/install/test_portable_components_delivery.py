"""Запуск установщика без сети, с отдельными моделями GitHub и Kubernetes для каждого входа."""

import hashlib
import json
import os
from pathlib import Path
import sys


SHA = "a" * 40
PROJECT = "codex-k8s/kodex"
OWNER = "synthetic-private-owner"
ARC = "synthetic-private-arc"
GATE = "kodex-runner-owner-gate"


def send(value=None, code=0):
    if value is not None:
        print(value if isinstance(value, str) else json.dumps(value))
    sys.exit(code)


def record(step):
    with (state / "actions").open("a") as out:
        print(step, file=out)


def arg(key):
    return args[args.index(key) + 1]


def put(key, value):
    (state / key).write_text(json.dumps(value, sort_keys=True))


def get(key):
    return json.loads((state / key).read_text())


def github(token):
    assert os.environ["GH_HOST"] == "github.com"
    binary = args[0]
    if binary == "api":
        method = arg("--method") if "--method" in args else "GET"
        endpoint = args[1] if method == "GET" else args[3]
        assert method == "GET" or token == OWNER
        if endpoint == "user":
            send("42")
        prefix = "repos/" + PROJECT
        if endpoint == prefix + "/git/ref/heads/main":
            assert token == OWNER
            assert method == "GET" and 'refs/heads/main' in arg("--jq")
            actions = (state / "actions").read_text().splitlines()
            if (mode == "older" or mode == "before-build" and "mounted-kodex-ci-deploy" in actions
                    or mode == "before-render" and "build-release.yml" in actions):
                send("c" * 40)
            send(SHA, int(mode == "ref-error"))
        if endpoint == prefix:
            send(dict(id=7, permissions=dict(admin=True)))
        assert endpoint.startswith(prefix + "/")
        key = endpoint[len(prefix)+1:].replace("/", ".")
        if key.endswith(".deployment-branch-policies"):
            send(dict(branch_policies=[dict(name="main", type="branch", id=3)]))
        if method in ("POST", "PUT", "PATCH"):
            data = json.loads(Path(arg("--input")).read_text())
            if method == "POST":
                key += "." + data["name"]
            if key.endswith("KODEX_PRODUCTION_WORKFLOW_SHA"):
                assert data["value"] == SHA
            put(key, data)
            send()
        if not (state / key).exists():
            send(code=1)
        send(get(key)["value"] if "--jq" in args else get(key))
    assert token == OWNER and arg("--repo") == PROJECT
    if args[:2] == ["variable", "set"]:
        assert args[2].startswith("KODEX_")
        put("actions.variables." + args[2], dict(name=args[2], value=arg("--body")))
        send()
    if args[:2] == ["secret", "set"]:
        assert args[2] == "KODEX_RELEASE_REGISTRY_DOCKER_CONFIG_JSON"
        assert json.load(sys.stdin)["auths"] == {"fixture.invalid": {"auth": "fixture"}}
        record("registry-secret")
        put("registry", True)
        send()
    if args[:2] == ["secret", "list"]:
        assert get("registry")
        send("true")
    build = "build-release.yml"
    render = "deploy-production.yml"
    digest = hashlib.sha256(b"lock").hexdigest()
    if binary == "workflow":
        assert args[1] == "run" and args[2] in (build, render) and arg("--ref") == "main"
        assert "source_sha=" + SHA in args
        if args[2] == render:
            assert "build_run_id=101" in args and "release_lock_sha256=" + digest in args
        record(args[2])
        send()
    assert binary == "run"
    if args[1] == "list":
        first = arg("--workflow") == build
        title = f"Build Kodex {SHA}" if first else f"Render Kodex {SHA} from 101"
        send([dict(databaseId=101 if first else 102, headSha=SHA, displayTitle=title,
                   createdAt="2099-01-01T00:00:00Z")])
    assert args[2] in ("101", "102")
    if args[1] == "watch":
        assert "--exit-status" in args
        send()
    assert args[1] == "download"
    folder = Path(arg("--dir"))
    folder.mkdir()
    target, payload = ("release-lock.json", b"lock") if args[2] == "101" else ("release.yaml", b"render")
    (folder / target).write_bytes(payload)
    (folder / Path(target).with_suffix(".sha256")).write_text(hashlib.sha256(payload).hexdigest())
    send()


def yaml(file, select="."):
    import subprocess
    return json.loads(subprocess.check_output(["yq", "-o=json", select, file]))


def helm():
    assert os.environ["HELM_KUBECONTEXT"] == "fixture"
    assert os.environ["HELM_DRIVER"] == "secret"
    if args[0] == "pull":
        name = args[1].split("/")[-1] + "-" + arg("--version") + ".tgz"
        (Path(arg("--destination")) / name).write_bytes(b"fixture-chart")
        send()
    if args[0] == "template":
        send()
    assert args[:2] == ["upgrade", "--install"] and "--wait" in args
    name = args[2]
    values = yaml(arg("-f"))
    assert arg("-n") == ("kodex-ci" if name.endswith("build") else "kodex-ci-deploy")
    record(name)
    put(name, values)
    send()


def gate(ns, command):
    build = ns == "kodex-ci"
    name = ns + "-gate"
    workflow = "build-release.yml" if build else "deploy-production.yml"
    data = {"expected-owner-actor-id": "42", "expected-job": "build" if build else "render",
            "expected-workflow-ref": f"{PROJECT}/.github/workflows/{workflow}@refs/heads/main",
            "expected-workflow-sha": "c" * 40,
            "job-started.sh": (root / "release/infra/arc/job-started-owner-gate.sh").read_text()}
    if command[:3] == ["create", "configmap", GATE]:
        files = {k: Path(v).read_text() for a in command if a.startswith("--from-file=")
                 for _, k, v in [a.split("=", 2)]}
        assert files == data | {"expected-workflow-sha": SHA, "expected-job": data["expected-job"] + "\n",
                               "expected-workflow-ref": data["expected-workflow-ref"] + "\n"}
        send(dict(metadata=dict(namespace=ns), data=files))
    if command[:3] == ["patch", "configmap", GATE]:
        patch = json.loads(arg("--patch"))
        assert patch[0] == dict(op="test", path="/metadata/resourceVersion", value="1")
        assert patch[1:-1] == [dict(op="test", path="/data/"+k, value=data[k]) for k in
                              ("expected-owner-actor-id", "expected-job", "expected-workflow-ref")]
        assert patch[-1] == dict(op="replace", path="/data/expected-workflow-sha", value=SHA)
        record("gate-" + ns)
        put(name, data | {"expected-workflow-sha": SHA})
        send()
    if command[:3] == ["get", "configmap", GATE]:
        send(dict(data=get(name) if (state/name).exists() else data, metadata=dict(resourceVersion="1")))
    if command == ["get", "pods", "-o", "json"]:
        if mode == "list-denied":
            send(code=1)
        send(dict(items=[dict(metadata=dict(name="worker"), spec=dict(volumes=[dict(configMap=dict(name=GATE))]))]))
    if command[:3] == ["get", "pod", "worker"]:
        if mode == "lookup-denied":
            send(code=1)
        assert command[3:] == ["--ignore-not-found", "-o", "name"]
        send("pod/worker")
    if command[:4] == ["exec", "worker", "-c", "runner"]:
        assert command[-2:] == ["cat", "/var/run/kodex-owner-gate/expected-workflow-sha"]
        if build and not (state / "interrupted").exists():
            # Даже полный вывод exec без успешного завершения требует повторного чтения.
            put("interrupted", True)
            send(get(name)["expected-workflow-sha"], 1)
        record("mounted-" + ns)
        send(get(name)["expected-workflow-sha"])


def arc(ns, cmd):
    hp = {"app.kubernetes.io/name": "kodex-registry", "app.kubernetes.io/component": "image-registry"}
    ready = dict(phase="Running", conditions=[dict(type="Ready", status="True")])
    endpoint = "10.0.0.51"
    registry = ns == "kodex-infra"
    port = dict(name="registry" if registry else "https", protocol="TCP")
    if cmd[:2] == ["get", "service"]:
        if registry:
            send(dict(spec=dict(selector=hp, ports=[dict(port, port=5000, targetPort="registry")], clusterIP="10.43.0.2")))
        send(dict(spec=dict(selector={"app.kubernetes.io/name": "traefik"}, ports=[dict(port, port=443)], clusterIP="10.43.0.3")))
    if cmd[:2] == ["get", "endpointslice"]:
        backend = dict(targetRef=dict(kind="Pod", name="registry"), addresses=[endpoint],
                       conditions=dict(ready=True, serving=True))
        send(dict(items=[dict(ports=[dict(port, port=5001 if registry else 8443)], endpoints=[backend])]))
    if cmd[:3] == ["get", "pod", "registry"]:
        container = dict(name="registry", ports=[dict(port, containerPort=5001, hostPort=5001)],
                         env=[dict(name="REGISTRY_HTTP_ADDR", value="0.0.0.0:5001")])
        send(dict(metadata=dict(labels=hp), spec=dict(hostNetwork=True, containers=[container]),
                  status=dict(ready, podIP=endpoint)))
    if cmd[:3] == ["get", "pods", "-l"] and ns == "kube-system":
        send(dict(items=[dict(status=ready)]))
    if cmd[:2] == ["rollout", "status"]:
        send()
    if cmd[:3] == ["get", "secret", "kodex-github-runner-auth"]:
        if not (state / ("credentials-" + ns)).exists():
            send(code=1)
        send(dict(data=dict(github_token="fixture")))
    if cmd[:4] == ["create", "secret", "generic", "kodex-github-runner-auth"]:
        assert cmd[4].startswith("--from-file=github_token=")
        assert Path(cmd[4].split("=", 2)[2]).read_text() == ARC
        record("credentials-" + ns)
        put("credentials-" + ns, True)
        send()
    label = "actions.github.com/scale-set-name"
    name = "kodex-build" if ns == "kodex-ci" else "kodex-deploy"
    if cmd[:2] == ["get", "deployment"]:
        config = get(cmd[2].removesuffix("-gha-rs-controller"))
        template = dict(metadata=dict(annotations=config["podAnnotations"]),
                        spec=dict(containers=[dict(env=config["env"])]))
        send(dict(spec=dict(template=template)))
    if cmd[:3] == ["get", "configmap", "kodex-buildkit-config"]:
        send(dict(data=get("buildkit")))
    if cmd[:3] == ["get", "autoscalingrunnerset", name]:
        values = get(name)
        if name == "kodex-build":
            values["template"]["spec"]["serviceAccountName"] = "kodex-build-gha-rs-no-permission"
        send(dict(spec=values))
    if cmd[:2] == ["get", "autoscalinglistener"]:
        send(dict(items=[dict(spec=dict(autoscalingRunnerSetName=name, autoscalingRunnerSetNamespace=ns,
                                        ephemeralRunnerSetName="ephemeral"))]))
    if cmd[:3] == ["get", "pod", "-l"]:
        send(dict(items=[dict(status=ready, **get(name)["listenerTemplate"])]))
    if cmd[:3] == ["get", "ephemeralrunnerset", "ephemeral"]:
        send(dict(metadata=dict(labels={label: name}), status=dict(currentReplicas=0)))
    raise ValueError


def kubernetes():
    assert args[0] == "--kubeconfig" and args[2:4] == ["--context", "fixture"]
    assert Path(args[1]).name in ("connection", "kubeconfig.json")
    cmd = args[4:]
    if cmd[:2] == ["config", "view"]:
        send("fixture")
    if cmd == ["get", "--raw=/readyz"]:
        record("ready")
        send()
    if cmd[:1] == ["-n"] and cmd[2:5] == ["get", "secrets", "-l"]:
        assert cmd[1] in ("kodex-ci", "kodex-ci-deploy")
        suffix = "build" if cmd[1] == "kodex-ci" else "deploy"
        assert cmd[5] in ("owner=helm,name=kodex-" + suffix, "owner=helm,name=kodex-arc-" + suffix)
        assert cmd[6:] == ["-o","name"]
        send()
    if cmd[:2] == ["version", "-o"]:
        send(dict(serverVersion=dict(minor="34")))
    if cmd[:3] == ["create", "namespace", "kodex-infra"]:
        send("namespace")
    if cmd[0] == "apply":
        file = arg("-f")
        if file == "-":
            data = sys.stdin.read()
            assert data
            if data.startswith("policy"):
                record(data.strip())
        elif "--dry-run=client" not in cmd:
            if file.endswith("owner-gate.yaml"):
                obj = json.loads(Path(file).read_text())
                put(obj["metadata"]["namespace"] + "-gate", obj["data"])
            elif file.endswith("namespace-rbac.yaml"):
                put("buildkit", yaml(file, 'select(.kind == "ConfigMap" and .metadata.name == "kodex-buildkit-config") | .data'))
            elif file.endswith("network-policy.yaml"):
                put("policy", hashlib.sha256(Path(file).read_bytes()).hexdigest())
            else:
                raise ValueError
        send()
    if cmd[0] == "diff":
        assert get("policy") == hashlib.sha256(Path(arg("-f")).read_bytes()).hexdigest()
        send()
    if cmd[:4] == ["auth", "can-i", "get", "secrets"]:
        record("deny-secrets")
        send("no", 1)
    if cmd[0] == "--as=system:admin" and "--dry-run=server" in cmd:
        record("deny-pod")
        send(code=1)
    assert cmd[0] == "-n"
    ns, cmd = cmd[1], cmd[2:]
    if cmd[:2] == ["get", "secret/kodex-external-s3"]:
        keys = ["access-key", "secret-key"] + (["region", "endpoint", "bucket"] if ns == "kodex-system" else [])
        send(dict(data=dict.fromkeys(keys, "fixture")))
    if cmd[:3] == ["get", "service", "kubernetes"]:
        send(dict(spec=dict(clusterIP="10.43.0.1")))
    if cmd[:3] == ["get", "endpoints", "kubernetes"]:
        send(dict(subsets=[dict(addresses=[dict(ip="10.0.0.1")], ports=[dict(port=6443)])]))
    gate(ns, cmd)
    arc(ns, cmd)


def model(program):
    token = os.environ.get("GH_TOKEN")
    assert token in (ARC, OWNER) if program == "gh" else token is None
    private = ("GITHUB_OWNER_PAT", "GITHUB_ARC_TOKEN", "KEYCLOAK_ADMIN_INITIAL_PASSWORD", "OWNER_INITIAL_PASSWORD",
               "S3_ACCESS_KEY", "S3_SECRET_KEY", "SENTRY_DSN", "RELEASE_REGISTRY_PASSWORD")
    assert all("KODEX_" + name not in os.environ for name in private)
    assert all(OWNER not in a and ARC not in a for a in args)
    if program == "git":
        if args == ["rev-parse", "--show-toplevel"]:
            send(str(Path.cwd()))
        if args == ["ls-files", "--error-unmatch", "--", "install.sh"]:
            send("install.sh")
        if args == ["rev-parse", "HEAD"]:
            send("b" * 40 if mode == "early" or (state / "drift").exists() else SHA)
        assert args == ["status", "--porcelain", "--untracked-files=no"]
        send(code=int(mode == "status-error"))
    if program == "gh":
        github(token)
    if program == "helm":
        helm()
    if program == "kubectl":
        kubernetes()
    if program == "sleep":
        assert args == ["2"] and get("interrupted")
        send()
    if program == "curl":
        assert ARC in Path(arg("--config")).read_text() and args[-1].startswith("https://api.github.com/repos/" + PROJECT)
        send(dict(permissions=dict(admin=True), total_count=1))
    if program == "deploy-platform.sh":
        assert arg("--context") == "fixture" and Path(arg("--render")).read_bytes() == b"render"
        record(arg("--mode"))
        send()
    if program == "bootstrap.sh":
        assert arg("--context") == "fixture" and arg("--registry-host") == "fixture.invalid"
        record("registry-" + arg("--mode"))
        send()
    if program == "kubernetes-api-egress.sh":
        name = "policy-" + arg("--namespace") + "-" + arg("--policy")
        if args[0] == "render":
            send(name)
        assert args[0] == "readback" and name in (state / "actions").read_text().splitlines()
        send()
    if program == "verify-oidc-target.sh":
        assert arg("--context") == "fixture"
        record("oidc")
        if mode == "late":
            (state / "drift").touch()
        send()
    if program == "reconcile-nats-runtime-users.sh":
        send("unchanged")
    if program in ("materialize-nats-runtime-users.sh", "reconcile-pull-docker-config.sh"):
        send()
    raise ValueError


if __name__ == "__main__":
    if Path(sys.argv[0]).name == "git" and "KODEX_INSTALL_MODE" not in os.environ:
        if sys.argv[1:] == ["rev-parse", "--show-toplevel"]:
            send(str(Path.cwd()))
        if sys.argv[1:] == ["ls-files", "--error-unmatch", "--", "install.sh"]:
            send("install.sh")
        if sys.argv[1:] == ["rev-parse", "HEAD"]:
            send(SHA)
        assert sys.argv[1:] == ["status", "--porcelain", "--untracked-files=no"]
        send()
    root = Path(os.environ["HOME"])
    state = root / "state"
    args = sys.argv[1:]
    mode = (root / "mode").read_text()
    program = Path(sys.argv[0]).name
    try:
        model(program)
    except Exception as error:
        # Не сериализуем ни окружение, ни аргументы, даже в отрицательной ветке.
        import traceback
        step = traceback.extract_tb(error.__traceback__)[-1].lineno
        record(f"unexpected-{program}-{step}")
        sys.exit(90)


def fixture(case):
    import shutil
    import portable_components as panel
    from test_portable_component_identity import LAUNCHER

    source = panel.INSTALL.parent
    release = case.root / "release"
    (release / "tools/install").mkdir(parents=True)
    (release / "infra/github").mkdir(parents=True)
    shutil.copy(panel.INSTALL, release)
    shutil.copy(source / "infra/github/bootstrap-actions-policy.sh", release / "infra/github")
    shutil.copytree(source / "infra/arc", release / "infra/arc")
    for item in ("configure-github.sh", "release-platform.sh", "load-env.sh", "target_kubectl.py"):
        shutil.copy(source / "tools/install" / item, release / "tools/install")
    lock = release / "infra/arc/chart.lock"
    checksum = hashlib.sha256(b"fixture-chart").hexdigest()
    lock.write_text("".join(line.rsplit(" ", 1)[0] + " " + checksum + "\n" for line in lock.read_text().splitlines()))
    launcher = case.root / "launch"
    launcher.write_text(LAUNCHER)
    launcher.chmod(0o700)
    client = case.root / "client"
    client.write_text("#!/usr/bin/python3 -IS\n" + Path(__file__).read_text())
    client.chmod(0o700)
    for command in "jq grep install sha256sum awk cat date mv rg".split():
        (case.tools / command).symlink_to(Path(shutil.which(command, path=os.defpath)).resolve())
    shutil.copy(case.yq, case.tools / "yq")
    for name in ("bin/helm", "bin/curl", "bin/sleep", "release/infra/bootstrap-registry/bootstrap.sh",
                 "release/tools/deploy/kubernetes-api-egress.sh", "release/tools/install/verify-oidc-target.sh",
                 "release/tools/install/reconcile-pull-docker-config.sh", "release/tools/install/deploy-platform.sh",
                 "release/tools/install/reconcile-nats-runtime-users.sh",
                 "release/tools/install/materialize-nats-runtime-users.sh"):
        path = case.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.symlink_to(client)
    # Дрейф возникает внутри установщика после подтверждения в окне.
    (case.tools / "git").write_text(client.read_text())
    (case.tools / "gh").write_text(client.read_text())
    return launcher


def verify(case, key, parts):
    from unittest.mock import patch
    import subprocess
    import portable_components as panel
    import portable_operation
    import tempfile

    case.values.update(OIDC_HOST="sso.example.test", CONTROL_HOST="control.example.test",
                       OIDC_CONNECT_ADDRESS="sso.identity.svc.cluster.local:443", OIDC_TLS_SERVER_NAME="sso.example.test",
                       OIDC_NAMESPACE="identity", OIDC_POD_NAME="sso", OIDC_POD_COMPONENT="identity-provider",
                       OIDC_TARGET_PORT="8443", INGRESS_CLASS="traefik", CLUSTER_ISSUER="fixture",
                       INGRESS_NAMESPACE="kube-system", INGRESS_POD_NAME="traefik", GITHUB_OWNER_PAT=OWNER,
                       GITHUB_ARC_TOKEN=ARC, SENTRY_DSN="synthetic-private-dsn")
    invalid = case.file("missing-oidc", "OIDC_POD_NAME")
    case.assertNotEqual(case.console(parts, invalid).returncode, 0)
    valid = case.file("workflow", "")
    state = case.root / "state"
    material = case.values["MATERIAL_DIRECTORY"]
    launcher = fixture(case)
    cases = ["ready", "early", "status-error", "older", "ref-error"]
    if key == "platform":
        cases += ["late", "list-denied", "lookup-denied", "before-build", "before-render"]
    with patch.object(panel, "INSTALL", launcher), patch.object(tempfile, "tempdir", str(case.root)):
        case.fill("Файл .kodex-env (0600)", valid)
        for mode in cases:
            history = case.root / ("history-" + mode)
            history.mkdir()
            case.fill("Личный каталог журнала (0700)", history)
            (case.root / "mode").write_text(mode)
            for channel in ("cli", "gui"):
                state.mkdir()
                (state / "actions").touch()
                (material / "projections").mkdir(parents=True)
                registry = material / "registry/release-source"
                registry.mkdir(parents=True)
                (registry / "dockerconfig.json").write_text(json.dumps({"auths": {"fixture.invalid": {"auth": "fixture"}}}))
                if channel == "cli":
                    command = [launcher, "--env-file", valid, "--non-interactive", "--components", parts]
                    if mode == "early":
                        command.extend(["--expected-workflow-sha", SHA])
                    direct = subprocess.run(command, env=case.env, timeout=38, capture_output=True)
                    case.assertFalse(b"synthetic-private" in direct.stderr + direct.stdout)
                    case.assertFalse(b"unexpected" in (state / "actions").read_bytes(), (state / "actions").read_text())
                    if mode == "ready":
                        case.assertEqual(direct.returncode, 0, direct.stderr[-440:])
                        case.assertIn(b"ARC apply and exact operational readback completed" if key == "arc" else
                                      f"source_sha={SHA} build_run_id=101 render_run_id=102".encode(), direct.stdout)
                    else:
                        case.assertNotEqual(direct.returncode, 0)
                        if mode in ("older", "ref-error", "before-build", "before-render"):
                            case.assertIn(b"GitHub main revision unavailable or changed", direct.stderr)
                        else:
                            case.assertIn(b"runner owner gate pod" if mode.endswith("denied") else b"workflow checkout mismatch",
                                          direct.stderr)
                else:
                    review = case.operation("plan")
                    case.assertIn(SHA, review)
                    case.assertFalse("synthetic-private" in review)
                    if mode == "ready":
                        case.operation("apply", "cancel")
                        case.assertFalse((state / "actions").stat().st_size)
                    result = case.operation("apply", "ok")
                    if mode == "ready":
                        case.assertIn("Установщик завершил", result, (state / "actions").read_text())
                        if key == "platform":
                            case.assertIn("№101", result)
                            case.assertIn("№102", result)
                    else:
                        case.assertEqual(result, portable_operation.UNKNOWN)
                    last = json.loads(next(history.glob("*-last.json")).read_bytes())
                    case.assertEqual(last["state"], "STARTED")
                    status = case.operation("status")
                    case.assertIn(last["attempt"], status)
                    if mode == "ready":
                        done = json.loads(next(history.glob("*.done.json")).read_bytes())
                        case.assertEqual(done, dict(last, state="VERIFIED"))
                        case.assertIn("подтвердил завершение", status)
                    else:
                        case.assertFalse(list(history.glob("*.done.json")))
                        case.assertIn(portable_operation.UNKNOWN, status)
                    case.assertFalse(any("synthetic-private" in p.read_text() for p in history.glob("*.json")))
                    case.assertFalse("synthetic-private" in result)
                actions = (state / "actions").read_text().splitlines()
                if mode == "ready":
                    case.assertEqual(get_value(state / "actions.variables.KODEX_PRODUCTION_WORKFLOW_SHA"), SHA)
                    case.assertEqual((material / "github/workflow-sha").read_text(), SHA)
                    if key == "platform":
                        case.assertEqual(actions[-10:], ["gate-kodex-ci", "mounted-kodex-ci", "gate-kodex-ci-deploy",
                            "mounted-kodex-ci-deploy", "build-release.yml", "deploy-production.yml",
                            "prepare-preflight", "preflight", "apply", "readback"])
                    else:
                        case.assertEqual(actions[-8:], ["credentials-kodex-ci", "credentials-kodex-ci-deploy",
                            "kodex-arc-build", "kodex-build", "kodex-arc-deploy", "kodex-deploy", "deny-secrets", "deny-pod"])
                elif mode in ("early", "status-error", "older", "ref-error"):
                    case.assertFalse(actions)
                elif mode == "before-build":
                    case.assertEqual(actions[-1], "mounted-kodex-ci-deploy")
                elif mode == "before-render":
                    case.assertEqual(actions[-1], "build-release.yml")
                elif mode == "late":
                    case.assertEqual(actions[-1], "oidc")
                    case.assertEqual((material / "github/workflow-sha").read_text(), SHA)
                else:
                    case.assertEqual(actions[-1], "gate-kodex-ci")
                current = {p.name: p.read_bytes() for p in state.iterdir()}
                if channel == "cli":
                    expected = current
                else:
                    case.assertTrue(expected == current, "Результаты установщика и мастера различаются")
                state.rename(case.root / f"{mode}-{channel}")
                material.rename(case.root / f"material-{mode}-{channel}")


def get_value(file):
    return json.loads(file.read_text())["value"]
