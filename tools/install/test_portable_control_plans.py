"""Два исторических ряда SQL. Внешние службы заменены моделями в одноразовом tmpfs."""

import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys

CA = Path("deploy/k8s/base/platform-state/ca-bundles.yaml")
JOB = Path("deploy/k8s/base/control-plane/migration-job.yaml")
SQL = Path("services/internal/control-plane/cmd/cli/migrations")
RELEASE = Path("tools/release")
HEADS = {"bounded": "20261114130000", "backup": "20261028000100"}
COMMANDS = {"bounded": "up-sentry-observability", "backup": "up-workspace-backup-compatible"}
CA_NAME = "control-plane-postgresql-ca"
NS = ["-n", "kodex-system"]
MODEL = """
import {migrationModel} from './tools/release/fixtures/immutable-plans-synthetic.mjs';
console.log(JSON.stringify(migrationModel(...process.argv.slice(1))));
"""


def files(case, profile):
    yield CA
    yield from (RELEASE / f"{profile}-migration-{key}.sql" for key in ("precondition", "postcondition"))
    yield RELEASE / ("workspace-backup-acl-readback.sql" if case == "backup" else "portable-component-migration-drain.sql")


def mounts(test, case, profile, root, base):
    result = ["--ro-bind", shutil.which("yq"), base / "yq"]
    # Только известные Git исходники. Посторонний SQL из рабочего каталога сюда не попадает.
    tracked = subprocess.check_output(["git", "ls-files", "-z", "--", SQL], cwd=root, timeout=15)
    migrations = [Path(p) for p in tracked.decode().split("\0") if p.endswith(".sql") and Path(p).name[:14] <= HEADS[case]]
    for path in [JOB, *files(case, profile), *migrations]:
        origin = root / path
        test.assertTrue(origin.is_file() and origin == origin.resolve())
        result += ["--ro-bind", origin, base / path]
    return result


FIXTURES = ("fixtures/component-cohort-synthetic.mjs", "fixtures/telegram-introduction-synthetic.mjs",
            "fixtures/immutable-plans-synthetic.mjs", "fixtures/immutable-workspace-synthetic.mjs")


def prepare(test, base, context, write):
    data = json.loads(test.cli(["node", "--input-type=module", "-e", MODEL, test.profile, test.revision, context]))
    data["bundle"] = json.loads(test.cli(["yq", "-o=json", 'select(.kind == "Bundle" and .metadata.name == "' +
                                         CA_NAME + '") | .spec', base / CA]))
    render = json.loads(test.cli(["yq", "-o=json", ".", base / JOB]))
    render["metadata"]["namespace"] = NS[1]
    render["metadata"]["labels"].update(data["apps"]["control-plane"]["metadata"]["labels"])
    write(test.inputs["base-render"], render)
    for name, value in data.pop("inputs").items():
        if name == "publication-evidence":
            test.inputs[name].write_text("".join(json.dumps(row) + "\n" for row in value))
        else:
            write(test.inputs[name], value)
    data["profile"] = test.profile
    test.fixture["migration"] = data
    write(base / "responses", test.fixture)


def query(root, data, args, mode):
    if args == ["get", "namespace", "kodex-system", "-o", "jsonpath={.metadata.uid}"]:
        return data["namespaceUID"]
    if args == ["get", "nodes", "-o", "json"]:
        return {"items": data["nodes"]}
    if args[:4] == ["get", "bundles.trust.cert-manager.io", CA_NAME, "-o"] and args[-1].startswith("jsonpath="):
        return "bundle|1|" + json.dumps(data["bundle"])
    if args == data["command"]:
        raw = sys.stdin.buffer.read()
        if raw.startswith(b"SELECT ") and b"pg_catalog.pg_control_system()" in raw:
            return data["backend"]
        if "nodes" in data and raw == (root / RELEASE / "portable-component-migration-drain.sql").read_bytes():
            return dict(data["before"], profile="PORTABLE_COMPONENT_DRAIN_V1", gooseVersion=data["after"]["gooseVersion"])
        for stage, key in (("before", "precondition"), ("after", "postcondition")):
            if raw == (root / RELEASE / (data["profile"] + "-migration-" + key + ".sql")).read_bytes():
                (root / stage).touch()
                if mode == "busy" and stage == "before":
                    return data[stage] | {"activeRuntimeRuns": 1}
                if mode == "acl-drift" and stage == "after":
                    (root / "drift").touch()
                    return data[stage] | {"backupReaderCatalog": False}
                return data[stage]
    if args[0] == "create" or args[:3] == NS + ["patch"]:
        return change(root, data, args)
    if args[:3] == NS + ["logs"]:
        job = data["jobs"][args[3].removeprefix("job/")]
        if job["spec"]["template"]["spec"]["containers"][0]["args"] == ["check"]:
            return "PostgreSQL connection check completed"
        return "migrated database to version: " + str(data["after"]["gooseVersion"])
    if args[:3] != NS + ["get"]:
        raise ValueError("Unexpected operation")
    kind, name = args[3:5]
    if kind == "jobs" and args[-2:] == ["-o", "json"]:
        return {"items": list(data["jobs"].values())}
    if kind == "pods" and name == "-l" and args[5].startswith("batch.kubernetes.io/job-name="):
        return {"items": [p for p in inventory(data) if p["kind"] == "Pod"
                          and p["metadata"]["ownerReferences"][0]["name"] == args[5].split("=")[1]]}
    if kind in ("job", "pod") and args[5:] == ["--ignore-not-found=true", "-o", "jsonpath={@}"]:
        return next(o for o in inventory(data) if o["kind"].lower() == kind and o["metadata"]["name"] == name)
    if args[5:] == ["-o", "json"]:
        if kind == "deployment":
            return data["apps"][name]
        if (kind, name) == ("configmap", "kodex-installation-profile"):
            return data["installation"]
    if kind == "job" and args[5:] == ["--ignore-not-found=true", "-o", "json"]:
        return data["jobs"].get(name, "")
    if args[-2] == "-o" and args[-1].startswith("jsonpath="):
        if kind == "replicasets,pods,jobs":
            return "\n".join(metadata(data))
        if kind == "deployments,statefulsets,daemonsets,cronjobs" and args[4:6] == ["-l", "app.kubernetes.io/name=backup-controller"]:
            return ""
        if kind == "pods" and args[4:6] == ["-l", "app.kubernetes.io/name in (backup-controller,kodex-postgresql-runtime-credentials)"]:
            return "consumer|Running" if mode == "consumer" else ""
        if (kind, name) == ("pod", "kodex-postgresql-0"):
            return "pod|StatefulSet|kodex-postgresql|set|kodex-postgresql|Running|"
        if (kind, name) == ("configmap", CA_NAME):
            owner = dict(apiVersion="trust.cert-manager.io/v1alpha1", kind="Bundle", controller=True, uid="bundle", name=name)
            return "ca|1|" + CA_NAME + "|" + json.dumps([owner])
        if (kind, name) in (("serviceaccount", "control-plane-migrator"), ("secret", "control-plane-postgres-migration")):
            if args[-1] != r'jsonpath={.metadata.uid}{"|"}{.metadata.resourceVersion}{"|"}{.metadata.labels.app\.kubernetes\.io/part-of}':
                raise ValueError("Unexpected projection")
            return kind + "|1|kodex"
    raise ValueError("Unexpected read")


def denied(test, base):
    scenarios = [("busy", "MIGRATION_OWNER_PRECONDITION_FAILED")]
    if test.case == "backup":
        scenarios.append(("consumer", "MIGRATION_BACKUP_CONSUMERS_MUST_BE_ABSENT"))
    for mode, code in scenarios:
        test.mode(mode)
        test.assertEqual(json.loads(test.cli(test.command(), ok=False)), dict(status="FAIL", code=code))
        test.assertFalse(test.plan.exists())
        test.assertIn(test.profile, test.invoke("review"))
        test.assertIn("План не подтверждён", test.invoke("apply", True))
        test.assertEqual(list(test.directory.glob("*.json")), [])
    test.mode("read")
    (base / "before").unlink()


def compare(test, source, plan, actual, fingerprint):
    test.assertNotEqual(plan["id"], actual["id"])
    version = HEADS[test.case]
    for record in (plan, actual):
        digest = fingerprint(dict(purpose="readonly-check/v1", profile=test.profile, id=record.pop("id")))
        test.assertEqual(record["checkJob"]["metadata"].pop("name"), f"control-plane-migration-check-{version}-{digest[:12]}")
        test.assertEqual(record["migrationVersion"], version)
        test.assertEqual(record["job"]["spec"]["template"]["spec"]["containers"][0]["args"], [COMMANDS[test.case]])
        test.assertEqual(record["checkJob"]["spec"]["template"]["spec"]["containers"][0]["args"], ["check"])
        sql, = (source / SQL).glob(version + "_*.sql")
        test.assertEqual(record["migrationFileSHA256"], hashlib.sha256(sql.read_bytes()).hexdigest())
        if test.case == "bounded":
            test.assertEqual(record["postgresBackend"], test.fixture["migration"]["backend"])
            test.assertEqual(len(record["componentHandoff"]["components"]), 5)
        else:
            sql = source / RELEASE / "workspace-backup-acl-readback.sql"
            test.assertEqual(record["backupACLReadbackSQLSHA256"], hashlib.sha256(sql.read_bytes()).hexdigest())


def child(kind, name, parent, index):
    owner = parent["metadata"]
    return dict(kind=kind, metadata=dict(name=name, namespace=NS[1], uid="synthetic-" + str(index), resourceVersion="1",
                labels=owner["labels"], ownerReferences=[dict(kind=parent["kind"], uid=owner["uid"], name=owner["name"], controller=True)]))


def inventory(data):
    for i, app in enumerate(data["apps"].values()):
        name = app["metadata"]["name"]
        rs = child("ReplicaSet", name + "-rs", app, i)
        yield rs
        for n in range(app["spec"]["replicas"]):
            pod = child("Pod", name + "-" + str(n), rs, 100 + i * 10 + n)
            pod["spec"] = app["spec"]["template"]["spec"]
            pod["status"] = dict(phase="Running", conditions=[dict(type="Ready", status="True")],
                                 containerStatuses=[dict(name=name, ready=True, imageID=pod["spec"]["containers"][0]["image"])])
            yield pod
    for i, job in enumerate(data["jobs"].values()):
        yield job
        pod = child("Pod", job["metadata"]["name"] + "-pod", job, 300 + i)
        pod["spec"] = job["spec"]["template"]["spec"]
        pod["metadata"]["labels"] = job["spec"]["template"]["metadata"]["labels"]
        pod["status"] = dict(phase="Succeeded")
        for group in ("containers", "initContainers"):
            pod["status"][group[:-1] + "Statuses"] = [
                dict(name=c["name"], imageID=c["image"], restartCount=0, state=dict(terminated=dict(exitCode=0)))
                for c in pod["spec"][group]]
        yield pod


def metadata(data):
    for obj in inventory(data):
        m = obj["metadata"]
        yield "\t".join((obj["kind"], m["name"], m["uid"], m["labels"]["app.kubernetes.io/name"], m["namespace"],
                         json.dumps(m.get("ownerReferences", []))))


def change(root, data, args):
    from datetime import datetime, timezone

    if args == ["create", "-f", "-", "-o", "json"]:
        obj = json.load(sys.stdin)
        name = obj["metadata"]["name"]
        assert obj["kind"] == "Job" and name not in data["jobs"]
        main = obj["spec"]["template"]["spec"]["containers"][0]
        if main["args"] != ["check"]:
            assert not any(app["spec"]["replicas"] for app in data["apps"].values())
        data["events"].append(main["args"][0])
        obj["metadata"].update(uid="job-" + str(len(data["jobs"])), resourceVersion="1")
        obj["status"] = dict(succeeded=1, conditions=[dict(type="Complete", status="True")],
                             completionTime=datetime.now(timezone.utc).isoformat())
        data["jobs"][name] = obj
    else:
        assert args[:4] == NS + ["patch", "deployment"] and args[5] == "--type=json"
        name = args[4]
        obj = data["apps"][name]
        if name == "control-plane" and args[6] == "-p":
            patch = json.loads(args[7])
        else:
            assert args[6].startswith("--patch-file=")
            path = Path(args[6].split("=", 1)[1])
            assert path.stat().st_mode & 0o777 == 0o600
            patch = json.loads(path.read_bytes())
        assert [op["path"] for op in patch[:2]] == ["/metadata/uid", "/metadata/resourceVersion"]
        assert [op["op"] for op in patch[:4]] == ["test", "test", "test", "replace"]
        for op in patch:
            *parents, key = op["path"].lstrip("/").split("/")
            key = key.replace("~1", "/").replace("~0", "~")
            dest = obj
            for part in parents:
                dest = dest[part]
            if op["op"] == "test":
                assert dest[key] == op["value"]
            else:
                assert op["op"] in ("add", "replace")
                dest[key] = op["value"]
        if "--dry-run=server" in args:
            return obj
        m = obj["metadata"]
        m.update(generation=m["generation"] + 1, resourceVersion=str(int(m["resourceVersion"]) + 1))
        obj["status"]["observedGeneration"] = m["generation"]
        for key in ("replicas", "updatedReplicas", "readyReplicas", "availableReplicas"):
            obj["status"][key] = obj["spec"]["replicas"]
        data["events"].append([name, obj["spec"]["replicas"]])
    original = json.loads((root / "responses").read_bytes())
    original["migration"] = data
    (root / "responses").write_text(json.dumps(original))
    return obj


def run_phases(test, base, context, config, plan_path, direct, fingerprint):
    import portable_maintenance as panel
    plan = json.loads(plan_path.read_bytes())
    evidence = Path(str(plan_path) + ".jsonl")
    digest = fingerprint(plan)
    test.inputs = {"plan": plan_path}
    phases = [("check", "PASS"), ("stop", "STOPPED"), ("apply", "PASS")]
    if test.case == "bounded":
        phases.append(("handoff", "STAGED"))
    phases.append(("resume", "RESUMED"))
    for phase, expected in phases:
        test.phase = phase
        if direct:
            command = ["node", "tools/release/control-plane-migration.mjs", phase,
                       "--context", context, "--kubeconfig", config, "--profile", test.profile, "--plan", plan_path,
                       "--evidence", evidence, "--confirm", "APPLY-STAGING-CP-MIGRATION"]
            outcome = json.loads(test.cli(command, timeout=50))
            test.assertEqual(outcome["status"], expected)
            if phase == "apply":
                test.assertEqual(outcome["schemaPostcondition"], "PASS")
        else:
            test.choose()
            test.assertIn(digest, test.invoke("review"))
            before = evidence.read_bytes() if evidence.exists() else None
            test.invoke("apply", False)
            test.assertEqual(evidence.read_bytes() if evidence.exists() else None, before)
            test.assertIn(expected, test.invoke("apply", True))
            receipt = test.invoke("receipt")
            test.assertIn("Исполнитель подтвердил завершение", receipt)
            test.assertIn(panel.MODES[phase], receipt)
        if phase == "apply" and test.case == "backup":
            # Даже после успешной Job очередное чтение с неполным ACL должно отказать.
            test.mode("acl-drift")
            (base / "drift").unlink(missing_ok=True)
            if direct:
                check = command[:-2]
                check[2] = "inspect"
                error = json.loads(test.cli(check, ok=False))
                test.assertEqual(error, dict(status="FAIL", code="MIGRATION_POSTCONDITION_FAILED"))
            else:
                test.phase = "inspect"
                test.choose()
                test.assertIn(digest, test.invoke("review"))
                test.assertIn("Результат не подтверждён", test.invoke("apply", True))
            test.assertTrue((base / "drift").exists())
            test.mode("read")
    test.assertEqual(evidence.stat().st_mode & 0o777, 0o600)
    records = [json.loads(row) for row in evidence.read_bytes().splitlines()]
    test.assertEqual(records[0]["planSHA256"], digest)
    state = json.loads((base / "responses").read_bytes())["migration"]
    test.assertEqual(list(state["jobs"]), [plan[k]["metadata"]["name"] for k in ("checkJob", "job")])
    for key in ("checkJob", "job"):
        created = state["jobs"][plan[key]["metadata"]["name"]]
        test.assertEqual(created["spec"], plan[key]["spec"])
        test.assertEqual(list(created["metadata"]["annotations"].values()), [digest])
    ack = next(r for r in records if r["type"] == "READBACK")
    test.assertEqual((ack["status"], ack["schemaPostcondition"], ack["migrationVersion"]), ("PASS", "PASS", HEADS[test.case]))
    test.assertEqual(ack["jobUID"], state["jobs"][ack["jobName"]]["metadata"]["uid"])
    test.assertEqual(state["events"].count("check"), 1)
    test.assertEqual(state["events"].count(COMMANDS[test.case]), 1)
    if test.case == "backup":
        test.assertEqual(state["apps"]["control-plane"]["spec"], test.fixture["migration"]["apps"]["control-plane"]["spec"])
        proof, = [r for r in records if r["type"] == "BACKUP_ACL_RESTORED"]
        test.assertEqual(proof["sqlSHA256"], plan["postconditionSQLSHA256"])
        test.assertEqual(state["events"][-1], ["control-plane", 2])
    else:
        test.assertTrue(any(r["type"] == "PAIR_HANDOFF_ACK" for r in records))
        for part in plan["componentHandoff"]["components"]:
            spec = part["stagedSpec" if part.get("maintenance") else "resumedSpec"]
            test.assertEqual(state["apps"][part["name"]]["spec"], spec)
    return state["events"], [r["type"] for r in records]


def execute(test, base, context, config, output, fingerprint):
    # Две независимые симуляции одной установки. Сравниваем порядок команд
    # и журналов, отдельно проверяя уникальные идентификаторы каждого плана.
    before = (base / "responses").read_bytes()
    direct = run_phases(test, base, context, config, test.plan, True, fingerprint)
    (base / "responses").write_bytes(before)
    actual = run_phases(test, base, context, config, output, False, fingerprint)
    test.assertEqual(actual, direct)
