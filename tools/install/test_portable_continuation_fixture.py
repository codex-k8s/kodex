"""Изолированная модель прерванной первой установки для двух способов продолжения."""

import copy
import json
import os
from pathlib import Path
import sys

AREA = Path("/fixture")
CLUSTER = AREA / "cluster"
NAMESPACE = "kodex-system"
PUBLISHER = "internal-rpc-authority-publisher"
REGISTRY = PUBLISHER + "-target-registry"
JOB = "release-artifact-materializer"
SERVICES = ("control-plane", "egress-gateway", "kodex-image-registry-promotion", "kodex-image-registry-pull",
            "kodex-buildkit", "control-api-gateway", "staff-control-center")
LABEL = "app.kubernetes.io/part-of"
IMAGE = "registry.example.org/app@sha256:" + "a" * 64


def resources():
    import authority_registry
    from test_authority_registry import web_only_fixture
    from test_portable_wizard import HEADS

    result = authority_registry.transform(web_only_fixture(), {"schema": "kodex.authority-registry/v1", "source_revision": 1})
    for item in result[1:]:
        item["spec"]["template"]["spec"]["containers"][0]["image"] = IMAGE
    publisher = result[-1]
    for name in SERVICES:
        deployment = copy.deepcopy(publisher)
        deployment["metadata"]["name"] = name
        pod = deployment["spec"]["template"]["spec"]
        pod["containers"][0]["name"] = name
        pod["volumes"] = [dict(name="authority", secret=dict(secretName="synthetic"))]
        result.append(deployment)
    job = copy.deepcopy(result[1])
    job["metadata"]["name"] = JOB
    job["spec"]["selector"]["matchLabels"]["synthetic-job"] = JOB
    job["spec"]["template"]["metadata"]["labels"]["synthetic-job"] = JOB
    result.append(job)
    for name in (NAMESPACE, "kodex-runtime"):
        result.append(dict(apiVersion="v1", kind="Namespace", metadata=dict(name=name, labels={LABEL: "kodex"})))
    result.append(dict(apiVersion="apiextensions.k8s.io/v1", kind="CustomResourceDefinition",
                       metadata=dict(name="samples.example.org", labels={LABEL: "kodex"}),
                       spec=dict(group="example.org", versions=[dict(name="v1", served=True)], names=dict(kind="Sample"))))
    result.append(dict(apiVersion="v1", kind="ConfigMap", immutable=True, data={"mode": "disabled"},
                       metadata=dict(name="observability", namespace=NAMESPACE,
                                     labels={LABEL: "kodex", "kodex.dev/observability-profile": "disabled"})))
    result.append(dict(apiVersion="v1", kind="ConfigMap",
                       metadata=dict(name="kodex-installation-profile", namespace=NAMESPACE, labels={LABEL: "kodex"}),
                       data={"schema-heads.json": json.dumps(HEADS), "source.sha": "1"*40, "release-lock.sha256": "1"*64,
                             "profile.json": json.dumps(dict(public_tls=dict(mode="external"), model_provider="deferred"))}))
    return result


def observe(resource, index):
    current = copy.deepcopy(resource)
    current["metadata"].update(uid=f"12345678-3000-4000-8000-{index:012d}", resourceVersion="1", generation=1)
    if current["kind"] == "Job":
        current["status"] = dict(conditions=[dict(type="Complete", status="True")], succeeded=1,
                                 completionTime="2026-01-01T00:00:00Z")
    if current["kind"] == "Deployment":
        current["status"] = dict(observedGeneration=1, replicas=2, readyReplicas=2, updatedReplicas=2, availableReplicas=2)
    return current


def state():
    return json.loads(CLUSTER.read_text())


def persist(model):
    CLUSTER.write_text(json.dumps(model))


def interrupted(target, stage):
    import yaml
    import authority_registry as registry
    import bootstrap_completion
    import portable_state
    import portable_wizard as wizard
    import test_portable_wizard as fixtures

    render = resources()
    raw = yaml.safe_dump_all(render, sort_keys=False).encode()
    target.config.update(tls="external", ingress_namespace="ingress", ingress_deployment="controller",
                         ingress_service="ingress", render_sha256=wizard.checksum(raw))
    target.stage_contexts(Path(target.config["kubeconfig"]), "fixture", "fixture")
    os.environ["KUBECONFIG"] = target.config["kubeconfig"]
    Path(target.config["render"]).write_bytes(raw)
    target.config = wizard.render_options(wizard.validate(target.config))
    wizard.write_json(target.state / "installation.json", target.config)
    current = {row["metadata"]["name"]: observe(row, i) for i, row in enumerate(render)}
    assert len(current) == len(render)
    current[NAMESPACE]["metadata"]["uid"] = fixtures.NAMESPACE
    current["kube-system"] = dict(kind="Namespace", metadata=dict(name="kube-system", uid=fixtures.CLUSTER))
    for name in SERVICES:
        if stage != "workloads" or name != "control-plane":
            del current[name]
    if stage != "workloads":
        del current[JOB]
    if stage == "initial":
        current[PUBLISHER]["spec"]["replicas"] = 0
        current[PUBLISHER]["status"] = dict(observedGeneration=1)
        old = registry.transform(render, {"schema": "kodex.authority-registry/v1", "source_revision": 7})[0]
        current[REGISTRY] = observe(old, 0)
    digest = wizard.checksum(render[0]["data"]["key-delivery-targets.yaml"].encode())
    signatures = {registry.STATE_SQL: "empty", registry.published_state_sql(digest): "published",
                  registry.BOOTSTRAP_BUSINESS_SQL: "business"}
    heads = {db: fixtures.HEADS[key] for key, (_, db) in portable_state.SCHEMA_TARGETS.items()}
    model = dict(current=current, history=int(stage != "initial"), operations=signatures, runs=0, events=[], heads=heads,
                 routes={r["kind"]: [r["apiVersion"], bool(r["metadata"].get("namespace"))] for r in render})
    persist(model)
    portable_state.State.call = api_call
    client = portable_state.State("fixture")
    client.discover(render)
    receipt = bootstrap_completion.capture(client, render)
    # Сборщик уже удалил bootstrap Jobs. Продолжение обязано принять закреплённый результат.
    for name in bootstrap_completion.JOBS:
        del current[name]
    persist(model)
    target.candidate.update(identityMode="bundled", publicTLSMode="external", renderSHA256=wizard.checksum(raw),
                            images=[IMAGE], releaseLockSHA256="1"*64)
    (AREA / "plan").write_text(json.dumps(target.candidate) + "\n")
    target.completion = target.saved_interrupted_installation(**receipt)
    path = target.state / "preflight.json"
    previous = wizard.read_json(path)
    previous["target"] = wizard.target_state(target.config) | dict(namespaceUID=None, hasInstallation=False)
    wizard.write_json(path, previous, replace=True)
    (target.state / "preimage/candidate-render.yaml").write_bytes(raw)


def replacement():
    """Подмена UID после согласования не меняет семантику профильных проверок."""
    model = state()
    model["current"]["observability"]["metadata"]["uid"] = "12345678-3000-4000-8000-0123456789ab"
    return model


def sql(model, args):
    query = args[-1]
    db = args[args.index("-d")+1]
    if query == "SELECT max(version_id) FROM public.goose_db_version WHERE is_applied":
        return model["heads"][db]
    mode = model["operations"][query]
    if mode == "business":
        assert db == "control_plane"
        return dict(runs=model["runs"], turns=0)
    assert db == "internal_rpc_authority"
    count = model["history"]
    result = dict(rotation_count=count, snapshot_count=count, fence_allows=True)
    if mode == "published":
        result.update(matching_count=count)
    return result


def request(args, payload=None):
    model = state()
    current = model["current"]
    if "--kubeconfig" in args:
        config = args[args.index("--kubeconfig")+1]
    else:
        config = os.environ["KUBECONFIG"]
    assert Path(config).resolve().is_relative_to("/tmp")
    if "config" in args:
        assert args[args.index("config")+1] in ("view", "current-context")
        return Path(config).read_text() if "view" in args else "fixture"
    assert args[args.index("--context")+1] == "fixture"
    assert json.loads(Path(config).read_text())["current-context"] == "fixture"
    if "exec" in args:
        return sql(model, args)
    if "api-versions" in args:
        return "example.org/v1"
    if "get" in args:
        cmd = args[args.index("get")+1:]
        resource = cmd[0]
        if resource == "--raw":
            if cmd[1] == "/apis":
                return dict(groups=[dict(versions=[dict(groupVersion=api)]) for api, _ in model["routes"].values()])
            return dict(resources=[dict(kind=k, name=k.lower()+"s", namespaced=n)
                                   for k, (api, n) in model["routes"].items() if cmd[1] in ("/api/"+api, "/apis/"+api)])
        if resource == "-f":
            return current.get(payload["metadata"]["name"])
        if resource == "namespace":
            if "kodex-runtime" in cmd:
                return dict(items=[current[NAMESPACE], current["kodex-runtime"]])
            return current[cmd[1]]["metadata"]["uid"] if cmd[-1].startswith("jsonpath=") else current[cmd[1]]
        if resource in ("deployments", "deployments,statefulsets,pvc"):
            return dict(items=[v for v in current.values() if v["kind"] == "Deployment" and NAMESPACE in args])
        if resource == "pods":
            return dict(items=[])
        if resource == "pod" and cmd[1] == "system-assistant-warm":
            return None
        if resource.startswith(("deployment/", "configmap/")):
            return current.get(resource.split("/")[1])
        if resource == "job/"+JOB:
            return current[JOB]["status"]["succeeded"] if cmd[-1].startswith("jsonpath=") else current[JOB]
        if resource in ("secret/internal-rpc-authority-restore-evidence", "secret/internal-rpc-authority-snapshot"):
            assert cmd[1:] == ["--ignore-not-found", "-o", "name"]
            return resource
        if resource.startswith("secret/") or resource == "secret" and "-o" not in cmd:
            return None
        if cmd == ["secret", "synthetic", "-o", "json"] and model["history"] == 1:
            return dict(type="Opaque", data={"_generation": "MQ==", "proof": "eA=="},
                        metadata=dict(labels={LABEL: "kodex", "app.kubernetes.io/managed-by": PUBLISHER},
                                      annotations={"kodex.dev/secret-generation": "1"}))
    if "rollout" in args:
        name = args[args.index("status")+1].split("/")[1]
        assert current[name]["status"]["readyReplicas"] == current[name]["spec"]["replicas"]
        return None
    if "can-i" in args:
        user = args[args.index("--as")+1].split(":")[-1]
        verb = args[args.index("can-i")+1]
        resource = args[args.index("can-i")+2]
        namespace = args[args.index("--namespace")+1]
        if (user, namespace, verb, resource) in {
            ("runtime-controller", NAMESPACE, "update", "leases"),
            ("runtime-controller", "kodex-runtime", "create", "pods"),
            ("runtime-controller", "kodex-runtime", "create", "secrets"),
            ("runtime-controller", "kodex-runtime", "create", "persistentvolumeclaims"),
            ("secret-broker", "kodex-runtime", "create", "secrets"),
            ("secret-broker", "kodex-runtime", "delete", "secrets"),
        }:
            return "yes"
        print("no")
        sys.exit(1)
    if "--dry-run=server" in args and any(op in args for op in ("create", "apply", "patch")):
        return None
    if "create" in args:
        value = payload
        name = value["metadata"]["name"]
        assert name in (*SERVICES, JOB) and name not in current and model["history"] == 1
        current[name] = observe(value, 100 + len(model["events"]))
        model["events"].append("create/"+name)
        persist(model)
        return current[name]
    if "patch" in args:
        name = args[args.index("patch")+2]
        obj = current[name]
        patch = payload
        assert patch[:2] == [dict(op="test", path="/metadata/"+k, value=obj["metadata"][k])
                             for k in ("uid", "resourceVersion")]
        for operation in patch[2:]:
            field = operation["path"]
            assert operation["op"] == "add"
            if name == REGISTRY and field == "/metadata/annotations" and not model["history"]:
                obj["metadata"]["annotations"] = operation["value"]
            elif name == REGISTRY and field == "/data" and not model["history"]:
                obj["data"] = operation["value"]
            elif name == PUBLISHER and field == "/spec" and not model["history"]:
                assert obj["spec"]["replicas"] == 0 and operation["value"]["replicas"] == 2
                obj["spec"] = operation["value"]
                obj["status"] = observe(obj, 1)["status"]
                model["history"] += 1
            else:
                raise AssertionError("Unexpected update")
        if patch[2:]:
            model["events"].append("patch/"+name)
            obj["metadata"]["resourceVersion"] = "2"
        persist(model)
        return None
    raise AssertionError("Unexpected Kubernetes request")


def api_call(self, args, value=None):
    """Внутри Python-команд выполняем тот же обмен без сотен запусков интерпретатора."""
    result = request(["--context", self.context, *args], value)
    return b"" if result is None else json.dumps(result).encode()


# Модель содержит только ресурсы для resume. Проверки отдельных продуктов
# не входят в её область. Все проверки истории, render, inventory и readback
# изменённых ресурсов по-прежнему выполняют штатные команды установщика.
PYTHON = r"""#!/bin/bash
set -eu
if [[ $1 == -B ]]; then shift; fi
case "${1##*/}" in
  portable_preflight.py)
    if [[ $2 == --plan ]]; then cat /fixture/plan; fi
    ;;
  provider-bootstrap.py)
    case "$2" in verify-metadata) echo DEFERRED ;; recover) ;; *) exit 2 ;; esac
    ;;
  provider_probe_rollout.py|email_projection.py) ;;
  provider_sandbox_profile.py|ssh_identity_profile.py|ssh_qualification_profile.py|clamav_profile.py|native_integration_egress.py|observability_qualification.py)
    [[ $2 == --check ]]
    ;;
  portable_state.py|authority_registry.py)
    exec /usr/bin/python3 -B - "$@" <<'ENGINE'
import sys
import runpy
sys.argv.pop(0)
sys.path.insert(0, "/src/tools/install")
import portable_state
from test_portable_continuation_fixture import api_call
portable_state.State.call = api_call
if sys.argv[0].endswith("/authority_registry.py"):
    runpy.run_path(sys.argv[0], run_name="__main__")
else:
    if sys.argv[1] == "readback":
        import provider_sandbox_profile, ssh_identity_profile, ssh_qualification_profile
        for component in (provider_sandbox_profile, ssh_identity_profile, ssh_qualification_profile):
            component.validate_render = lambda resources: None
    portable_state.main()
ENGINE
    ;;
  *) exec /usr/bin/python3 -B "$@" ;;
esac
"""


def setup():
    import portable_wizard as wizard
    import shutil
    require_isolation()
    os.umask(0o077)
    os.environ["PATH"] = "/fixture:/usr/bin:/bin"
    wizard.ROOT = Path("/tmp/application")
    shutil.copytree("/src/tools/install", wizard.ROOT / "tools/install")
    shutil.copy("/src/install.sh", wizard.ROOT / "install.sh")
    (wizard.ROOT / "tools/install/secret-projections.json").write_text(json.dumps(
        dict(version=1, namespace=NAMESPACE, secrets=[dict(name="synthetic", dynamic=True, items=[dict(key="proof")])])))
    for name, script in (("python3", PYTHON), ("sleep", "#!/bin/sh\nexit 1\n")):
        (AREA / name).write_text(script)
        (AREA / name).chmod(0o700)

def require_isolation():
    if Path.cwd() != Path("/src") or not (AREA / "fixture").samefile("/home/s/.kube/config"):
        raise SystemExit("Isolated fixture required")


if __name__ == "__main__":
    require_isolation()
    value = request(sys.argv[1:])
    if value is not None:
        print(value if isinstance(value, str) else json.dumps(value))
