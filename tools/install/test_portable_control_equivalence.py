"""Сверка шагов обслуживания через настоящий мастер и CLI без записи в инфраструктуру."""

from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import time
import unittest
from unittest.mock import patch

import portable_maintenance as panel
import test_portable_control_repair as catalog
import test_portable_control_plans as plans
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
from test_portable_trust_equivalence import SOURCE, stage_public_source, uid, write

MIGRATION = Path("services/internal/control-plane/cmd/cli/migrations/20260908000300_email_legacy_package_admission.sql")
FILES = "workflow-file-provenance-backup"
CASES = {
    "stop": ("backup-stop", FILES, "plan", ("target",)),
    "archive": ("archive", "—", "inspect", ("migration-plan", "migration-evidence", "restore-plan", "restore-evidence")),
    "worker": ("worker", "—", "plan", ()),
    "migration": ("migration", "legacy", "plan", ()),
    "inspect": ("migration", "legacy", "inspect", ("plan", "evidence")),
    "bounded": ("migration", "sentry-observability", "plan", ("base-render", "component-publication", "portable-target")),
    "backup": ("migration", "workspace-backup", "plan", ("base-render", "publication-plan", "publication-evidence")),
    "repair": ("migration", "personal-integrations-backup", "plan-artifact-grant-catalog", ("plan",)),
    "cancel": ("api-cancel", FILES, "plan", ("target", "closed-plan", "closed-evidence")),
}


POSTGRES = Path("deploy/k8s/base/platform-state/postgresql.yaml")
RELEASE_FILES = ("workflow-file-provenance-backup-migration.sql", "fixtures/backup-controller-maintenance-synthetic.mjs",
                 "fixtures/authority-catalog-synthetic.mjs", "fixtures/authority106-key-delivery-targets.yaml",
                 "fixtures/authority-policy-revision105.json", "fixtures/authority-policy-revision106.json")
# Существующая модель исполнителя задаёт состав потребителей и ожидаемые поля Pod.
# Зафиксированы только метаданные PostgreSQL, настоящего подключения и исполнения SQL нет.
BACKUP_STATE = """
import { backupMaintenanceFixture } from './tools/release/fixtures/backup-controller-maintenance-synthetic.mjs';
import { canonicalPostgresBackupSpec } from './tools/release/backup-postgres-boundary.mjs';
const f = backupMaintenanceFixture(), pg = canonicalPostgresBackupSpec(), name = 'kodex-postgresql';
const labels = {'app.kubernetes.io/name':name}, namespace = 'kodex-system';
const owner = {kind:'StatefulSet',uid:f.postgres.ownerUID,controller:true};
console.log(JSON.stringify({deployment:f.deployment,postgres:f.postgres,installation:f.observed.installation,
  target:f.target,namespaceUID:f.target.namespaceUID,rs:f.rs,pods:f.state.pods,extra:[],effects:0,
  backend:{systemIdentifier:'9007199254740993',databaseOID:'16384',database:'control_plane',port:'5432',
    serverAddress:null,serverPort:null},
  pgStatefulSet:{kind:'StatefulSet',metadata:{name,namespace,uid:owner.uid,labels},spec:{template:{spec:pg}}},
  pgPod:{kind:'Pod',metadata:{name:name+'-0',namespace,uid:f.postgres.uid,labels,ownerReferences:[owner]},
    spec:{...pg,volumes:[...pg.volumes,{name:'data',persistentVolumeClaim:{claimName:'data-kodex-postgresql-0'}}]}}}));
"""


CLOSED_API = """
import { fixture } from './tools/release/fixtures/authority-catalog-synthetic.mjs';
import { planComponentAPIMaintenance } from './tools/release/component-api-maintenance.mjs';
const {api,service,installation,profile:target} = fixture();
const [source,context,clusterUID] = process.argv.slice(1);
Object.assign(target,{context,clusterUID});
const observed = {context,clusterUID,namespaceUID:target.namespaceUID,installation,resources:{items:[]}};
const plan = planComponentAPIMaintenance(api,target,observed,source,'close',undefined,undefined,service);
api.spec = plan.afterSpec;
api.metadata.annotations = plan.afterAnnotations;
api.status = {observedGeneration:1,replicas:0,updatedReplicas:0,readyReplicas:0,availableReplicas:0};
console.log(JSON.stringify({deployment:api,service,installation,target,plan}));
"""


# Исторические планы и две цепочки квитанций связаны с той же установкой,
# что и нынешние Job, API и новый Pod PostgreSQL прежнего StatefulSet.
ARCHIVE = """
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { fixture, uid, metadata } from './tools/release/fixtures/authority-catalog-synthetic.mjs';
import { authorityOwnerPostgresObjects } from './tools/release/fixtures/authority-owner-postgres-synthetic.mjs';
import { syntheticMigrationBaseline, syntheticMigrationTerminal } from './tools/release/fixtures/migration-api-terminal-synthetic.mjs';
import { migrationOwnerDatabaseArgs } from './tools/release/migration-owner-database.mjs';
import { workflowFileProvenanceMigration } from './tools/release/workflow-file-provenance-migration-contract.mjs';
import { fingerprint } from './tools/release/scoped-release.mjs';
const [context,kubeconfig,clusterUID] = process.argv.slice(1);
const {profile:target,resources,api,service} = fixture();
Object.assign(target,{context,clusterUID});
const {namespaceUID} = target;
const {pod,set,backend} = authorityOwnerPostgresObjects();
backend.database = 'control_plane';
const {profile,after:version} = workflowFileProvenanceMigration;
const sql = readFileSync('tools/release/workflow-file-provenance-backup-migration.sql');
const sqlSHA256 = createHash('sha256').update(sql).digest('hex');
const jobName = 'control-plane-migrate-'+version, jobUID=uid(81), serviceUID=service.metadata.uid;
const spec = {backoffLimit:0,activeDeadlineSeconds:300,template:{spec:{containers:[]}}};
const job = {apiVersion:'batch/v1',kind:'Job',metadata:{name:jobName,namespace:'kodex-system'},spec};
const sourceSHA = 'a'.repeat(40), maintenanceID = uid(80);
const migration = {kind:'CONTROL_PLANE_MIGRATION',version:2,profile,context,kubeconfig,clusterUID,namespaceUID,
  migrationVersion:String(version),job,source:{revision:sourceSHA},portableTarget:target,postconditionSQLSHA256:sqlSHA256,
  postgres:{uid:uid(82),ownerUID:set.metadata.uid},postgresBackend:backend,
  imageEvidence:{source:sourceSHA},componentHandoff:{publicationSHA256:'c'.repeat(64)}};
const history = [{type:'HEADER',kind:migration.kind,version:1,planSHA256:fingerprint(migration)},
  {type:'CREATE_INTENT',jobName},{type:'CREATE_ACK',jobUID},
  {type:'READBACK',jobUID,jobName,status:'PASS',schemaPostcondition:'PASS',migrationVersion:String(version),sourceRevision:sourceSHA},
  {type:'TERMINAL_READBACK',jobUID}];
const proof = {profile:'WORKFLOW_FILE_PROVENANCE_BACKUP_051',database:'control_plane',readOnly:'on',gooseVersion:version,
  serverVersionNum:180003,backupQualification:'CANONICAL_BACKUP',publicSequenceSafe:true,historyMatches:true,schemaMatches:true,
  artifactPredecessorApplied:true,schemaCatalog:{catalogDigest:'31d4205868c2e96b508f8c1ce3572a55477407580486053a23c16044227d80ad'}};
const at = seconds => new Date(Date.UTC(2024,0,1,0,0,seconds)).toISOString();
function seal(value,key){
  const {[key]:old,...body} = value;
  return {...body,[key]:fingerprint(body)};
}
const authority = seal({...syntheticMigrationBaseline(target),policyRevision:110,observedAt:at(0)},'baselineSHA256');
const isolation = {target,serviceUID,maintenanceID,migrationRestore:{profile,authority}};
const closed = {maintenanceID};
const terminal = syntheticMigrationTerminal({isolation,closed,deployment:api,sourceSHA});
const planned = seal({...terminal,jobName,jobUID,podUID:uid(83),migrationVersion:version,
  migrationPlanSHA256:fingerprint(migration),migrationEvidenceSHA256:fingerprint(history),migrationTargetSHA256:fingerprint(target),
  publicationSHA256:fingerprint(migration.imageEvidence),handoffSHA256:fingerprint(migration.componentHandoff),
  sourceCompatibility:{...terminal.sourceCompatibility,postconditionSQLSHA256:sqlSHA256},
  postcondition:{...terminal.postcondition,observedAt:at(0),sqlSHA256,postgresSHA256:fingerprint(migration.postgres),
    backendSHA256:fingerprint(backend),schemaCatalogSHA256:fingerprint(proof.schemaCatalog)}},'terminalSHA256');
const restore = {schema:'kodex.component-api-traffic-plan/v1',action:'restore',migrationRestoreProfile:profile,
  migrationSourceSHA:sourceSHA,sourceSHA,target,previousIsolationSHA256:fingerprint(isolation),closePlanSHA256:fingerprint(closed),
  maintenanceID,serviceUID,authority:planned,afterSpec:service.spec,afterAnnotations:{}};
const applied = seal({...planned,observedAt:at(12),postcondition:{...planned.postcondition,observedAt:at(11)},
  authority:seal({...authority,observedAt:at(12)},'baselineSHA256')},'terminalSHA256');
const events = [{type:'HEADER',schema:'kodex.component-api-traffic-evidence/v1',at:at(5),planSHA256:fingerprint(restore),maintenanceID},
  {type:'MIGRATION_CONFIRMED',at:at(13),plannedTerminalSHA256:planned.terminalSHA256,authority:applied},
  {type:'INTENT',step:'apply',at:at(14)},{type:'OBSERVED',state:'RESTORED',at:at(15),maintenanceID,serviceUID}];
resources.set('job/'+jobName,{...job,metadata:{...metadata(jobName,81),
  annotations:{'kodex.dev/cp-workflow-file-provenance-migration-plan':fingerprint(migration)}},
  status:{succeeded:1,conditions:[{type:'Complete',status:'True'}]}});
resources.set('pod/'+pod.metadata.name,pod);
resources.set('statefulset/'+set.metadata.name,set);
console.log(JSON.stringify({migration,history,restore,events,archive:{resources:Object.fromEntries(resources),
  backend,proof,command:migrationOwnerDatabaseArgs}}));
"""


# По умолчанию клиент допускает только чтение. Отказ происходит в самой программе,
# после независимой проверки подключения мастером.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path

root = Path(__file__).parent
config = Path("/home/s/.kube/config")
fixture = json.loads((root / "responses").read_bytes())
mode = (root / "mode").read_text()
a = sys.argv[1:]


def fail():
    (root / "unexpected").write_text(a[0] if a else "missing")
    sys.exit(2)


def emit(value):
    print(value if isinstance(value, str) else json.dumps(value), end="")
    sys.exit(0)


path = Path(a[1]) if a[0] == "--kubeconfig" else Path(os.environ["KUBECONFIG"])
if a[0] == "--kubeconfig":
    a = a[2:]
if path.read_bytes() != config.read_bytes() or path.stat().st_mode & 0o777 != 0o600 or a[:2] != ["--context", "k3d-kodex"]:
    fail()
a = a[2:]
if a[0] in ("--request-timeout=12s", "--request-timeout=15s", "--request-timeout=20s", "--request-timeout=25s", "--request-timeout=30s"):
    a = a[1:]
if a == ["config", "view", "--minify", "--flatten", "--raw", "-o", "json"]:
    emit(config.read_text())
if a == ["get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"]:
    emit(fixture["cluster"])
ns = ["-n", "kodex-system"]
cluster = ["get", "namespace", "kube-system", "-o", "json"]
worker = ns + ["get", "deployment", "integration-gateway", "-o", "json"]
if a == cluster or (a == worker and "migration" not in fixture):
    if mode == "deny":
        (root / "denied").touch()
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
    emit(fixture["worker"] if a == worker else fixture["cluster"])
if "migration" in fixture:
    sys.path.insert(0, "/src/tools/install")
    from test_portable_control_plans import query
    try:
        emit(query(root, fixture["migration"], a, mode))
    except Exception:
        fail()
if "archive" in fixture:
    data = fixture["archive"]
    resources = data["resources"]
    if a == ["get", "namespace", "kodex-system", "-o", "json"]:
        emit(resources["namespace/kodex-system"])
    if len(a) == 7 and a[:3] in (["get"] + ns, ns + ["get"]) and a[-2:] == ["-o", "json"]:
        key = "/".join(a[3:5])
        if key in resources:
            emit(resources[key])
    if a == data["command"]:
        raw = sys.stdin.buffer.read()
        if mode == "forbid-exec":
            (root / "denied").touch()
            print("private-diagnostic", file=sys.stderr)
            sys.exit(1)
        if raw.startswith(b"SELECT ") and b"pg_catalog.pg_control_system()" in raw:
            emit(data["backend"])
        if raw == Path("tools/release/workflow-file-provenance-backup-migration.sql").read_bytes():
            (root / "catalog").touch()
            emit(data["proof"])
    fail()
if "cancel" in fixture:
    f = fixture["cancel"]
    if a == ["get", "namespace", "kodex-system", "-o", "json"]:
        emit({"metadata":{"uid":f["target"]["namespaceUID"]}})
    if a == ns + ["get", "configmap", "kodex-installation-profile", "-o", "json"]:
        emit(f["installation"])
    if a in (ns + ["get", kind, "control-api-gateway", "-o", "json"] for kind in ("service", "deployment")):
        emit(f[a[3]])
    if a == ns + ["get", "job", "control-plane-migrate-20261121000200", "--ignore-not-found=true", "-o", "json"]:
        emit("")
    if a[:3] == ns + ["get"] and a[-1].startswith("jsonpath="):
        if a[3] in ("replicasets,pods,jobs", "pods"):
            emit("")
        if a[3:5] == ["pod", "kodex-postgresql-0"]:
            emit(f["target"]["clusterUID"] + "|StatefulSet|kodex-postgresql|" +
                 f["target"]["namespaceUID"] + "|kodex-postgresql|Running|")
    if a[:3] == ns + ["exec"] and "--host=/var/run/postgresql" in a and "--no-password" in a:
        sql = sys.stdin.read()
        if "pg_catalog.pg_control_system()" in sql:
            emit(dict(database="control_plane", databaseOID="16384", systemIdentifier="9007199254740993",
                      port="5432", serverAddress=None, serverPort=None))
        if "WORKFLOW_FILE_PROVENANCE_BACKUP_051" in sql:
            emit(dict(profile="WORKFLOW_FILE_PROVENANCE_BACKUP_051", database="control_plane", readOnly="on",
                      gooseVersion=20261121000100, serverVersionNum=180003, backupQualification="CANONICAL_BACKUP",
                      publicSequenceSafe=True, schemaMatches=True, historyMatches=True, artifactPredecessorApplied=True,
                      schemaCatalog={"catalogDigest":"58532c2f03d49c8499e9113ce9e6d5a687c92d41581641885bf98396d4ec6ab2"}))
    # Только проверка закрытия API передаёт модель записи. Проверяем точный
    # запрос и присутствие намерения в журнале до первого изменения объекта.
    if "close" in fixture and a[:7] == ns + ["patch", "deployment", "control-api-gateway", "--type=json", "--patch-file"]:
        close = fixture["close"]
        deployment = f["deployment"]
        metadata = deployment["metadata"]
        plan = close["plan"]
        path = Path(a[7])
        if path.stat().st_mode & 0o777 != 0o600 or path.parent.stat().st_mode & 0o777 != 0o700:
            fail()
        operations = json.loads(path.read_bytes())
        if operations != [
            dict(op="test", path="/metadata/uid", value=metadata["uid"]),
            dict(op="test", path="/metadata/resourceVersion", value=metadata["resourceVersion"]),
            dict(op="test", path="/spec", value=deployment["spec"]),
            dict(op="add", path="/metadata/annotations", value=plan["afterAnnotations"]),
            dict(op="replace", path="/spec", value=plan["afterSpec"]),
        ]:
            fail()
        if a[8:] == ["--dry-run=server", "-o", "name"] and mode in ("deny-patch", "lost", "accepted"):
            close["requests"].append("dry-run")
            (root / "responses").write_text(json.dumps(fixture))
            if mode in ("lost", "accepted"):
                emit("deployment.apps/control-api-gateway")
        elif a[8:] == ["-o", "name"] and mode in ("lost", "accepted"):
            intent = json.loads(Path(close["journal"]).read_text().splitlines()[-1])
            if not intent.pop("at") or intent != dict(type="INTENT", step="apply", beforeResourceVersion=metadata["resourceVersion"]):
                fail()
            close["requests"].append("patch")
            metadata.update(annotations=operations[3]["value"], resourceVersion=str(int(metadata["resourceVersion"]) + 1),
                            generation=metadata["generation"] + 1)
            deployment["spec"] = operations[4]["value"]
            (root / "responses").write_text(json.dumps(fixture))
            if mode == "accepted":
                emit("deployment.apps/control-api-gateway")
        else:
            fail()
        print("private-diagnostic", file=sys.stderr)
        sys.exit(1)
    fail()
if "backup" in fixture:
    if a == ["get", "namespace", "kodex-system", "-o", "json"]:
        emit({"metadata":{"uid":fixture["backup"]["namespaceUID"]}})
    if a[:2] != ns or a[2] not in ("get", "exec"):
        fail()
    if a[2] == "exec":
        sql = sys.stdin.read()
        if "pg_control_system" not in sql:
            fail()
        emit(fixture["backup"]["backend"])
    js = """
import { backupMaintenanceKube } from './tools/release/fixtures/backup-controller-maintenance-synthetic.mjs';
import { readFileSync } from 'node:fs';
const state = JSON.parse(readFileSync('/fixture/responses')).backup;
process.stdout.write(backupMaintenanceKube(state, process.argv.slice(1), ''));
"""
    os.execvp("node", ["node", "--input-type=module", "-e", js, "--", *a])
if a == ns + cluster:
    emit(fixture["cluster"])
if a in [ns + ["get", "job", "control-plane-migrate"] + opt + ["-o", "json"] for opt in ([], ["--ignore-not-found=true"])]:
    emit(fixture["job"])
if a == ns + ["get", "job", "control-plane-migrate-20260908000300", "--ignore-not-found=true", "-o", "json"]:
    emit("")
fail()
'''


def responses():
    labels = {"app.kubernetes.io/part-of": "kodex", "kodex.dev/environment": "staging"}
    name = "integration-gateway"
    worker = dict(metadata=dict(name=name, namespace="kodex-system", uid=uid(4), resourceVersion="10", labels=labels),
                  spec=dict(replicas=2, template=dict(spec=dict(containers=[
                      dict(name=name, image="registry.invalid/gateway@sha256:" + "a" * 64)]))),
                  status=dict(availableReplicas=2))
    labels = labels | {"app.kubernetes.io/name": "control-plane", "app.kubernetes.io/component": "migration",
                       "kodex.dev/local-profile": "hot-reload"}
    container = dict(name="migrate", image="registry.invalid/migrate@sha256:" + "b" * 64,
                     command=["/workspace/tools/dev/run-go-command.sh"], args=["services/internal/control-plane", "./cmd/cli", "up"],
                     securityContext=dict(readOnlyRootFilesystem=True, allowPrivilegeEscalation=False),
                     env=[dict(name="CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE",
                               value="/var/run/secrets/kodex/control-plane/postgres-migration/dsn")],
                     volumeMounts=[dict(name="dev-source", mountPath="/workspace", readOnly=True)])
    pod = dict(serviceAccountName="control-plane-migrator", automountServiceAccountToken=False, restartPolicy="Never",
               containers=[container], volumes=[dict(name="dev-source", hostPath=dict(path=str(SOURCE))),
                   dict(name="postgres-migration", secret=dict(secretName="control-plane-postgres-migration"))])
    job = dict(kind="Job", apiVersion="batch/v1",
               metadata=dict(name="control-plane-migrate", namespace="kodex-system", labels=labels, uid=uid(2), resourceVersion="8"),
               spec=dict(template=dict(metadata=dict(labels={"controller-uid": "old"}), spec=pod)),
               status=dict(succeeded=1, conditions=[dict(type="Complete", status="True")]))
    return dict(cluster=dict(kind="Namespace", metadata=dict(name="kube-system", uid=uid(1))), worker=worker, job=job)


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ControlEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS | {"choose": "Выбрать файл…"}

    def isolated(self, case):
        mounts = ["--tmpfs", "/srv", "--ro-bind", panel.wizard.ROOT / MIGRATION, BASE / "source.sql"]
        extra = RELEASE_FILES if case in ("stop", "cancel") else ()
        if case in plans.HEADS:
            mounts += plans.mounts(self, case, CASES[case][1], panel.wizard.ROOT, BASE)
            extra = plans.FIXTURES
        if case == "archive":
            mounts += ["--ro-bind", shutil.which("yq"), BASE / "yq"]
            extra = (*RELEASE_FILES, "fixtures/migration-api-terminal-synthetic.mjs",
                     "fixtures/authority-owner-postgres-synthetic.mjs")
        if case in ("stop", "archive"):
            mounts += ["--ro-bind", panel.wizard.ROOT / POSTGRES, Path("/src") / POSTGRES,
                       "--symlink", sys.executable, BASE / "python3"]
        self.sandbox(__file__, case, CLIENT, mounts, release_files=extra, timeout=180 if case in plans.HEADS else 70)

    def test_stop(self):
        self.isolated("stop")

    def test_archive(self):
        self.isolated("archive")

    def test_worker(self):
        self.isolated("worker")

    def test_migration(self):
        self.isolated("migration")

    def test_inspect(self):
        self.isolated("inspect")

    def test_bounded(self):
        self.isolated("bounded")

    def test_backup(self):
        self.isolated("backup")

    def test_repair(self):
        self.isolated("repair")

    def test_repair_current_head(self):
        catalog.isolated(self, __file__, RELEASE_FILES, historical=False)

    def test_repair_staged_050_051(self):
        catalog.isolated(self, __file__, RELEASE_FILES, historical=True)

    def test_cancel(self):
        self.isolated("cancel")

    def prepare(self, case):
        self.init_release()
        self.case = case
        self.tool, self.profile, self.phase, keys = CASES[case]
        self.directory = BASE / "desktop"
        self.directory.mkdir(mode=0o700)
        self.plan = BASE / "cli-plan.json"
        self.inputs = {key: write(BASE / key, dict(role=key)) for key in keys}
        self.fixture = responses()
        if case in ("stop", "archive"):
            self.cli(["git", "add", "deploy"])
            self.cli(["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                      "commit", "-qm", "Манифест PostgreSQL"])
        if case == "stop":
            backup = json.loads(self.cli(["node", "--input-type=module", "-e", BACKUP_STATE]))
            backup["target"].update(context=CONTEXT, clusterUID=uid(1))
            self.fixture["backup"] = backup
            write(self.inputs["target"], backup["target"])
        if case == "cancel":
            revision = self.cli(["git", "rev-parse", "HEAD"]).strip()
            api = json.loads(self.cli(["node", "--input-type=module", "-e", CLOSED_API, revision, CONTEXT, uid(1)]))
            plan = api.pop("plan")
            self.fixture["cancel"] = api
            write(self.inputs["target"], api["target"])
            write(self.inputs["closed-plan"], plan)
            events = [dict(type="HEADER", schema="kodex.component-api-maintenance-evidence/v1",
                           planSHA256=panel.fingerprint(plan), maintenanceID=plan["maintenanceID"]),
                      dict(type="INTENT", step="apply"),
                      dict(type="OBSERVED", state="CLOSED", deploymentUID=plan["deploymentUID"], maintenanceID=plan["maintenanceID"])]
            self.inputs["closed-evidence"].write_text("".join(json.dumps(row) + "\n" for row in events))
        write(BASE / "responses", self.fixture)
        self.mode("read")
        if self.tool == "migration":
            if case in plans.HEADS:
                paths = [*plans.files(case, self.profile), *(p.relative_to(BASE) for p in (BASE / plans.SQL).glob("*.sql"))]
                stage_public_source([(BASE / p, p) for p in paths])
            else:
                stage_public_source([(BASE / "source.sql", MIGRATION)])
            for args in (["init", "-q"], ["config", "remote.origin.url", "https://github.com/codex-k8s/kodex.git"],
                         ["add", "."], ["-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                                               "commit", "-qm", "Макет миграции"]):
                self.cli(["git", "-C", SOURCE, *args])
            self.revision = self.cli(["git", "-C", SOURCE, "rev-parse", "HEAD"]).strip()
        if case in plans.HEADS:
            plans.prepare(self, BASE, CONTEXT, write)
        if case == "repair":
            write(self.inputs["plan"], dict(kind="CONTROL_PLANE_MIGRATION", clusterUID=uid(1), profile=self.profile,
                                             migrationVersion="20261121000200", source=dict(revision=self.revision)))
        if case == "inspect":
            self.cli(self.migration_plan())
            self.inputs["plan"] = self.plan
            header = dict(type="HEADER", version=1, kind="CONTROL_PLANE_MIGRATION",
                          planSHA256=panel.fingerprint(json.loads(self.plan.read_bytes())))
            self.journal = json.dumps(header) + '\n{"type":"RESERVE_INTENT"}\n'
            self.inputs["evidence"].write_text(self.journal)

    def migration_plan(self):
        return ["node", "tools/release/control-plane-migration.mjs", "plan", "--context", CONTEXT,
                "--kubeconfig", CONFIG, "--source", SOURCE, "--revision", self.revision,
                "--profile", self.profile, "--plan", self.plan]

    def command(self):
        if self.tool == "worker":
            return ["node", "tools/release/mailbox-worker-pause.mjs", "plan", "--context", CONTEXT, "--plan", self.plan]
        if self.case == "archive":
            args = ["node", "tools/release/component-migration-archive.mjs", CONTEXT, CONFIG]
            for path in self.inputs.values():
                args += [path, hashlib.sha256(path.read_bytes()).hexdigest()]
            return args
        if self.case == "stop":
            args = ["node", "tools/release/backup-controller-maintenance-cli.mjs", "plan", "--context", CONTEXT,
                    "--kubeconfig", CONFIG, "--action", "stop", "--migration-profile", FILES,
                    "--plan", self.plan, "--evidence", str(self.plan) + ".jsonl"]
        elif self.case == "cancel":
            args = ["node", "tools/release/component-api-maintenance.mjs", "plan", "--context", CONTEXT,
                    "--kubeconfig", CONFIG, "--action", "cancel", "--plan", self.plan]
        elif self.phase == "plan":
            args = self.migration_plan()
        else:
            args = ["node", "tools/release/control-plane-migration.mjs", self.phase, "--context", CONTEXT,
                    "--kubeconfig", CONFIG, "--profile", self.profile]
            if self.case == "repair":
                args += ["--evidence", str(self.inputs["plan"]) + ".jsonl"]
        for key, path in self.inputs.items():
            args += ["--" + key, path]
        return args

    def choose(self):
        from tkinter import ttk
        self.fill("Операция", panel.TOOLS[self.tool][0])
        self.window.update()
        self.fill("Профиль", self.profile)
        self.fill("Шаг", panel.MODES[self.phase])
        self.window.update()
        self.fill("Личный каталог (0700)", self.directory)
        if self.tool == "migration" and self.phase == "plan":
            self.fill("Каталог исходников", SOURCE)
            self.fill("Коммит исходников", self.revision)
        table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
        for key, path in self.inputs.items():
            table.selection_set(key)
            table.see(key)
            self.window.update()
            with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
                self.button("choose").invoke()
            self.assertEqual(table.set(key, "file"), path.name)

    def invoke(self, action, confirm=None):
        button = self.button(action)
        self.assertTrue(button.winfo_viewable() and button.instate(("!disabled",)), action)
        with patch("tkinter.messagebox.askokcancel", return_value=bool(confirm)) as dialog:
            button.invoke()
            self.assertEqual(dialog.call_count, int(confirm is not None))
            if confirm is not None:
                self.assertEqual(dialog.call_args.kwargs["default"], "cancel")
                self.assertIn(uid(1), dialog.call_args.args[1])
                self.assertIn(panel.TOOLS[self.tool][0], dialog.call_args.args[1])
                if not confirm:
                    return
            self.assertTrue(button.instate(("disabled",)))
            deadline = time.monotonic() + (80 if self.case.startswith("catalog") or self.case in plans.HEADS else 30)
            while button.instate(("disabled",)) and self.button("review").instate(("disabled",)):
                self.assertLess(time.monotonic(), deadline)
                self.window.update()
                time.sleep(0.01)
            self.window.update()
            message = self.status.cget("text")
            self.safe(message)
            self.assertFalse((BASE / "unexpected").exists())
            return message

    def check_arguments(self, argv):
        expected = [str(value) for value in self.command()]
        self.assertEqual(argv[:2], ["node", str(Path.cwd() / expected[1])])
        if self.case == "archive":
            self.assertEqual(argv[2:], expected[2:])
            return
        self.assertEqual(argv[2], expected[2])
        flags = dict(zip(argv[3::2], argv[4::2], strict=True))
        self.assertEqual(len(argv), 3 + 2 * len(flags))
        reference = dict(zip(expected[3::2], expected[4::2], strict=True))
        if self.phase == "plan":
            output = Path(flags["--plan"])
            self.assertEqual(output.parent, self.directory)
            reference["--plan"] = str(output)
            if self.case == "stop":
                reference["--evidence"] = str(output) + ".jsonl"
        self.assertEqual(flags, reference)

    def verify_archive(self):
        data = json.loads(self.cli(["node", "--input-type=module", "-e", ARCHIVE, CONTEXT, CONFIG, uid(1)]))
        for path, key in zip(self.inputs.values(), ("migration", "history", "restore", "events"), strict=True):
            rows = data[key]
            if isinstance(rows, list):
                path.write_text("".join(json.dumps(row) + "\n" for row in rows))
            else:
                write(path, rows)
        archived = {path: path.read_bytes() for path in self.inputs.values()}
        self.fixture["archive"] = data["archive"]
        write(BASE / "responses", self.fixture)
        self.mode("forbid-exec")
        self.assertIn(uid(1), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse((BASE / "denied").exists())
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.mode("forbid-exec")
        self.assertEqual(self.cli(self.command(), ok=False).strip(), "MIGRATION_ARCHIVE_READBACK_REJECTED")
        self.assertTrue((BASE / "denied").exists())
        self.assertFalse((BASE / "catalog").exists())
        self.assertEqual(list(self.directory.glob("*.json")), [])

        self.mode("read")
        direct = json.loads(self.cli(self.command()))
        self.assertTrue((BASE / "catalog").exists())
        (BASE / "catalog").unlink()
        self.assertIn(uid(1), self.invoke("review"))
        message = self.invoke("apply", True)
        self.assertIn("Архив и состояние схемы сверены", message)
        self.assertTrue((BASE / "catalog").exists())
        path, = self.directory.glob("*.json")
        self.assertIn(path.name, message)
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.safe(path.read_text())
        desktop = json.loads(path.read_bytes())
        for record in (direct, desktop):
            self.assertEqual(datetime.fromisoformat(record.pop("observedAt")).tzinfo, timezone.utc)
        self.assertEqual(desktop, direct)
        self.assertEqual(direct["schema"], "kodex.component-migration-archive-readback/v1")
        self.assertEqual(direct["clusterUID"], uid(1))
        self.assertEqual(direct["gooseVersion"], data["archive"]["proof"]["gooseVersion"])
        self.assertEqual(direct["schemaCatalogSHA256"], panel.fingerprint(data["archive"]["proof"]["schemaCatalog"]))
        self.assertEqual(direct["archivedTerminalSHA256"], data["events"][1]["authority"]["terminalSHA256"])
        self.assertEqual(direct["migrationPlanSHA256"], panel.fingerprint(data["migration"]))
        self.assertEqual(direct["migrationEvidenceSHA256"], panel.fingerprint(data["history"]))
        fields = ("migrationPlan", "migrationJournal", "restorePlan", "restoreJournal")
        self.assertEqual(direct["archiveInputsSHA256"], {k: hashlib.sha256(raw).hexdigest()
                                                         for k, raw in zip(fields, archived.values(), strict=True)})
        # После смены схемы прежний отчёт остаётся исторической записью.
        original = path.read_bytes()
        data["archive"]["proof"]["historyMatches"] = False
        write(BASE / "responses", self.fixture)
        self.assertEqual(self.cli(self.command(), ok=False).strip(), "MIGRATION_ARCHIVE_DATABASE_CHANGED")
        self.assertIn(uid(1), self.invoke("review"))
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertEqual(list(self.directory.glob("*.json")), [path])
        self.assertEqual(path.read_bytes(), original)
        self.assertEqual({source: source.read_bytes() for source in archived}, archived)

    def exercise(self):
        self.choose()
        self.mode("deny")
        error = self.cli(self.command(), ok=False)
        if self.case == "archive":
            self.assertEqual(error.strip(), "MIGRATION_ARCHIVE_INPUT_PIN_MISMATCH")
        else:
            self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        review = self.invoke("review")
        self.assertIn(uid(1), review)
        # Сверяем границу исполнителя, оставляя настоящий запуск программы.
        with patch.object(panel, "invoke", wraps=panel.invoke) as runner:
            self.invoke("apply", False)
            runner.assert_not_called()
            self.assertFalse((BASE / "denied").exists())
            self.assertEqual(list(self.directory.iterdir()), [])
            message = self.invoke("apply", True)
            runner.assert_called_once()
            self.check_arguments(runner.call_args.args[0])
        self.assertEqual((BASE / "denied").exists(), self.case != "archive")
        self.assertIn("Результат не подтверждён" if self.phase == "inspect" else "План не подтверждён", message)
        self.assertNotIn("Повтор этой попытки заблокирован", message)
        self.assertEqual(list(self.directory.glob("*.json")), [])
        self.mode("read")
        if self.case in ("bounded", "backup", "repair", "archive"):
            self.assertIn(uid(1), self.invoke("review"))
            first = next(iter(self.inputs.values()))
            first.write_text(first.read_text() + " ")
            self.mode("deny")
            with patch.object(panel, "invoke", wraps=panel.invoke) as runner:
                self.assertIn("не подтверждён", self.invoke("apply", True))
                runner.assert_not_called()
            self.assertFalse((BASE / "denied").exists())
            if self.case == "archive":
                self.verify_archive()
            if self.case not in plans.HEADS:
                return
            first.write_text(first.read_text()[:-1])
            plans.denied(self, BASE)
        raw = self.cli(self.command())
        if self.case == "inspect":
            observed = json.loads(raw)
            self.assertEqual(observed["status"], "RESERVATION_NOT_APPLIED")
            self.inputs["evidence"].write_text(self.journal)
            self.assertIn(uid(1), self.invoke("review"))
            self.assertIn(observed["status"], self.invoke("apply", True))
            event = json.loads(self.inputs["evidence"].read_text().splitlines()[-1])
            self.assertTrue(event.pop("at"))
            self.assertEqual(event, dict(type="RESERVATION_READBACK", **observed))
            return
        plan = json.loads(self.plan.read_bytes())
        if self.case == "worker":
            self.assertEqual(raw.strip(), "Mailbox worker pause plan ready")
            self.assertEqual(plan["pausedSpecSHA256"], panel.fingerprint(self.fixture["worker"]["spec"] | dict(replicas=0)))
        elif self.case == "cancel":
            self.assertEqual(json.loads(raw), dict(status="PLAN_ONLY", action="cancel", planSHA256=panel.fingerprint(plan)))
            self.assertEqual(plan["afterSpec"]["replicas"], 3)
            self.assertEqual(plan["previousClosePlanSHA256"], panel.fingerprint(json.loads(self.inputs["closed-plan"].read_bytes())))
        elif self.case == "stop":
            self.assertEqual(json.loads(raw), dict(status="PLAN_ONLY", action="stop", planSHA256=panel.fingerprint(plan)))
            self.assertEqual(plan["afterSpec"]["replicas"], 0)
            self.assertEqual(plan["postgresBackend"], self.fixture["backup"]["backend"])
        elif self.case in plans.HEADS:
            self.assertTrue((BASE / "before").exists())
            (BASE / "before").unlink()
            self.assertEqual(json.loads(raw), dict(status="PLANNED", planSHA256=panel.fingerprint(plan),
                             jobName=plan["job"]["metadata"]["name"], sourceRevision=self.revision))
        else:
            self.assertEqual(json.loads(raw)["planSHA256"], panel.fingerprint(plan))
            self.assertEqual(plan["migrationVersion"], "20260908000300")
            self.assertEqual(plan["migrationFileSHA256"], hashlib.sha256((SOURCE / MIGRATION).read_bytes()).hexdigest())
        self.assertIn(uid(1), self.invoke("review"))
        message = self.invoke("apply", True)
        self.assertIn("План сохранён", message)
        output, = self.directory.glob("*.json")
        self.assertEqual(output.stat().st_mode & 0o777, 0o600)
        actual = json.loads(output.read_bytes())
        self.assertIn(panel.fingerprint(actual), message)
        if self.case in plans.HEADS:
            self.assertTrue((BASE / "before").exists())
            plans.compare(self, SOURCE, plan, actual, panel.fingerprint)
        if self.case == "migration":
            self.assertNotEqual(actual.pop("id"), plan.pop("id"))
        if self.case == "stop":
            self.assertNotEqual(plan["maintenanceID"], actual["maintenanceID"])
            for record, path in ((plan, self.plan), (actual, output)):
                self.assertEqual(record.pop("planPath"), str(path))
                self.assertEqual(record.pop("evidencePath"), str(path) + ".jsonl")
                note = json.loads(record["afterAnnotations"].pop("kodex.dev/backup-controller-maintenance"))
                self.assertEqual(note.pop("maintenanceID"), record.pop("maintenanceID"))
                record["note"] = note
        self.assertEqual(plan, actual)
        if self.case in plans.HEADS:
            plans.execute(self, BASE, CONTEXT, CONFIG, output, panel.fingerprint)


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    # В одноразовом процессе воспроизводим строгую маску запуска всего набора.
    os.umask(0o077)
    case = ControlEquivalence()
    if sys.argv[1].startswith("catalog"):
        catalog.exercise(case, sys.argv[1])
    else:
        case.prepare(sys.argv[1])
        case.open_tool("Миграции и остановка служб…", CONTEXT, CONFIG, case.exercise, "Выпуск")
    print("PASS")
