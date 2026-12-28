"""Первичное создание объектов Telegram и возобновление после потери ответа."""

import json
import os
import unittest

import portable_change_delivery as panel
from test_portable_change_fixture import ChangePair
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


if __name__ == "__main__":
    case = TelegramEquivalence()
    case.prepare()
    case.setup_model()
    case.open_change("telegram")
    print("PASS")
