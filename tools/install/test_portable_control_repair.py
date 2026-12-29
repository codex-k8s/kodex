"""Синтетическое продолжение ART050 в изоляции теста настольного мастера."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

import portable_maintenance as panel
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT
from test_portable_trust_equivalence import uid, write

PROFILE = "personal-integrations-backup"
PHASE = "plan-artifact-grant-catalog"
CONNECTION = "k3d-synthetic"
STAGE = """
import { routineMigrationAPIFixture } from './tools/release/fixtures/routine-migration-api-synthetic.mjs';
import { prepareArtifactCatalogPrerequisites } from './tools/release/fixtures/artifact-catalog-authority-synthetic.mjs';
// Все каталоги существуют только в одноразовом tmpfs этого запуска Bubblewrap.
const t = {after() {}};
const f = await routineMigrationAPIFixture(t,{profile:'personal-integrations-backup',stagedArtifactCatalog:true,
  isolatedStage:true,prepareStagedArtifactCatalog:context=>prepareArtifactCatalogPrerequisites(t,context)});
console.log(f.directory);
"""
FILES = ("fixtures/authority107-key-delivery-targets.yaml", "fixtures/authority-policy-revision107.json",
         "fixtures/authority-policy-revision110.json",
         "fixtures/routine-migration-kubectl.cjs", "fixtures/routine-migration-api-synthetic.mjs",
         "fixtures/catalog-authority-baseline-synthetic.mjs", "fixtures/component-cohort-synthetic.mjs",
         "fixtures/personal-integrations-staged-inputs-synthetic.mjs", "fixtures/telegram-introduction-synthetic.mjs",
         "fixtures/artifact-catalog-authority-synthetic.mjs", "fixtures/artifact-catalog-prerequisites-synthetic.mjs",
         "fixtures/issuer-migration-synthetic.mjs", "portable-component-migration-drain.sql",
         "artifact-retention-issuer-login-precondition.sql", "artifact-retention-issuer-login-readback.sql",
         "artifact-retention-issuer-migration-active-rotation.sql", "managed-kubernetes-catalog.sql",
         "catalog-authority-baseline-readback.sql",
         *(f"personal-integrations{mode}-migration-{key}.sql" for mode in ("", "-backup")
           for key in ("precondition", "postcondition", "recovery")))

# Только для этой пары держим модель в памяти, чтобы каждой из сотен проверок
# не приходилось заново загружать синтетический реестр и исходную историю.
# Сокет доступен единственному клиенту внутри приватного tmpfs Bubblewrap.
MODEL = """
import { createServer } from 'node:net';
import { existsSync, readFileSync, writeFileSync, unlinkSync } from 'node:fs';
import transport from './tools/release/fixtures/routine-migration-kubectl.cjs';
import { artifactCatalogPrerequisiteTransport } from './tools/release/fixtures/artifact-catalog-prerequisites-synthetic.mjs';
const stage = process.argv[1], initial = readFileSync(stage+'/state.json');
let state = JSON.parse(initial);
const prerequisite = (a,b) => artifactCatalogPrerequisiteTransport(state.artifactPrerequisites,a,b);
const server = createServer({allowHalfOpen:true}, client => {
  let payload = '';
  client.setEncoding('utf8');
  client.on('data', part => {payload += part;});
  client.on('end', () => {
    try {
      const {args,input} = JSON.parse(payload);
      if(existsSync(stage+'/restart')){
        unlinkSync(stage+'/restart');
        state = JSON.parse(initial);
        state.artifactLostACK = true;
      }
      const result = transport.run(state,args,input,prerequisite);
      const creates = state.calls.filter(c=>c.args.includes('create'));
      writeFileSync(stage+'/observed',JSON.stringify({effects:state.effects,writes:state.artifactPrerequisites.writes,
        created:creates.filter(c=>!c.args.includes('--dry-run=server')).length,dry:creates.filter(c=>c.args.includes('--dry-run=server')).length,
        jobUID:state.artifactJob?.metadata.uid,backup:state.apps['backup-controller'].spec.replicas,
        api:state.apps['control-api-gateway'].spec.replicas}),{mode:0o600});
      client.end(result?.lost?'LOST':'OK'+result);
    } catch {
      writeFileSync('/fixture/unexpected','fixture rejected operation');
      client.end('ERROR');
    }
  });
});
server.listen(stage+'/model',()=>console.log('READY'));
"""

# Проверяем снимок до передачи аргументов в действующую модель Kubernetes.
# В файле плана остаётся первоначальное имя подключения.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, socket, sys
from pathlib import Path
root = Path(__file__).parent
stage = Path((root / "stage").read_text())
original = stage / "explicit config"
args = sys.argv[1:]
def check(ok):
    if not ok:
        (root / "unexpected").touch()
        sys.exit(2)

if args[0] == "--kubeconfig":
    actual = Path(args[1])
    args = args[2:]
else:
    actual = Path(os.environ["KUBECONFIG"])
check(actual.read_bytes() == original.read_bytes() and actual.stat().st_mode & 0o777 == 0o600)
check(args[:2] == ["--context", "k3d-synthetic"])
command = args[3:] if args[2].startswith("--request-timeout=") else args[2:]
if command == ["config","view","--minify","--flatten","--raw","-o","json"]:
    sys.stdout.buffer.write(original.read_bytes())
    sys.exit(0)
check((actual == original) == (root / "direct").exists())
with socket.socket(socket.AF_UNIX) as peer:
    peer.settimeout(8)
    peer.connect(str(stage / "model"))
    body = sys.stdin.read() if "exec" in command or "create" in command else ""
    peer.sendall(json.dumps({"args":["--kubeconfig", str(original), *args], "input":body}).encode())
    peer.shutdown(socket.SHUT_WR)
    reply = peer.makefile("rb").read()
if not reply.startswith(b"OK"):
    sys.exit(9)
if command == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
    metadata = json.loads(reply[2:])["metadata"]
    print(json.dumps({"kind":"Namespace","metadata":dict(metadata, name="kube-system")}))
else:
    sys.stdout.buffer.write(reply[2:])
'''


def isolated(test, script, release_files, *, historical):
    # Обрабатываем только версионируемые манифесты и SQL из публичных исходников.
    with tempfile.TemporaryDirectory() as private:
        paths = ["deploy/k8s", "services/internal/control-plane/cmd/cli/migrations",
                 "services/internal/internal-rpc-authority/cmd/cli/migrations",
                 "services/internal/internal-rpc-authority/cmd/cli/sql"]
        root = panel.wizard.ROOT
        names = subprocess.check_output(["git", "ls-files", "-z", "--", *paths], cwd=root, timeout=15)
        for name in names.decode().split("\0")[:-1]:
            if historical and name.startswith(paths[1] + "/") and Path(name).name[:14] > "20261121000200":
                continue
            path = root / name
            test.assertTrue(path.is_file() and path.resolve() == path)
            out = Path(private) / name
            out.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(path, out)
            out.chmod(0o644)
        for path in Path(private).rglob("*"):
            if path.is_dir():
                path.chmod(0o755)
        mounts = ["--symlink", sys.executable, BASE / "python3"]
        for key in ("deploy", "services"):
            mounts += ["--ro-bind", Path(private) / key, Path("/src") / key]
        for key in ("yq", "kustomize"):
            mounts += ["--ro-bind", shutil.which(key), BASE / key]
        mask = os.umask(0o022)
        try:
            test.sandbox(script, "catalog-050" if historical else "catalog-current", CLIENT, mounts,
                         release_files=(*release_files, *FILES), extra_files=("install/secret-projections.json",), timeout=240)
        finally:
            os.umask(mask)


def prepare(test, case):
    for folder in (Path("."), Path("infra"), Path("infra/public-ingress")):
        folder.chmod(0o755)
    test.init_release()
    test.cli(["git", "config", "remote.origin.url", "https://github.com/codex-k8s/kodex.git"])
    test.cli(["git", "add", "deploy", "services"])
    test.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
              "commit", "-qm", "Макет миграции ART050"])
    test.case = case
    test.tool, test.profile, test.phase = "migration", PROFILE, PHASE
    test.directory = BASE / "desktop"
    test.directory.mkdir(mode=0o700)
    stage = Path(test.cli(["node", "--input-type=module", "-e", STAGE], timeout=55).strip())
    (BASE / "stage").write_text(str(stage))
    os.symlink(stage / "bin/docker", BASE / "docker")
    test.inputs = {"plan": stage / "migration.json", "evidence": stage / "migration.jsonl"}
    config = stage / "explicit config"
    config.write_text(CONFIG.read_text().replace(CONTEXT, CONNECTION))
    return config


def exercise(test, case):
    config = prepare(test, case)
    with subprocess.Popen(["node", "--input-type=module", "-e", MODEL, config.parent], stdout=subprocess.PIPE) as model:
        try:
            test.assertEqual(model.stdout.readline(), b"READY\n")
            test.open_tool("Миграции и остановка служб…", CONNECTION, config,
                           lambda: verify(test, config), "Выпуск")
        finally:
            model.terminate()


def verify(test, config):
    test.choose()
    plan, journal = test.inputs.values()
    direct = ["node", "tools/release/control-plane-migration.mjs", PHASE, "--context", CONNECTION,
              "--profile", PROFILE, "--plan", plan, "--evidence", journal, "--kubeconfig", config]
    before = journal.read_bytes()
    migration = plan.read_bytes()
    (BASE / "direct").touch()
    if test.case == "catalog-current":
        error = json.loads(test.cli(direct, ok=False, timeout=60))
        test.assertEqual(error, {"status": "FAIL", "code": "MIGRATION_NOT_SOURCE_HEAD"})
        (BASE / "direct").unlink()
        test.assertIn(uid(1), test.invoke("review"))
        test.assertIn("План не подтверждён", test.invoke("apply", True))
        state = json.loads((config.parent / "observed").read_bytes())
        test.assertEqual((state["created"], state["dry"], state["effects"]), (0, 0, []))
        test.assertEqual(before, journal.read_bytes())
        return
    proposal = json.loads(test.cli(direct, timeout=60))
    (BASE / "direct").unlink()
    test.assertEqual(proposal["status"], "PLAN_ONLY")
    test.assertEqual(proposal["jobName"], "control-plane-migrate-20261121000100")
    test.assertIn(uid(1), test.invoke("review"))
    test.assertEqual(test.invoke("apply", True), "SHA-256 исправления · " + proposal["planSHA256"])
    test.assertEqual(before, journal.read_bytes())

    digest = proposal["planSHA256"]
    test.phase = "apply-artifact-grant-catalog"
    test.choose()
    test.fill("SHA-256 исправления", digest)
    test.assertIn(digest, test.invoke("review"))
    test.invoke("apply", False)

    def observed():
        return json.loads((config.parent / "observed").read_bytes())

    writes = observed()["writes"]
    test.assertEqual(observed()["dry"], 2)
    test.assertEqual(observed()["created"], 0)
    test.assertEqual(observed()["effects"], [])
    argv = [*direct[:2], test.phase, *direct[3:], "--artifact-grant-catalog-plan-sha", digest,
            "--confirm", "APPLY-STAGING-CP-MIGRATION"]
    (BASE / "direct").touch()
    recovery = "--artifact-grant-catalog-recovery-sha"
    refused = {"status": "FAIL", "code": "PERSONAL_ARTIFACT_GRANT_CATALOG_RECOVERY_REJECTED"}
    # Даже с верным SHA восстановление без намерения не имеет права создать Job.
    test.assertEqual(json.loads(test.cli([*argv, recovery, hashlib.sha256(before).hexdigest()], ok=False)), refused)
    test.assertEqual(journal.read_bytes(), before)
    test.assertEqual(observed()["created"], 0)
    outcome = json.loads(test.cli(argv, timeout=100))
    (BASE / "direct").unlink()
    test.assertEqual(outcome["status"], "ARTIFACT_GRANT_CATALOG_APPLIED")
    test.assertEqual(outcome["planSHA256"], digest)
    test.assertEqual(outcome["jobUID"], observed()["jobUID"])
    test.assertEqual(outcome["schemaVersion"], 20261121000100)
    test.assertEqual(observed()["created"], 1)
    test.assertEqual(observed()["effects"], ["artifact-grant-catalog"])
    recorded = [json.loads(row) for row in journal.read_bytes()[len(before):].splitlines()]
    # Второй запуск начинает с тех же синтетических данных. Клиент мастера
    # теряет ответ на создание Job после записи в модели Kubernetes.
    (config.parent / "restart").touch()
    journal.write_bytes(before)
    test.assertIn(digest, test.invoke("review"))
    test.assertIn("Повтор этой попытки заблокирован", test.invoke("apply", True))
    test.assertEqual(observed()["created"], 1)
    test.assertEqual(observed()["effects"], ["artifact-grant-catalog"])
    lost = journal.read_bytes()
    test.assertTrue(lost.startswith(before))
    test.assertEqual(json.loads(lost.splitlines()[-1])["type"], "PERSONAL_ARTIFACT_GRANT_CATALOG_CREATE_INTENT")
    (BASE / "direct").touch()
    test.assertEqual(json.loads(test.cli([*argv, recovery, hashlib.sha256(before).hexdigest()], ok=False)), refused)
    (BASE / "direct").unlink()
    test.assertEqual(journal.read_bytes(), lost)
    review = test.invoke("review")
    test.assertIn(digest, review)
    test.assertIn("Новое задание не создаётся", review)
    message = test.invoke("apply", True)
    test.assertIn(outcome["status"], message)
    test.assertIn(outcome["jobUID"], message)
    test.assertIn(str(outcome["schemaVersion"]), message)
    test.assertEqual(observed()["created"], 1)
    test.assertEqual(observed()["effects"], ["artifact-grant-catalog"])

    actual = [json.loads(row) for row in journal.read_bytes()[len(before):].splitlines()]
    test.assertEqual([row["type"] for row in actual[-3:]], ["PERSONAL_ARTIFACT_GRANT_CATALOG_" + phase
                                                        for phase in ("CREATE_INTENT", "CREATE_ACK", "APPLIED")])
    for event in actual + recorded:
        event.pop("at")
    test.assertEqual(actual, recorded)
    test.assertEqual(observed()["writes"], writes)
    test.assertEqual((observed()["backup"], observed()["api"]), (0, 0))
    test.assertEqual(plan.read_bytes(), migration)
    test.assertIn("подтвердил завершение", test.invoke("receipt"))
    test.assertIn(digest, test.invoke("review"))
    test.assertIn("Повторный запуск не выполнялся", test.invoke("apply", True))
    test.assertEqual(observed()["created"], 1)
    for path in test.directory.glob("*.json"):
        test.safe(path.read_text())
        test.assertEqual(path.stat().st_mode & 0o777, 0o600)
