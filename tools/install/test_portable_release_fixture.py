"""Модель наблюдаемых ресурсов для CLI выпуска. Вызовы изменяют только JSON внутри Bubblewrap."""

from copy import deepcopy
import hashlib
import json
from pathlib import Path
import sys

ROOT = Path("/fixture")
STATE = ROOT / "resources"
NS = "kodex-system"
APP = "control-plane"
REGISTRY = "registry.example.invalid"
ADDRESS = "192.0.2.9"
NODE = "k3d-kodex-server-0"
LB = "k3d-kodex-serverlb"
LABELS = {"app.kubernetes.io/part-of": "kodex", "kodex.dev/environment": "staging"}


def uid(index):
    return f"10000000-0000-4000-8000-{index:012d}"


def sha(value):
    return hashlib.sha256(value.encode()).hexdigest()


def meta(index, name, namespace=NS):
    return dict(name=name, namespace=namespace, uid=uid(index), resourceVersion="101")


def cluster(case):
    return dict(case=case, writes=[], objects={
        "namespace/kube-system": dict(kind="Namespace", metadata=meta(1, "kube-system")),
        "namespace/kodex-system": dict(kind="Namespace", metadata=meta(2, NS) | dict(labels=LABELS)),
    })


def registry():
    state = cluster("registry")
    name = "image-admission-controller"
    config = "kodex-image-admission-policy"
    env = [dict(name="IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", value=config)]
    state["objects"]["deployment/" + name] = dict(spec=dict(template=dict(spec=dict(containers=[dict(name=name, env=env)]))))
    digest = "sha256:" + "d" * 64
    data = dict(pullRegistryHost=REGISTRY, promotedPullRepository=REGISTRY + "/kodex/roles",
                pullCredentialGeneration="1", trustedRoleBaseDigest=digest, nodeReadbackImage=REGISTRY + "/kodex/agent-runner@" + digest)
    data["policySHA256"] = sha(json.dumps(data, sort_keys=True, separators=(",", ":")) + "\n")
    state["objects"]["configmap/" + config] = dict(metadata=meta(3, config) | dict(labels={"kodex.dev/owner-intent": "true"}),
                                                  data=data, immutable=True)
    state["objects"]["nodes"] = dict(items=[dict(metadata=meta(4, NODE))])
    state["hosts"] = "127.0.0.1 localhost\n192.0.2.1 " + REGISTRY + "\n"
    return state


def application(case):
    state = cluster(case)
    template = dict(metadata=dict(labels={"app.kubernetes.io/name": APP, "app.kubernetes.io/component": APP,
                                         "kodex.dev/local-profile": "stable", "kodex.dev/security-profile": "trusted-cluster"},
                                  annotations={"kubectl.kubernetes.io/default-container": APP,
                                               "kodex.dev/source-sha": "b" * 40,
                                               "kodex.dev/release-provenance-sha256": "c" * 64,
                                               "kodex.dev/application-release": uid(4), "kodex.dev/worker-grant-format": "2"}))
    app = dict(name=APP, image=REGISTRY + "/kodex/control-plane@sha256:" + "a" * 64, command=["/usr/local/bin/control-plane"])
    agent = dict(name="platform-worker-grant-agent", image=REGISTRY + "/kodex/grant@sha256:" + "b" * 64,
                 env=[dict(name="PLATFORM_WORKER_GRANT_INSTANCE_ID", valueFrom=dict(fieldRef=dict(fieldPath="metadata.uid")))])
    pod = dict(containers=[app, agent])
    if case == "scanner":
        name = "previous-scanner"
        pod["serviceAccountName"] = APP
        state["objects"]["configmap/" + name] = dict(kind="ConfigMap", metadata=meta(6, name) | dict(labels=LABELS),
                                                     data={"clamd.conf": "old"})
        pod["containers"].append(dict(name="skill-scanner", command=["/usr/sbin/clamd"],
            args=["--config-file=/etc/kodex-skill-scanner/clamd.conf"],
            volumeMounts=[dict(name="skill-scanner-config", mountPath="/etc/kodex-skill-scanner", readOnly=True)]))
        pod["volumes"] = [dict(name="skill-scanner-config", configMap=dict(name=name)),
                          dict(name="skill-scanner-tmp", emptyDir=dict(sizeLimit="128Mi"))]
    else:
        app["env"] = [dict(name="LOCAL_SENTINEL", value="private-diagnostic")]
    template["spec"] = pod
    state["objects"]["deployment/" + APP] = dict(apiVersion="apps/v1", kind="Deployment",
        metadata=meta(3, APP) | dict(labels=LABELS, generation=5),
        spec=dict(replicas=2, strategy=dict(type="RollingUpdate", rollingUpdate=dict(maxUnavailable=0, maxSurge=1)),
                  template=template),
        status=dict(observedGeneration=5, replicas=2, updatedReplicas=2, availableReplicas=2, readyReplicas=2))
    return state


def resources(deployment):
    # После подтверждённого перехода Controller заменяет ReplicaSet и обе реплики.
    index = deployment["metadata"]["generation"] * 10
    template = deepcopy(deployment["spec"]["template"])
    template["metadata"]["labels"]["pod-template-hash"] = f"hash-{index}"
    owner = dict(kind="Deployment", uid=deployment["metadata"]["uid"], controller=True)
    rows = [dict(kind="ReplicaSet", metadata=dict(namespace=NS, uid=uid(index), ownerReferences=[owner]),
                 spec=dict(template=template))]
    for n in range(1, deployment["spec"]["replicas"] + 1):
        metadata = template["metadata"] | dict(namespace=NS, uid=uid(index + n),
            ownerReferences=[dict(kind="ReplicaSet", uid=uid(index), controller=True)])
        status = dict(phase="Running", conditions=[dict(type="Ready", status="True")],
                      containerStatuses=[dict(name=c["name"], imageID=c["image"], ready=True, state=dict(running={}))
                                         for c in template["spec"]["containers"]])
        rows.append(dict(kind="Pod", metadata=metadata, spec=template["spec"], status=status))
    return dict(items=rows)


def emit(value):
    print(value if isinstance(value, str) else json.dumps(value), end="")
    raise SystemExit(0)


def effect(state, operation, mode):
    state["writes"].append(operation)
    STATE.write_text(json.dumps(state))
    if (mode == "lost" and operation != "config") or (mode == "lost-config" and operation == "config"):
        print("private-diagnostic", file=sys.stderr)
        raise SystemExit(1)
    if operation == "config":
        name, = (key for key in state["objects"] if key.startswith("configmap/control-plane-antivirus-"))
        emit(state["objects"][name])
    emit("")


def docker(state, args, mode):
    # Исходный текст команды для узла не исполняется. Новое значение проверяем
    # до записи в модель вместе с идентификатором и отпечатком предыдущей версии.
    if args in (["inspect", NODE], ["inspect", LB]):
        name = args[1]
        emit([dict(Name="/" + name, Id=sha(name), State=dict(Running=True), Config=dict(Labels={"k3d.cluster": "kodex"}),
                   NetworkSettings=dict(Networks={"k3d-kodex": dict(IPAddress=ADDRESS)}))])
    if args == ["exec", sha(NODE), "cat", "/etc/hosts"]:
        emit(state["hosts"])
    if args[:5] == ["exec", "-i", sha(NODE), "sh", "-ec"] and args[-2:] == ["kodex-host-route", sha(state["hosts"])]:
        desired = sys.stdin.read()
        if desired == f"127.0.0.1 localhost\n{ADDRESS} {REGISTRY}\n":
            state["hosts"] = desired
            effect(state, "route", mode)
    raise ValueError()


def change(state, args, mode):
    objects = state["objects"]
    deployment = objects["deployment/" + APP]
    if state["case"] == "scanner" and args == ["create", "-f", "-", "-o", "json"]:
        value = json.load(sys.stdin)
        key = "configmap/" + value["metadata"]["name"]
        if value["kind"] == "ConfigMap" and value["immutable"] and key not in objects:
            value["metadata"]["uid"] = uid(7)
            objects[key] = value
            effect(state, "config", mode)
    if args == ["rollout", "status", "deployment/control-plane", "--timeout=300s"]:
        emit("")
    if args[:4] != ["patch", "deployment", APP, "--type=json"]:
        raise ValueError()
    metadata = deployment["metadata"]
    guard = [dict(op="test", path="/metadata/" + key, value=metadata[key]) for key in ("uid", "resourceVersion")]
    if state["case"] == "scanner" and args[4:] == ["--patch-file=/dev/stdin"]:
        patch = json.load(sys.stdin)
        if patch[:3] != guard + [dict(op="test", path="/spec", value=deployment["spec"])] or len(patch) != 4:
            raise ValueError()
        if patch[3]["op"] != "replace" or patch[3]["path"] != "/spec":
            raise ValueError()
        deployment["spec"] = patch[3]["value"]
    elif state["case"] == "restart" and args[4] == "--patch" and args[6:] == ["-o", "name"]:
        patch = json.loads(args[5])
        restart = patch[2]["value"]
        if patch != guard + [dict(op="add", path="/spec/template/metadata/annotations/kodex.dev~1application-restart", value=restart)]:
            raise ValueError()
        deployment["spec"]["template"]["metadata"]["annotations"]["kodex.dev/application-restart"] = restart
    else:
        raise ValueError()
    metadata["generation"] += 1
    metadata["resourceVersion"] = str(int(metadata["resourceVersion"]) + 1)
    deployment["status"]["observedGeneration"] = metadata["generation"]
    effect(state, "deployment", mode)


def update_frontend(state, args):
    objects = state["objects"]
    if args == ["rollout", "status", "deployment/staff-control-center", "--timeout=300s"]:
        emit("")
    if args == ["create", "-f", "/dev/stdin", "-o", "json"]:
        result = json.load(sys.stdin)
        if result["kind"] not in ("ServersTransport", "ConfigMap"):
            raise ValueError()
        key = result["kind"].lower() + "/" + result["metadata"]["name"]
        if key in objects or result["metadata"]["namespace"] != NS:
            raise ValueError()
        result["metadata"].update(uid=uid(90 + len(state["writes"])), resourceVersion="1")
        objects[key] = result
    elif (args[0] == "patch" and args[1] in ("deployment", "service", "ingress", "networkpolicy")
          and args[3:] == ["--type=json", "--patch-file=/dev/stdin", "-o", "json"]):
        key = "/".join(args[1:3])
        result = objects[key]
        metadata = result["metadata"]
        patch = json.load(sys.stdin)
        guard = [dict(op="test", path="/metadata/" + k, value=metadata[k]) for k in ("uid", "resourceVersion")]
        if patch[:3] != guard + [dict(op="test", path="/spec", value=result["spec"])]:
            raise ValueError()
        for row in patch[3:]:
            if row["op"] == "replace" and row["path"] == "/spec":
                result["spec"] = row["value"]
            elif row["op"] == "replace" and row["path"] == "/spec/replicas" and row["value"] == 0:
                result["spec"]["replicas"] = 0
            elif row["op"] == "add" and row["path"] == "/metadata/annotations":
                metadata["annotations"] = row["value"]
            else:
                raise ValueError()
        metadata["resourceVersion"] = str(int(metadata["resourceVersion"]) + 1)
        if args[1] == "deployment":
            metadata["generation"] += 1
            count = result["spec"]["replicas"]
            result["status"] = dict(observedGeneration=metadata["generation"], replicas=count, availableReplicas=count,
                                    readyReplicas=count, updatedReplicas=count)
    else:
        raise ValueError()
    state["writes"].append(key)
    STATE.write_text(json.dumps(state))
    emit(result)


def web(state, args):
    objects = state["objects"]
    if args[:2] in (["-n", "identity"], ["-n", "observability"]):
        args = args[2:]
    if args[0] == "get":
        kind, name = args[1:3]
        if args == ["get", "replicasets,pods", "-l", "app.kubernetes.io/name=staff-control-center", "-o", "json"]:
            emit(resources(objects["deployment/staff-control-center"]))
        if kind == "secret" and state["case"] == "frontend" and name in (
                "staff-control-center-backend-tls", "staff-control-center-ingress-client-tls", "control-api-gateway-public-tls-material"):
            if not args[-1].startswith("jsonpath=") or "key" in args[-1] or "crt" not in args[-1]:
                raise ValueError()
            emit("|".join(("secret-" + name, "1", state["certificate"], state["certificate"])))
        result = objects.get(kind.lower() + "/" + name)
        if result is None and "--ignore-not-found" in args:
            emit("")
        if result is not None:
            emit(result)
        raise ValueError()
    if "--dry-run=server" not in args:
        if state["case"] == "frontend":
            update_frontend(state, args)
        raise ValueError()
    body = json.load(sys.stdin)
    if args[0] == "create" and body["kind"] in ("ConfigMap", "Certificate"):
        emit(body["metadata"]["name"])
    if args[0] == "patch" and args[1] in ("deployment", "configmap"):
        resource = objects[args[1] + "/" + args[2]]
        expected = [dict(op="test", path="/metadata/" + key, value=resource["metadata"][key])
                    for key in ("uid", "resourceVersion")]
        key = "data" if args[1] == "configmap" else "spec"
        if len(body) == 4:
            expected.append(dict(op="test", path="/" + key, value=resource[key]))
        if body[:-1] == expected and body[-1]["op"] == "replace" and body[-1]["path"] == "/" + key:
            emit({key: body[-1]["value"]})
    raise ValueError()


def main():
    import os
    args = sys.argv[1:]
    state = json.loads(STATE.read_bytes())
    mode = (ROOT / "mode").read_text()
    objects = state["objects"]
    if Path(sys.argv[0]).name == "docker":
        docker(state, args, mode)
    path = Path(args[1]) if args[0] == "--kubeconfig" else Path(os.environ["KUBECONFIG"])
    if args[0] == "--kubeconfig":
        args = args[2:]
    snapshot = state["case"] == "scanner" and path.is_relative_to("/proc") and path.parent.name == "fd"
    if path == ROOT / "operator.json" and path.read_bytes() != (ROOT / "fixture").read_bytes():
        (ROOT / "other-target").touch()
        raise SystemExit(1)
    if (path.read_bytes() != (ROOT / "fixture").read_bytes() or path.stat().st_mode & 0o777 != (0o400 if snapshot else 0o600)
            or snapshot and path.stat().st_nlink != 0
            or args[:2] != ["--context", "k3d-kodex"]):
        raise ValueError()
    args = args[2:]
    if args[0] in ("--request-timeout=12s", "--request-timeout=15s", "--request-timeout=30s"):
        args = args[1:]
    if args == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        emit(path.read_text())
    if args == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
        emit(objects["namespace/kube-system"])
    if args[:2] == ["-n", NS]:
        args = args[2:]
    if mode == "deny" and args[0] == "get" and args[1] == "namespace":
        (ROOT / "denied").touch()
        print("private-diagnostic", file=sys.stderr)
        raise SystemExit(1)
    if state["case"] in ("frontend", "public"):
        web(state, args)
    if args[0] == "get":
        if args == ["get", "replicasets,pods", "-l", "app.kubernetes.io/name=control-plane,app.kubernetes.io/component=control-plane",
                    "-o", "json"]:
            emit(resources(objects["deployment/" + APP]))
        if args[-2:] == ["-o", "json"]:
            key = "/".join(args[1:3]) if args[1] != "nodes" else "nodes"
            if key not in objects and "--ignore-not-found=true" in args:
                original = ROOT / "operator.json"
                if state["case"] == "scanner" and original.exists():
                    changed = json.loads(original.read_bytes())
                    changed["clusters"][0]["cluster"]["server"] = "https://other.invalid"
                    original.write_text(json.dumps(changed))
                emit("")
            emit(objects[key])
    change(state, args, mode)
