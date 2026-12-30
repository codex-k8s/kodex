"""Штатное окно проверяет тот же план, что и автономный исполнитель, в сети без внешних адресов."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

import maintenance_availability_queue as worker
import portable_availability as monitor
import portable_runtime as runtime
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox


CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
base = Path(__file__).parent
config = Path("/home/s/.kube/config")
a = sys.argv[1:]
mode = (base / "mode").read_text()


def check(ok):
    if not ok:
        (base / "unexpected").touch()
        sys.exit(1)


def emit(value):
    print(json.dumps(value))
    sys.exit(0)


def verify(path):
    check(path.read_bytes() == config.read_bytes())
    check(path.stat().st_mode & 0o777 == 0o600)


def denied():
    (base / "denied").touch()
    print("private-diagnostic", file=sys.stderr)
    sys.exit(1)


if a[:2] == ["--context=k3d-kodex", "--request-timeout=15s"]:
    import hashlib
    from datetime import datetime, timezone
    verify(Path(os.environ["KUBECONFIG"]))
    check(a[2:4] == ["-n", "kodex-system"])
    a = a[4:]
    path = base / "controller"
    doc = json.loads(path.read_bytes())
    hot = doc["spec"]["template"]["metadata"]["annotations"]["kodex.dev/source-root"]
    if a == ["get", "deployment/runtime-controller", "-o", "json"]:
        emit(doc)
    if a == ["get", "deployment/control-plane", "-o", "json"]:
        emit({"spec": {"template": {"metadata": {"annotations": {"kodex.dev/source-root": hot}}}}})
    if a[:2] == ["get", "namespace"]:
        emit(json.loads((base / "live").read_bytes())["namespace/" + a[2]])
    if a == ["get", "replicasets", "-o", "json"]:
        emit(dict(items=[dict(metadata=dict(uid="rs", ownerReferences=[dict(controller=True, uid=doc["metadata"]["uid"])]))]))
    if a == ["get", "pods", "-o", "json"]:
        emit(dict(items=[dict(metadata=dict(ownerReferences=[dict(controller=True, uid="rs")]),
                              status=dict(phase="Running", conditions=[dict(type="Ready", status="True")]))]))
    if a == ["get", "pods", "-l", "app.kubernetes.io/name=runtime-controller", "-o", "json"]:
        check(doc["spec"]["replicas"] == 0)
        emit(dict(items=[]))
    if a == ["get", "pods", "-l", "app.kubernetes.io/name=control-plane", "-o", "json"]:
        emit(dict(items=[dict(metadata=dict(name="cp", annotations={"kodex.dev/source-root": hot}),
                              status=dict(phase="Running", containerStatuses=[dict(name="control-plane", ready=True)]))]))
    if a[:7] == ["exec", "cp", "-c", "control-plane", "--", "sh", "-c"]:
        # Текст удалённой команды не запускается. Доступен только вымышленный ответ.
        check(len(a) == 8 and "sha256sum /proc/" in a[7])
        print(hashlib.sha256((base / "binary").read_bytes()).hexdigest() + "  /proc/7/exe")
        sys.exit(0)
    if a == ["exec", "-i", "kodex-postgresql-0", "--", "psql", "-X", "-qAt", "-v",
             "ON_ERROR_STOP=1", "-U", "postgres", "-d", "control_plane"]:
        check(sys.stdin.buffer.read() == Path("/src/tools/dev/queued-runtime-source-update.sql").read_bytes())
        if mode == "deny":
            denied()
        emit(dict(at=datetime.now(timezone.utc).isoformat(), queuedNodes=3, pins="a" * 64,
                  queueSHA256=("b" if mode == "drift" else "c") * 64, runningNodes=0,
                  claimedLeases=0, openBuilds=0, pendingAdmissions=0, pendingPromotions=0))
    check(a[:2] == ["scale", "deployment/runtime-controller"])
    meta = doc["metadata"]
    old = doc["spec"]["replicas"]
    n = 1 - old
    check(a[2:] == ["--replicas=" + str(n), "--current-replicas=" + str(old),
                    "--resource-version=" + meta["resourceVersion"]])
    with (base / ("scaled-" + str(n))).open("x") as stream:
        json.dump(a, stream)
    doc["spec"]["replicas"] = n
    meta["generation"] += 1
    meta["resourceVersion"] = str(int(meta["resourceVersion"]) + 1)
    doc["status"]["observedGeneration"] = meta["generation"]
    for key in ("replicas", "availableReplicas", "readyReplicas", "updatedReplicas"):
        doc["status"][key] = n
    path.write_text(json.dumps(doc))
    sys.exit(0)

if a[0] == "--kubeconfig":
    verify(Path(a[1]))
    check(a[2:4] == ["--context", "k3d-kodex"] and a[4] in ("--request-timeout=12s", "--request-timeout=15s"))
    a = a[5:]
    if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
        sys.stdout.buffer.write(config.read_bytes())
        sys.exit(0)
    state = base / "live"
    live = json.loads(state.read_bytes())
    if a[:2] == ["get", "namespace"]:
        emit(live["namespace/" + a[2]])
    if a[:2] == ["-n", "kodex-system"]:
        a = a[2:]
    if a[0] == "get":
        check(a[2:] == ["-o", "json"])
        if mode == "deny":
            denied()
        emit(live[a[1]])
    check(a[0] == "patch" and a[1] == "deployment.apps/control-plane")
    check(a[2:4] == ["--type=json", "--patch"] and a[5:7] == ["-o", "json"])
    doc = live[a[1]]
    meta = doc["metadata"]
    change = json.loads(a[4])
    check(change == [dict(op="test", path="/metadata/" + key, value=meta[key])
                     for key in ("uid", "resourceVersion", "generation")]
          + [dict(op="add", path="/spec/minReadySeconds", value=10)])
    doc["spec"]["minReadySeconds"] = 10
    meta["generation"] += 1
    meta["resourceVersion"] = str(int(meta["resourceVersion"]) + 1)
    doc["status"]["observedGeneration"] = meta["generation"]
    if a[7:] == ["--dry-run=server"]:
        if mode == "drift":
            doc["spec"]["replicas"] = 2
            (base / "drift").touch()
        emit(doc)
    check(not a[7:])
    with (base / "effect").open("x") as output:
        json.dump(change, output)
    state.write_text(json.dumps(live))
    if mode == "lost":
        denied()
    emit(doc)
check(False)
'''



# Карточка использует проверенные владельцем метаданные. При повреждении привязки
# к образу или структуры запрещено строить список по декларации рецепта.
INVENTORY = """
import { verifiedImageInventoryAvailable as check, verifiedImageTools as commands } from '/src/verified.ts';
import { verifiedInventoryFixture } from '/src/fixture.ts';
const inventory = verifiedInventoryFixture();
const tools = inventory.platforms[0].tools;
Object.assign(tools.at(-1), {status:'MISSING',version:'',path:'',sha256:''});
Object.assign(tools.at(-2), {status:'PROBE_FAILED',version:''});
const artifact = {manifestDigest: inventory.imageDigest, provenanceSha256: inventory.provenanceSha256,
                  verifiedToolInventory: inventory};
const result = {digest: artifact.manifestDigest, tools, accepted: check(artifact), commands: commands(artifact),
                unavailable: check(undefined), changed: check({...artifact, manifestDigest:'sha256:'+'1'.repeat(64)})};
const invalid = structuredClone(artifact);
invalid.verifiedToolInventory.platforms[0].tools.shift();
console.log(JSON.stringify({...result, invalid:check(invalid)}));
"""


# Для опубликованной ведомости воспроизводим положительные ответы. В режиме
# native исполняем переданные скрипты и наблюдатель в одноразовом rootfs.
DIAGNOSTIC = r'''#!/usr/bin/python3 -IS
import hashlib, json, os, shutil, subprocess, sys
from pathlib import Path
base = Path(__file__).parent
mode = (base / "mode").read_text()
a = sys.argv[1:]
pod = "kodex-buildkit-fixture"
remote = "/tmp/inventory-probe-runner.Fixture"
binary = Path("/home/s/.local/state/kodex-dev/observer")
if a[:4] != ["--context", "k3d-kodex", "-n", "kodex-system"]:
    sys.exit(2)
a = a[4:]
prefix = ["exec", pod, "-c", "buildkitd", "--"]
if mode == "deny":
    (base / "denied").touch()
    sys.exit(1)
if a == prefix + ["mktemp", "/tmp/inventory-probe-runner.XXXXXX"]:
    print(remote)
elif a == ["cp", str(binary), pod + ":" + remote, "-c", "buildkitd"]:
    if mode == "native":
        shutil.copyfile(binary, remote)
    (base / "copied").write_text(hashlib.sha256(binary.read_bytes()).hexdigest())
elif a == prefix + ["sha256sum", remote]:
    pin = hashlib.sha256(Path(remote).read_bytes()).hexdigest() if mode == "native" else (base / "copied").read_text()
    print(("0" * 64 if mode == "changed" else pin) + "  " + remote)
elif a == prefix + ["rm", "-f", remote]:
    if mode == "native":
        Path(remote).unlink()
    (base / "removed").touch()
elif a == ["exec", "-i", pod, "-c", "buildkitd", "--", "/bin/sh", "-s", "--", "sha256:" + "a" * 64, remote]:
    script = sys.stdin.read()
    fields = ("name", "status", "required", "path", "version", "sha256")
    projection = ",".join(key + ":t." + key for key in fields)
    if ("RUN --network=none" not in script or "--opt platform=linux/amd64" not in script or
        "image-tool-inventory" not in script or "JSON.stringify({" + projection + "})" not in script):
        sys.exit(2)
    (base / "received").write_text(a[-2])
    if mode == "native":
        env=dict(os.environ,KODEX_BUILDKIT_READINESS_FRONTEND_SHA256="f"*64)
        sys.exit(subprocess.run(a[6:],input=script.encode(),env=env,timeout=22).returncode)
    print("nativeObserverExit=0")
    for item in json.loads((base / "observations").read_bytes()):
        print(json.dumps({key:item[key] for key in fields}))
else:
    sys.exit(2)
'''


BUILDCTL = r'''#!/usr/bin/python3 -IS
import os, shutil, subprocess, sys
from pathlib import Path
args = sys.argv[1:]
work = Path(args[args.index("--local")+1].removeprefix("context="))
assert work.parent == Path("/tmp") and args[-1] == "type=local,dest=" + str(work/"result")
assert os.getenv("DOCKER_CONFIG") == "/var/run/secrets/kodex/buildkit/tls"
assert args[args.index("--tlsservername")+1] == "kodex-buildkit.kodex-system.svc.cluster.local"
dockerfile = (work/"Dockerfile").read_text().splitlines()
assert dockerfile[0].endswith("/dockerfile@sha256:" + "f"*64)
assert dockerfile[1].endswith("/agent-runner@sha256:" + "a"*64 + " AS rootfs")
assert "RUN --network=none --mount=type=bind,from=rootfs,source=/,target=/image,readonly /bin/sh /tmp/probe.sh" in dockerfile
for name in ("probe-runner","probe.sh"):
    target = Path("/tmp") / name
    shutil.copyfile(work/name, target)
    target.chmod(0o555)
subprocess.run(["/bin/sh","/tmp/probe.sh"],check=True,timeout=18)
(work/"result").mkdir()
shutil.copyfile("/tmp/result.txt", work/"result/result.txt")
'''


def uid(n):
    return f"10000000-0000-4000-8000-{n:012d}"


def deployment(n, name):
    return dict(apiVersion="apps/v1", kind="Deployment",
                metadata=dict(uid=uid(n), namespace="kodex-system", generation=12, resourceVersion="51", name=name),
                spec=dict(replicas=3, selector=dict(matchLabels={"app.kubernetes.io/name": name}),
                          strategy=dict(type="RollingUpdate", rollingUpdate=dict(maxUnavailable=0, maxSurge=1)),
                          minReadySeconds=4 if name == "control-plane" else 15, template={"name": name}),
                status=dict(readyReplicas=3, availableReplicas=3, updatedReplicas=3, replicas=3, observedGeneration=12))


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class RuntimeEquivalence(ObservationSandbox, unittest.TestCase):
    def test_inventory(self):
        app = runtime.wizard.ROOT / "services/staff/control-center"
        source = app / "src"
        mounts = ["--uid", "0", "--gid", "0", "--ro-bind", "/usr/bin/bash", "/image/usr/bin/bash",
                  "--ro-bind", source / "shared/lib/verified-image-tools.ts", "/src/verified.ts",
                  "--ro-bind", source / "test-utils/image-inventory-fixture.ts", "/src/fixture.ts"]
        for name in ("node_modules", "package.json", "src", "tsconfig.json", "tsconfig.app.json",
                     "tsconfig.node.json", "tsconfig.e2e.json", "vite.config.ts"):
            mounts.extend(("--ro-bind", app / name, Path("/app") / name))
        for name in "sha256sum cut mktemp cp cat timeout head od tr setpriv grep wc rm".split():
            mounts.extend(("--ro-bind", shutil.which(name), BASE / name))
        env = {k: os.environ[k] for k in ("PATH","HOME","GOCACHE","GOPATH","GOMODCACHE","TMPDIR") if k in os.environ}
        env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off",
                   CGO_ENABLED="0", GOMAXPROCS="1", GOMEMLIMIT="620MiB")
        with tempfile.TemporaryDirectory() as tmp:
            observer = Path(tmp, "observer")
            subprocess.run(["go","build","-mod=readonly","-buildvcs=false","-p=1","-o",observer,"./cmd/agent-runner"],
                           cwd=runtime.wizard.ROOT/"services/jobs/agent-runner", env=env, timeout=300, check=True)
            mounts.extend(("--ro-bind", observer, "/src/observer"))
            self.sandbox(__file__, "inventory", DIAGNOSTIC, mounts,
                         extra_files=("diagnostics/image-inventory-probe.sh",), timeout=95)

    def inventory(self):
        # Представление наблюдений для карточки и выбора команд. Статус владельца задаёт макет.
        result = json.loads(self.cli(["node", "--input-type=module", "-"], data=INVENTORY.encode()))
        self.assertTrue(result["accepted"])
        self.assertFalse(result["unavailable"] or result["changed"] or result["invalid"])
        self.assertEqual(len(result["tools"]), 51)
        (BASE / "observations").write_text(json.dumps(result["tools"]))
        binary = Path("/home/s/.local/state/kodex-dev/observer")
        binary.parent.mkdir(parents=True)
        binary.write_bytes(b"synthetic-non-executable-content")
        binary.chmod(0o500)
        args = ["/bin/bash", "/src/tools/diagnostics/image-inventory-probe.sh", CONTEXT, "kodex-buildkit-fixture",
                result["digest"], binary]
        self.mode("normal")
        rows = self.cli(args).splitlines()
        self.assertEqual(rows[0], "nativeObserverExit=0")
        observations = [json.loads(row) for row in rows[1:]]
        self.assertEqual(observations, result["tools"])
        projected = [dict(name=Path(item["path"]).name, version=item["version"]) for item in observations
                     if item["status"] == "VERIFIED"]
        self.assertEqual(projected, result["commands"])
        self.assertEqual(len(projected), 49)
        self.assertEqual((BASE / "received").read_text(), result["digest"])
        self.assertTrue((BASE / "removed").exists())
        (BASE / "received").unlink()
        (BASE / "removed").unlink()
        self.mode("changed")
        self.cli(args, ok=False)
        self.assertFalse((BASE / "received").exists())
        self.assertTrue((BASE / "removed").exists())
        self.mode("deny")
        self.cli(args, ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.assertFalse((BASE / "received").exists())
        self.mode("native")
        self.assertEqual(os.geteuid(), 0)
        binary.unlink()
        shutil.copy("/src/observer", binary)
        (BASE / "buildctl").write_text(BUILDCTL)
        (BASE / "buildctl").chmod(0o700)
        rows = self.cli(args).splitlines()
        self.assertFalse(Path("/tmp/inventory-probe-runner.Fixture").exists())
        self.assertEqual(rows[0], "nativeObserverExit=0")
        self.assertRegex(rows[-1], r"^npmDiagnostic exit=[0-9]+ ")
        manifest = json.loads(Path("/tmp/kodex-tool-inventory.json").read_bytes())
        tools = manifest["tools"]
        self.assertEqual(manifest["platform"], "linux/amd64")
        self.assertEqual([json.loads(row) for row in rows[1:-1]], tools)
        self.assertEqual(len(tools), 51)
        # У namespace нет UID 10001, поэтому даже существующий bash не получает VERIFIED.
        self.assertEqual([item["name"] for item in tools if item["status"] != "MISSING"], ["bash"])
        self.assertEqual(tools[0]["status"], "PROBE_FAILED")
        self.assertEqual(tools[0]["sha256"], hashlib.sha256(Path("/image/usr/bin/bash").read_bytes()).hexdigest())
        # В API моделируем только привязку ведомости владельцем. Для карточки берём
        # исходный файл наблюдателя, для сравнения — независимый публичный вывод CLI.
        env = dict(PATH=str(BASE), HOME="/tmp", LANG="C.UTF-8", KODEX_DEV_CACHE_DIR="/tmp/vite",
                   KODEX_TEST_INVENTORY_PAIR=json.dumps(tools), NO_COLOR="1", RAYON_NUM_THREADS="1")
        rendered = subprocess.run(["node","node_modules/vitest/vitest.mjs","run","--maxWorkers=1","--no-cache",
                                   "--configLoader","runner","src/features/role-images/RoleImageEditor.test.ts",
                                   "-t","наблюдения платформы"], cwd="/app", env=env,
                                  stdin=subprocess.DEVNULL, capture_output=True, timeout=55)
        self.safe((rendered.stdout+rendered.stderr).decode())
        self.assertEqual(rendered.returncode, 0, rendered.stderr.decode()[:800])
        line, = [row for row in rendered.stdout.decode().splitlines() if row.startswith("INVENTORY_PAIR ")]
        self.assertEqual(json.loads(line.removeprefix("INVENTORY_PAIR ")), [
            [item["name"],item["status"],item["sha256"]] for item in map(json.loads,rows[1:-1])])

    def test_queue(self):
        self.sandbox(__file__, "queue", CLIENT, release_files=("role-image-builder-writer-capability.json",),
                     extra_files=("dev/queued-runtime-source-update.sql",))

    def queue(self):
        self.init_release()
        self.actions = runtime.ACTIONS
        os.umask(0o077)
        # В изолированной временной ФС создаётся только синтетический Git без доступа к репозиторию оператора.
        hot = Path("/home/s/worktrees/fixture/hot")
        source = hot.with_name("source")
        hot.mkdir(mode=0o700, parents=True)
        branch = "kodex-agent/issue-1797-full21-v7"

        def git(*args):
            return self.cli(["git", "-C", hot, *args]).strip()

        git("init", "-q", "-b", branch)
        git("config", "user.name", "Fixture")
        git("config", "user.email", "fixture@example.invalid")
        git("remote", "add", "origin", "https://github.com/codex-k8s/kodex.git")
        for name in ("services/internal/runtime-controller/internal/app/runtime.go",
                     "services/internal/control-plane/internal/repository/postgres/platform/sql/runtime_files_capture_entries.sql"):
            file = hot / name
            file.parent.mkdir(parents=True)
            file.write_text("package app\n" if file.suffix == ".go" else "SELECT 1;\n")
        git("add", ".")
        git("commit", "-qm", "Первая ревизия")
        previous = git("rev-parse", "HEAD")
        git("worktree", "add", "-qb", "candidate", str(source), previous)
        (source / file.relative_to(hot)).write_text("SELECT 2;\n")
        self.cli(["git", "-C", source, "commit", "-qam", "Вторая ревизия"])
        target = self.cli(["git", "-C", source, "rev-parse", "HEAD"]).strip()
        binary = BASE / "binary"
        binary.write_bytes(b"fixture-reference")
        labels = {"kodex.dev/environment": "staging", "kodex.dev/local-profile": "hot-reload",
                  "app.kubernetes.io/part-of": "kodex", "kodex.dev/security-profile": "trusted-cluster"}
        initial = deployment(9, "runtime-controller")
        initial["spec"].update(replicas=1, template=dict(metadata=dict(labels=labels,
                               annotations={"kodex.dev/source-root": str(hot)})))
        initial["metadata"]["labels"] = labels
        initial["status"].update(replicas=1, availableReplicas=1, readyReplicas=1, updatedReplicas=1)
        controller = BASE / "controller"
        controller.write_text(json.dumps(initial))
        resources = {"namespace/" + name: dict(apiVersion="v1", kind="Namespace",
                                               metadata=dict(name=name, uid=uid(n), labels=labels))
                     for n, name in enumerate(("kube-system", "kodex-system"), 1)}
        (BASE / "live").write_text(json.dumps(resources))
        command = ["node", runtime.QUEUED, source, hot, previous, target, binary]
        self.mode("normal")
        plan = json.loads(self.cli(command + ["--inspect"]))
        self.assertEqual(plan["queueSHA256"], "c" * 64)
        self.assertEqual(plan["queuedNodes"], 3)
        proof = BASE / "proof"
        reviewed = command + ["--reviewed-plan-sha256", plan["planSHA256"], proof]
        self.mode("drift")
        self.cli(reviewed, ok=False)
        self.assertFalse(proof.exists())
        self.assertFalse(list(BASE.glob("scaled-*")))
        self.mode("normal")
        self.assertEqual(json.loads(self.cli(reviewed))["status"], "PASS")
        self.assertEqual(git("rev-parse", "HEAD"), target)
        expected = json.loads(self.cli(command + ["--readback"]))
        self.assertEqual(expected["status"], "OBSERVED")
        effects = {path.name: path.read_bytes() for path in BASE.glob("scaled-*")}
        self.assertEqual(set(effects), {"scaled-0", "scaled-1"})
        updated = controller.read_bytes()
        for name in effects:
            (BASE / name).unlink()
        controller.write_text(json.dumps(initial))
        git("branch", "-m", "verified")
        git("switch", "-qc", branch, previous)
        self.mode("deny")
        self.cli(command + ["--inspect"], ok=False)
        self.assertTrue((BASE / "denied").exists())

        def inspect():
            self.fill("Операция", runtime.STEPS["queue"])
            for name, value in (("Личный каталог (0700)", self.directory), ("Рабочая копия стенда", hot),
                                ("Новая рабочая копия", source), ("Исходный SHA", previous),
                                ("Целевой SHA", target), ("Эталонный ELF", binary)):
                self.fill(name, value)
            self.mode("deny")
            self.safe(self.operation("review"))
            self.assertTrue((BASE / "denied").exists())
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.mode("normal")
            review = self.operation("review")
            for key in ("clusterUID", "namespaceUID", "uid", "queueSHA256", "previous", "target", "planSHA256", "servingELF"):
                self.assertIn(plan[key], review)
            self.operation("apply", "cancel")
            self.mode("drift")
            self.safe(self.operation("apply", "ok"))
            self.assertEqual(git("rev-parse", "HEAD"), previous)
            self.assertFalse(list(BASE.glob("scaled-*")))
            self.mode("normal")
            self.assertEqual(self.operation("review"), review)
            result = self.operation("apply", "ok")
            self.assertIn(expected["target"], result)
            self.assertIn(expected["uid"], result)
            self.assertEqual(git("rev-parse", "HEAD"), target)
            self.assertEqual(controller.read_bytes(), updated)
            self.assertEqual({p.name: p.read_bytes() for p in BASE.glob("scaled-*")}, effects)
            saved, = self.directory.glob("*.proof.json")
            self.assertEqual(json.loads(saved.read_bytes()), json.loads(proof.read_bytes()))
            self.assertIn("подтвердил завершение", self.operation("readback"))

        self.open_tool("Контроллер и очередь…", CONTEXT, CONFIG, inspect, tab="Выпуск")
        self.assertFalse((BASE / "unexpected").exists())

    def test_availability(self):
        self.sandbox(__file__, "availability", CLIENT)

    def prepare(self):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        self.assertEqual(Path(shutil.which("kubectl")), BASE / "kubectl")
        self.directory = BASE / "receipts"
        self.directory.mkdir(mode=0o700)

    def availability(self):
        live = BASE / "live"
        effect = BASE / "effect"
        initial = {"deployment.apps/" + name: deployment(n, name) for n, name in enumerate(monitor.COMPONENTS, 5)}
        initial["configmap/kodex-installation-profile"] = dict(apiVersion="v1", kind="ConfigMap", metadata=dict(
            name="kodex-installation-profile", namespace="kodex-system", uid=uid(3)))
        for n, name in enumerate(("kube-system", "kodex-system"), 1):
            initial["namespace/" + name] = dict(apiVersion="v1", kind="Namespace", metadata=dict(name=name, uid=uid(n)))
        live.write_text(json.dumps(initial))
        folder = BASE / "worker"
        folder.mkdir(mode=0o700)
        self.mode("normal")
        with monitor.wizard.sealed_connection(dict(context=CONTEXT, kubeconfig=str(CONFIG))) as (pinned, binding):
            state = monitor.rollout.State(CONTEXT, pinned["kubeconfig"])
            plan = monitor.snapshot(state, binding)
            expected = monitor.preview(plan)
            intervals = worker.intervals(plan)
            self.assertEqual(intervals, [15, 4, 15, 15, 15])
            item = dict(expired=False, step="REQUESTED", operation="a" * 64, verified=0, checking=False,
                        version=7, plan=expected.digest, intervals=intervals)

            def transition(statement, **fields):
                self.assertEqual(statement, worker.TRANSITION)
                self.assertEqual(fields["version"], item["version"])
                return dict(changed=True)

            # Состояние очереди задаёт модель. Проверки, патч и повторное чтение выполняет сам обработчик.
            self.mode("lost")
            worker.process(state, binding, folder, transition, item)
            self.assertEqual(item["step"], "SUCCEEDED")
            self.assertEqual(item["verified"], 1)
            self.assertTrue((BASE / "denied").exists())
            observed = json.loads(live.read_bytes())
            mutation = effect.read_bytes()
            effect.unlink()
            live.write_text(json.dumps(initial))
            self.mode("deny")
            with self.assertRaises(monitor.rollout.Rejected):
                monitor.snapshot(state, binding)
            self.assertTrue((BASE / "denied").exists())
        self.in_desktop(lambda root, tabs, pages: self.drive(root, tabs, pages, expected.summary))
        self.assertTrue((BASE / "denied").exists())
        self.assertEqual(effect.read_bytes(), mutation)
        self.assertEqual(json.loads(live.read_bytes()), observed)
        self.assertFalse((BASE / "unexpected").exists())

    def drive(self, root, tabs, pages, summary):
        from tkinter import ttk
        fields = {w.grid_info()["row"]: w for w in pages["Установка"].winfo_children() if isinstance(w, ttk.Entry)}
        for row, value in ((0, self.directory), (3, CONTEXT), (4, CONFIG)):
            fields[row].delete(0, "end")
            fields[row].insert(0, str(value))
        self.actions = monitor.ACTIONS
        self.frame = pages["Доступность"]
        tabs.select(self.frame)
        root.update()
        inspect = self.button("availability-plan")
        apply = self.button("availability-apply")

        def perform(button, decision=None):
            self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)))
            with patch("tkinter.messagebox.askokcancel", return_value=decision) as prompt:
                button.invoke()
                if decision is not None:
                    self.assertEqual(prompt.call_args.kwargs["default"], "cancel")
                    self.assertIn(summary, prompt.call_args.args[1])
                else:
                    prompt.assert_not_called()
            deadline = time.monotonic() + 15
            while inspect.instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                root.update()
                time.sleep(.01)
            labels = [str(w.cget("text")) for w in descendants(root)
                      if isinstance(w, ttk.Label) and w.cget("textvariable")]
            text = "\n".join(labels)
            self.safe(text)
            return text

        self.mode("deny")
        self.assertNotIn(summary, perform(inspect))
        self.assertTrue((BASE / "denied").exists())
        self.assertTrue(apply.instate(("disabled",)))
        self.mode("normal")
        self.assertIn(summary, perform(inspect))
        perform(apply, False)
        self.assertFalse((BASE / "effect").exists())
        self.mode("drift")
        perform(apply, True)
        self.assertTrue((BASE / "drift").exists())
        self.assertFalse((BASE / "effect").exists())
        self.assertTrue(apply.instate(("disabled",)))
        self.mode("lost")
        self.assertIn(summary, perform(inspect))
        self.assertIn("Все службы готовы", perform(apply, True))
        self.assertTrue(apply.instate(("disabled",)))
        self.assertIn("Все службы готовы", perform(inspect))


if __name__ == "__main__":
    case = RuntimeEquivalence()
    case.prepare()
    if sys.argv[1] == "availability":
        case.availability()
    elif sys.argv[1] == "inventory":
        case.inventory()
    else:
        case.queue()
    print("PASS")
