"""Создание объектов Telegram и загрузка образа egress при потере ответа."""

import json
import os
import sys
import unittest

import portable_change_delivery as panel
from test_portable_change_fixture import ChangePair
from test_portable_publication_equivalence import ROOT as PUBLICATION_ROOT, STATE as PULLS, NODE_READS, TARGET as CLUSTER
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT
from test_portable_trust_equivalence import namespace, write

ROOT = BASE / "telegram"
STATE = ROOT / "state.json"
TARGET = ROOT / "target.json"
PUBLICATION = ROOT / "publication.json"
PLAN = ROOT / "plan.json"
JOURNAL = ROOT / "evidence.jsonl"
SETUP = r'''
import {materializeTelegram} from "./tools/release/fixtures/telegram-create-synthetic.mjs";
await materializeTelegram("/fixture/telegram","DISABLED",undefined,undefined,process.argv[1]);
'''
# Проверка соединения мастера остаётся общей. Сотни запросов CLI
# обрабатываются непосредственно моделью Kubernetes без второго процесса.
STUB = r'''#!/fixture/node
const fs=require("node:fs"),args=process.argv.slice(2);
if(args[4]!=="--request-timeout=25s"){
    require("node:child_process").execFileSync("/fixture/connection",args,{stdio:"inherit",timeout:5000});
    process.exit(0);
}
const config="/fixture/telegram/kubeconfig";
if(args[0]!=="--kubeconfig"||!fs.readFileSync(args[1]).equals(fs.readFileSync(config))||
    (fs.statSync(args[1]).mode&0o777)!==0o600)throw Error("unexpected connection");
if(fs.readFileSync("/fixture/mode","utf8")==="deny"){
    fs.writeFileSync("/fixture/denied","");
    console.error("private-diagnostic");
    process.exit(1);
}
process.argv[3]=config;
require("/fixture/telegram/bin/kubectl");
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class TelegramEquivalence(ChangePair, unittest.TestCase):
    def test_dormant(self):
        self.sandbox(__file__, "dormant", STUB, release_files=(
            "fixtures/telegram-create-synthetic.mjs", "fixtures/telegram-introduction-synthetic.mjs",
            "fixtures/telegram-producer-metadata.cjs"))

    def safe(self, message):
        super().safe(message)
        self.assertNotIn("PRIVATE_PROVIDER_OR_URL", message)

    def state(self):
        return json.loads(STATE.read_bytes())

    def setup_model(self):
        ROOT.mkdir(mode=0o700)
        client = BASE / "connection"
        client.write_text(CLIENT + "\nfail()\n")
        client.chmod(0o700)
        (BASE / "python3").symlink_to("/usr/bin/python3")
        sha = self.cli(["git", "rev-parse", "HEAD"]).strip()
        self.cli(["node", "--input-type=module", "-e", SETUP, sha])
        (ROOT / "kubeconfig").write_bytes(CONFIG.read_bytes())
        target = panel.document(TARGET)
        self.assertEqual(target["sourceSHA"], sha)
        responses = namespace()
        responses["cluster"]["metadata"]["uid"] = target["clusterUID"]
        responses["namespace"]["metadata"]["uid"] = target["namespaceUID"]
        responses["namespace"]["metadata"]["labels"]["kodex.dev/environment"] = "production"
        write(BASE / "responses", responses)

    def normalized(self, path, journal):
        plan = panel.document(path)
        self.assertEqual(plan.pop("planPath"), str(path))
        self.assertEqual(plan.pop("evidencePath"), str(journal))
        self.assertEqual(plan["target"], panel.document(TARGET))
        self.assertEqual(len(plan["objects"]), 10)
        self.assertEqual(plan["objects"][-1]["request"]["spec"]["replicas"], 0)
        return json.dumps(plan, sort_keys=True).replace(plan["createID"], "$UUID")

    def completed(self, path, journal):
        events = [json.loads(row) for row in journal.read_text().splitlines()]
        self.assertEqual(events[0]["planSHA256"], panel.fingerprint(panel.document(path)))
        self.assertEqual([row["type"] for row in events].count("UNKNOWN"), 1)
        self.assertEqual([row["type"] for row in events].count("INTENT"), 10)
        state = self.state()
        self.assertEqual(state["effects"], 10)
        objects = state["stored"]
        self.assertEqual(len(objects), 10)
        self.assertEqual(objects["deployment/interaction-gateway"]["spec"]["replicas"], 0)
        self.assertEqual(len({entry["metadata"]["uid"] for entry in objects.values()}), 10)
        return json.dumps(objects, sort_keys=True).replace(panel.document(path)["createID"], "$UUID")

    def exercise(self):
        def command(phase, *args):
            return ["node", "tools/release/telegram-resource-create.mjs", phase,
                    "--kubeconfig", CONFIG, "--context", CONTEXT, "--publication", PUBLICATION,
                    "--plan", PLAN, "--evidence", JOURNAL, *args]

        initial = self.state()
        plan_args = command("plan", "--target", TARGET)
        self.mode("deny")
        self.cli(plan_args, ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        self.select("plan", target=TARGET, publication=PUBLICATION)
        rejected = self.review()
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.assertFalse(rejected.exists() or PLAN.exists() or self.state()["effects"])
        self.mode("ready")
        result = json.loads(self.cli(plan_args))
        digest = panel.fingerprint(panel.document(PLAN))
        self.assertEqual(result, dict(planSHA256=digest, qualification="PLAN_ONLY_NOT_APPLIED"))
        plan = self.review()
        journal = plan.with_name(plan.name + ".evidence")
        self.assertIn("План подготовлен", self.invoke("apply", True))
        self.assertTrue(self.normalized(PLAN, JOURNAL) == self.normalized(plan, journal))
        self.assertEqual(self.state()["effects"], 0)

        apply = command("apply", "--approved-plan-sha", digest)
        status = command("status")
        write(STATE, dict(initial, lostACK=True))
        self.assertIn("OPERATION_FAILED_OR_UNKNOWN", self.cli(apply, ok=False))
        self.assertEqual(self.state()["effects"], 1)
        read = json.loads(self.cli(status))
        self.assertEqual(read["state"], "INCOMPLETE")
        self.assertEqual(sum(row["state"] == "ABSENT" for row in read["resources"]), 9)
        write(STATE, dict(self.state(), lostACK=False))
        confirmed = json.loads(self.cli(apply))
        self.assertEqual(confirmed["state"], "CREATED_DORMANT")
        self.assertEqual(confirmed["qualification"], "NOT_ACTIVATED_NOT_INSTALLED")
        self.assertEqual(confirmed, json.loads(self.cli(status)))
        expected = self.completed(PLAN, JOURNAL)

        # Второй независимый набор с той же потерей первого ответа.
        write(STATE, dict(initial, lostACK=True))
        self.select("apply", plan=plan, publication=PUBLICATION)
        self.review(plan)
        self.invoke("apply", False)
        self.assertEqual(self.state()["effects"], 0)
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertEqual(self.state()["effects"], 1)
        self.select("status", plan=plan, publication=PUBLICATION)
        self.review(plan)
        self.assertIn("Отсутствуют 9 из 10 объектов", self.invoke("apply", True))
        self.assertEqual(self.state()["effects"], 1)
        write(STATE, dict(self.state(), lostACK=False))
        for phase in ("apply", "status"):
            self.select(phase, plan=plan, publication=PUBLICATION)
            self.review(plan)
            self.assertIn("Сверено объектов 10. Службы Telegram не активированы", self.invoke("apply", True))
            self.assertTrue(self.completed(plan, journal) == expected)


SOURCE = BASE / "egress"
SELECTED = BASE / "selected"
# Новый исходный файл появляется после первого ответа CLI о кластере.
# CLIENT всегда сверяет используемые байты с отдельным эталоном CONFIG.
NODES = CLIENT.replace(CONTEXT, CLUSTER) + r'''
if mode=="replace" and a==["get","namespace","kube-system","-o","json"]:
    (root/"selected").write_text("replaced")
if mode=="replace" and a==["get","nodes","-o","json"] and path not in (config,root/"selected"):
    (root/"sealed-read").touch()
''' + NODE_READS
CLI = ["node", "tools/release/telegram-egress-revision-candidate.mjs"]
EGRESS_SETUP = r'''
import {materializePublication} from "./tools/release/fixtures/component-publication-synthetic.mjs";
import {materializeEgress} from "./tools/release/fixtures/telegram-egress-synthetic.mjs";
const {config,store}=materializePublication("/fixture/publication","workspace-unbound-stop");
store("/fixture/publication/config.json",{...config,components:[{name:"egress-gateway"}]});
const f=await materializeEgress("/fixture/egress",{context:config.context,kubeconfig:process.argv[1],node:config.nodes[0].name});
f.write(f.candidatePath,{...f.candidate,nodeProof:null});
'''


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class EgressEquivalence(ChangePair, unittest.TestCase):
    def test_candidate(self):
        self.sandbox(__file__, "candidate", NODES, release_files=(
            "fixtures/component-publication-synthetic.mjs", "fixtures/telegram-introduction-synthetic.mjs",
            "fixtures/telegram-egress-synthetic.mjs"))

    def setup_model(self):
        os.umask(0o022)
        connection = BASE / "fixture"
        connection.write_text(connection.read_text().replace(CONTEXT, CLUSTER))
        SELECTED.write_bytes(CONFIG.read_bytes())
        SELECTED.chmod(0o600)
        PUBLICATION_ROOT.mkdir(mode=0o700)
        SOURCE.mkdir(mode=0o700)
        self.cli(["node", "--input-type=module", "-e", EGRESS_SETUP, SELECTED])
        # Из оснастки публикации нужен только Docker с моделью CRI.
        for script in ("git", "kubectl"):
            (PUBLICATION_ROOT / "bin" / script).unlink()
        os.environ["PATH"] = str(PUBLICATION_ROOT / "bin") + ":" + os.environ["PATH"]
        self.tool = "egress"

    def exercise(self):
        candidate = SOURCE / "candidate.json"
        migration = SOURCE / "migration.json"
        console = SOURCE / "plan.json"
        common = ["--context", CLUSTER, "--kubeconfig", SELECTED]
        create = [*CLI, "plan", *common, "--candidate", candidate, "--migration-plan", migration, "--output", console]
        self.select("plan", candidate=candidate, **{"migration-plan": migration})
        self.mode("deny")
        self.cli(create, ok=False)
        self.assertTrue((BASE / "denied").exists())
        self.mode("deny")
        rejected = self.review()
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertTrue((BASE / "denied").exists())
        self.assertFalse(rejected.exists() or console.exists())
        self.mode("ready")
        summary = json.loads(self.cli(create))
        self.assertEqual(summary["status"], "PLAN_ONLY")
        plan = self.review()
        self.assertIn("План подготовлен", self.invoke("apply", True))
        self.assertTrue(plan.read_bytes() == console.read_bytes())
        digest = panel.fingerprint(panel.document(plan))
        self.assertEqual(digest, summary["planSHA256"])
        image = summary["imageRef"]
        self.assertEqual(image, "registry.local.kodex/kodex/egress-gateway@sha256:" + "c"*64)
        self.assertEqual(panel.document(PULLS)["pulls"], 0)

        output = SOURCE / "qualified.json"
        args = [*common, "--plan", console, "--output", output]
        apply = [*CLI, "qualify", *args, "--approved-plan-sha", digest]
        readback = [*CLI, "readback", *args]
        initial = dict(pulls=0, images=[], lost=True)
        write(PULLS, initial)
        self.cli(apply, ok=False)
        self.assertFalse(output.exists())
        loaded = panel.document(PULLS)
        self.assertEqual(loaded, dict(initial, pulls=1, images=[image]))
        write(PULLS, dict(loaded, wrongDigest=True))
        self.cli(readback, ok=False)
        self.assertFalse(output.exists())
        write(PULLS, loaded)
        result = json.loads(self.cli(readback))
        self.assertEqual(result["status"], "NODE_QUALIFIED_NOT_DEPLOYED")
        self.assertEqual(result["candidateSHA256"], panel.fingerprint(panel.document(output)))
        self.assertEqual(panel.document(PULLS), loaded)

        write(PULLS, initial)
        self.select("qualify", plan=plan)
        failed = self.review(plan)
        self.invoke("apply", False)
        self.assertEqual(panel.document(PULLS), initial)
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertEqual(panel.document(PULLS), loaded)
        self.assertFalse(failed.exists())
        self.select("readback", plan=plan)
        write(PULLS, dict(loaded, wrongDigest=True))
        rejected = self.review(plan)
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertFalse(rejected.exists())
        self.assertEqual(panel.document(PULLS)["pulls"], 1)
        write(PULLS, loaded)
        self.mode("replace")
        changed = self.review(plan)
        self.assertIn("Результат не подтверждён", self.invoke("apply", True))
        self.assertEqual(SELECTED.read_text(), "replaced")
        self.assertTrue((BASE / "sealed-read").exists())
        self.assertTrue(changed.read_bytes() == output.read_bytes())
        self.assertEqual(panel.document(PULLS), loaded)
        # CLI дочитал старый снимок. Отдельная проверка мастера запретила
        # завершение попытки до восстановления исходной привязки.
        SELECTED.write_bytes(CONFIG.read_bytes())
        self.mode("ready")
        verified = self.review(plan)
        self.assertIn("Образ проверен на узлах. Службы не развёртывались", self.invoke("apply", True))
        self.assertTrue(verified.read_bytes() == output.read_bytes())
        self.assertEqual(panel.document(PULLS), loaded)
        self.assertIsNone(panel.document(candidate)["nodeProof"])
        node = panel.document(verified)["nodeProof"]["nodes"][0]
        self.assertEqual(node, dict(panel.document(plan)["target"]["nodes"][0], imageRef=image, repoDigestVerified=True))


if __name__ == "__main__":
    if sys.argv[1:] == ["candidate"]:
        case = EgressEquivalence()
        case.prepare()
        case.setup_model()
        case.open_tool("Интерфейс, Telegram и образы…", CLUSTER, SELECTED, case.configure, "Выпуск")
        case.assertFalse((BASE / "unexpected").exists())
    else:
        case = TelegramEquivalence()
        case.prepare()
        case.setup_model()
        case.open_change("telegram")
    print("PASS")
