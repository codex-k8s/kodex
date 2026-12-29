"""План, запрос на восстановление и наблюдение прежней ревизии без доступа к k3s."""

import json
import os
from pathlib import Path
import unittest

import portable_authority as panel
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT, DesktopPair
from test_portable_trust_equivalence import uid

SOURCE = Path("/srv/kodex-dev/next")
COMMAND = ["node", "tools/release/authority-legacy-provenance-repair.mjs"]
CONSOLE = BASE / "console"
JOURNAL = BASE / "journal"
JOB = BASE / "job"
PROOF = BASE / "configmap"

# Вместо sudo и k3s в изоляции разбираем только предусмотренные шаги.
# Данные публикации из модели хранятся отдельно от двух созданных объектов.
STUB = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import json, sys

root = Path("/fixture")
mode = (root / "mode").read_text()
a = sys.argv[1:]
def fail():
    (root/"unexpected").touch()
    sys.exit(2)

def emit(value):
    print(value if isinstance(value, str) else json.dumps(value), end="")
    sys.exit(0)

if a[:5]!=["-n","k3s","kubectl","--context","default"]:
    fail()
a = a[5:]
ns = "kodex-system"
data = json.loads((root/"responses").read_bytes())
if a == ["--request-timeout=12s","get","namespace","kube-system","-o","jsonpath={.metadata.uid}"]:
    emit(data["cluster"]["metadata"]["uid"])
if a[0]=="get" and a[3:]==["-n",ns,"--ignore-not-found","-o","json"]:
    kind,name=a[1:3]
    if kind=="namespace" and name==ns:
        emit(data["namespace"])
    if kind=="deployment" and name=="internal-rpc-authority-publisher":
        if mode=="deny":
            (root/"denied").touch()
            print("private-diagnostic",file=sys.stderr)
            sys.exit(1)
        emit(data["publisher"])
    if kind=="configmap" and name=="internal-rpc-authority-publisher-target-registry":
        emit(data["registry"])
    if kind in ("job","configmap") and name==data["name"]:
        path=root/kind
        if not path.exists():
            emit("")
        value=json.loads(path.read_bytes())
        if kind=="job" and mode in ("foreign","complete"):
            value["status"]=dict(succeeded=1)
            if mode=="foreign":
                value["metadata"]["uid"]=data["other"]
        emit(value)
    if kind=="job" and name==data["previous"]["metadata"]["name"]:
        value=data["previous"]
        if mode=="drift":
            value["metadata"]["uid"]=data["other"]
        emit(value)
    for key in ["sa","ingress","egress"]:
        value=data[key]
        if kind==value["kind"].lower() and name==value["metadata"]["name"]:
            emit(value)
if a in (["create","--dry-run=server","-f","-","-o","json"],["create","-f","-","-o","json"]):
    item=json.load(sys.stdin)
    kind=item["kind"].lower()
    if kind not in ("job","configmap") or item["metadata"]["name"]!=data["name"]:
        fail()
    if a[1]=="--dry-run=server":
        (root/"preview").write_text(json.dumps(item))
        emit(item)
    if (root/kind).exists() or kind=="job" and not (root/"configmap").exists():
        fail()
    item["metadata"]["uid"]=data[kind]
    (root/kind).write_text(json.dumps(item))
    emit(item)
if a==["logs","job/"+data["name"],"-n",ns,"-c","migrate"] and mode=="complete":
    emit(dict(status="PASS",sourceRevision=18))
fail()
'''

INPUTS = r'''
import {migration, publisher, prerequisites} from "./tools/release/fixtures/authority-delivery-synthetic.mjs";
import {createSourceMigrationJob,buildSourceMigrationReceipt} from "./tools/release/authority-rotation-source-delivery-model.mjs";
import {fingerprint} from "./tools/release/scoped-release.mjs";
import {readFileSync,writeFileSync} from "node:fs";
import {createHash} from "node:crypto";
const uid=i=>"10000000-0000-4000-8000-"+String(i).padStart(12,"0");
const save=(name,data)=>writeFileSync("/fixture/"+name,JSON.stringify(data),{mode:0o600});
const p=publisher(), registry={metadata:{uid:uid(4)},data:{registry:"18"}};
const rendered=migration(), digest=fingerprint(p.spec);
const source={version:1,kind:"AUTHORITY_SOURCE_DELIVERY",intentID:uid(5),namespaceUID:uid(2),
    context:"default",source:process.argv[1],revision:process.argv[2],
    publisher:{uid:p.metadata.uid,beforeSpecSHA256:digest,desiredSpecSHA256:digest,beforeAnnotations:{},beforeAnnotationsPresent:false},
    migration:{rendered,renderedSpecSHA256:fingerprint(rendered.spec)},
    boundary:{registryDataSHA256:fingerprint(registry.data),neighborsSHA256:fingerprint([])}};
const expected=createSourceMigrationJob(rendered,source), previous=structuredClone(expected);
previous.metadata.uid=uid(6);
previous.status={succeeded:1};
const policy="synthetic", registryDigest="c".repeat(64);
const rotation={version:3,action:"rotate",intentID:uid(7),sourceDeliveryPlanSHA256:fingerprint(source),
    registry:{uid:uid(4),previousSourceRevision:18,previousSourceDigestSHA256:registryDigest,
        desiredDataSHA256:fingerprint(registry.data),previousPolicySHA256:createHash("sha256").update(policy).digest("hex")},
    publisher:source.publisher};
save("source-plan",source);
save("rotation-plan",rotation);
save("migration-receipt",buildSourceMigrationReceipt(previous,expected,source));
save("proof",{sourceRevision:18,snapshotDigestSHA256:"a".repeat(64),
    inputPreimage:JSON.stringify({policy,registry_digest_sha256:registryDigest,manifest_bundle:"synthetic"})});
save("responses",{...JSON.parse(readFileSync("/fixture/responses")),...prerequisites(),registry,publisher:p,
    previous,name:"authority-legacy-repair-"+rotation.intentID,job:uid(8),configmap:uid(9),other:uid(10)});
'''


def command(phase, **options):
    return [*COMMAND, phase, "--context", "default",
            *(arg for key, value in options.items() for arg in ("--"+key, value))]


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ProvenanceEquivalence(DesktopPair, unittest.TestCase):
    def test_repair(self):
        self.sandbox(__file__, "repair", CLIENT.replace(CONTEXT, "default") + "fail()\n",
                     ("--tmpfs", "/srv"), release_files=("fixtures/authority-delivery-synthetic.mjs",))

    def select(self, phase):
        self.fill("Шаг", panel.MODES[phase])
        self.window.update()

    def exercise(self):
        SOURCE.mkdir(parents=True)
        SOURCE.chmod(0o755)
        for args in (["init","-q"], ["remote","add","origin","https://github.com/codex-k8s/kodex.git"],
                     ["-c","user.name=Fixture","-c","user.email=fixture@example.invalid","commit","--allow-empty","-qm","Макет"]):
            self.cli(["git", "-C", SOURCE, *args])
        revision = self.cli(["git", "-C", SOURCE, "rev-parse", "HEAD"]).strip()
        self.cli(["node", "--input-type=module", "-e", INPUTS, "--", SOURCE, revision])
        self.fill("Операция", panel.TOOLS["repair"][0])
        self.window.update()
        self.select("plan")
        self.fill("Личный каталог (0700)", self.folder)
        self.fill("Каталог исходников", SOURCE)
        self.fill("Коммит исходников", revision)
        files = {key: BASE / key for key in ("source-plan", "rotation-plan", "proof", "migration-receipt")}
        for key, path in files.items():
            self.fill(panel.FILES[key], path)
        args = command("plan", source=SOURCE, revision=revision, output=CONSOLE, **files)
        for mode, code in (("deny", "OPERATION_FAILED"), ("drift", "SOURCE_MIGRATION_REPLACED")):
            self.mode(mode)
            self.assertIn(code, self.cli(args, ok=False))
            self.assertEqual((BASE / "denied").exists(), mode=="deny")
            self.mode(mode)
            self.assertIn(revision, self.invoke("review"))
            self.assertIn("План не подтверждён", self.invoke("apply", True))
            self.assertEqual((BASE / "denied").exists(), mode=="deny")
            self.assertFalse(CONSOLE.exists() or JOB.exists() or PROOF.exists() or (BASE / "preview").exists())
        self.mode("ready")
        result = json.loads(self.cli(args))
        self.assertIn(revision, self.invoke("review"))
        self.assertIn(result["planSHA256"], self.invoke("apply", True))
        plan, = self.folder.glob("authority-repair-plan-*.json")
        self.assertTrue(plan.read_bytes() == CONSOLE.read_bytes())
        self.assertEqual(result["planSHA256"], panel.fingerprint(json.loads(plan.read_bytes())))
        self.assertFalse(JOB.exists() or PROOF.exists())
        request = command("apply", plan=CONSOLE, evidence=JOURNAL, confirm="REPAIR-STAGING-LEGACY-PROVENANCE")
        pending = json.loads(self.cli(request))
        self.assertEqual((pending["status"], pending["uid"]), ("RUNNING", uid(8)))
        saved = [path.read_bytes() for path in (PROOF, JOB)]
        PROOF.unlink()
        JOB.unlink()
        self.select("apply")
        self.fill("План шага", plan)
        self.assertIn(result["planSHA256"], self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(JOB.exists() or PROOF.exists())
        message = self.invoke("apply", True)
        self.assertIn("Задание выполняется", message)
        self.assertTrue(saved == [path.read_bytes() for path in (PROOF, JOB)])
        self.assertEqual(json.loads(JOB.read_bytes())["spec"], json.loads((BASE / "preview").read_bytes())["spec"])
        journal = self.folder / message.split("Журнал · ")[1].splitlines()[0]
        self.select("observe")
        self.fill("План шага", plan)
        self.fill("Журнал применения", journal)
        observe = command("observe", plan=CONSOLE, evidence=JOURNAL)
        self.mode("foreign")
        self.assertIn("REPAIR_UID_RECEIPT_REQUIRED", self.cli(observe, ok=False))
        self.assertIn(result["planSHA256"], self.invoke("review"))
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.mode("complete")
        self.assertEqual(json.loads(self.cli(observe)), dict(pending, status="PASS"))
        self.assertIn(result["planSHA256"], self.invoke("review"))
        self.assertIn("Проверка задания прошла", self.invoke("apply", True))
        self.assertTrue(saved == [path.read_bytes() for path in (PROOF, JOB)])


if __name__ == "__main__":
    case = ProvenanceEquivalence()
    case.prepare()
    source = BASE / "fixture"
    source.write_text(source.read_text().replace(CONTEXT, "default"))
    sudo = BASE / "sudo"
    sudo.write_text(STUB)
    sudo.chmod(0o700)
    case.actions = panel.ACTIONS
    case.open_tool("Состояние и восстановление доверия…", "default", CONFIG, case.exercise, "Политика RPC")
    case.assertFalse((BASE / "unexpected").exists())
    print("PASS")
