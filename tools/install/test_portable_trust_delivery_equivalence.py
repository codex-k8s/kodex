"""Планы доверия и удержания заданий допуска в закрытом контуре без кластера."""

from datetime import datetime, timedelta, timezone
import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

import portable_runner_delivery as runner
import portable_trust_delivery as trust
from test_portable_gui import descendants
from test_portable_trust_fixture import BASE, CLIENT, CONFIG, CONTEXT, DesktopPair
from test_portable_trust_equivalence import metadata, namespace, uid, write

GATEWAY = "control-api-gateway"
HOLD = "image-admission-controller"
CONSOLE = BASE / "console"
EFFECT = BASE / "patch"

STUB = CLIENT + r'''
if a == ["config","current-context"]:
    emit("k3d-kodex")
if a == ["get","namespace","kube-system","-o","json"]:
    emit(fixture["cluster"])
if a == ["get","namespace",ns,"-n",ns,"-o","json"]:
    emit(fixture["namespace"])
if a == ["-n",ns,"get","configmap","kodex-installation-profile","-o","json"]:
    permission()
    emit(fixture["installer"])
if (len(a)==8 and a[:4]==["-n",ns,"get","secret"] and a[5:7]==["--ignore-not-found=true","-o"]
        and a[7].startswith("go-template={{.metadata.uid}}")):
    if a[4] in ("artifact-retention-platform-worker-grant-signer","internal-rpc-authority-artifact-retention-issuer-postgresql"):
        emit("")
    if a[4]=="control-plane-application-grants":
        if mode=="drift":
            (root/"drift").touch()
        flag="true" if mode=="drift" else "false"
        emit(fixture["trust"]+"\n7\nkodex\n"+flag+"\n\nno\nexisting.public.jwk\n")
controller="image-admission-controller"
patch=root/"patch"
d=fixture["deployment"]
if a==["get","deployment",d["metadata"]["name"],"-n",ns,"-o","json"]:
    permission()
    if mode=="drift":
        (root/"drift").touch()
        d["status"]["availableReplicas"]=0
    if patch.exists():
        d["spec"]["template"]["spec"]["containers"][0]["env"]=json.loads(patch.read_bytes())[3]["value"]
    emit(d)
if a==["get","jobs","-n",ns,"-l","kodex.dev/image-admission-orchestrated=true","-o","json"]:
    emit(dict(items=[]))
if a[:-1]==["patch","deployment",controller,"-n",ns,"--type=json","--patch-file"]:
    path=Path(a[-1])
    if path.stat().st_mode & 0o777 != 0o600 or patch.exists():
        fail()
    patch.write_bytes(path.read_bytes())
    emit("patched")
if a==["rollout","status","deployment/"+controller,"-n",ns,"--timeout=180s"] and patch.exists():
    (root/"rolled").touch()
    emit("ready")
fail()
'''

# Пара и пароль живут только внутри временной изоляции. Ни значения, ни
# содержимое файлов не попадают в аргументы, сравнение планов или журнал.
MATERIAL = r'''
import {generateKeyPairSync, randomBytes} from "node:crypto";
import {writeFileSync} from "node:fs";
const store = (name, value) => writeFileSync("/fixture/material/"+name, value, {mode:0o600, flag:"wx"});
const role = "ira_artifact_retention_issuer_g1";
const password = randomBytes(32).toString("hex");
store("postgresql-password",password);
store("postgresql-username",role);
store("postgresql-dsn","postgresql://"+role+":"+password+
    "@internal-rpc-authority-postgresql-rw.kodex-system.svc.cluster.local:5432/internal_rpc_authority"+
    "?sslmode=verify-full&sslrootcert=/var/run/config/kodex/internal-rpc-authority/postgresql/ca.pem");
const {publicKey, privateKey}=generateKeyPairSync("ec",{namedCurve:"prime256v1"});
for (const [file,key,op] of [["private",privateKey,"sign"],["public",publicKey,"verify"]]) {
    store(file+".jwk", JSON.stringify({...key.export({format:"jwk"}), alg:"ES256", use:"sig",
        kid:"artifact-retention-platform-worker-g1", key_ops:[op]}));
}
'''


def deployment(tool):
    name = HOLD if tool == "proof" else GATEWAY
    pod = dict(containers=[dict(name=name, env=[])])
    if tool == "sidecar":
        pod["initContainers"] = [dict(name="internal-rpc-authority-issuer",
            command=["/usr/local/bin/internal-rpc-authority-issuer"], image="registry.invalid/authority@sha256:" + "a"*64)]
    return dict(apiVersion="apps/v1", kind="Deployment",
                metadata=dict(metadata(name, 5), generation=1, resourceVersion="7",
                              labels={"app.kubernetes.io/part-of":"kodex", "kodex.dev/environment":"staging"}),
                status=dict(replicas=1, observedGeneration=1, updatedReplicas=1, availableReplicas=1, readyReplicas=1),
                spec=dict(replicas=1, strategy=dict(type="Recreate"), template=dict(spec=pod)))


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class DeliveryEquivalence(DesktopPair, unittest.TestCase):
    def test_sidecar(self):
        self.sandbox(__file__, "sidecar", STUB)

    def test_issuer(self):
        self.sandbox(__file__, "material", STUB)

    def test_hold(self):
        self.sandbox(__file__, "proof", STUB)

    def choose(self, key, path):
        from tkinter import ttk
        table = next(w for w in descendants(self.frame) if isinstance(w, ttk.Treeview))
        table.selection_set(key)
        table.see(key)
        self.window.update()
        with patch("tkinter.filedialog.askopenfilename", return_value=str(path)):
            self.button("choose").invoke()
        self.assertEqual(table.set(key, "file"), path.name)

    def inputs(self, tool):
        if tool == "proof":
            until = (datetime.now(timezone.utc) + timedelta(minutes=20)).strftime("%Y-%m-%dT%H:%M:%SZ")
            self.fill("Фаза", "enable")
            self.window.update()
            self.fill(runner.TEXT["until"], until)
            return ["--action", "enable", "--until", until]
        if tool == "sidecar":
            binaries = dict(issuer="d"*64, verifier="e"*64)
            capability = write(BASE / "capability", dict(version=1, protocol=2, revision="c"*40,
                               imageVersion="c"*40, binaries=binaries, imageBinaries=binaries))
            target = dict(name=GATEWAY, profile="image", roles=["issuer"], image="registry.invalid/authority@sha256:"+"b"*64)
            manifest = write(BASE / "manifest", dict(version=1, capability=str(capability), targets=[target]))
            self.choose("manifest", manifest)
            return ["--manifest", manifest]
        # Родительские каталоги точек монтирования создаёт bwrap в tmpfs.
        for path in (Path("infra"), Path("infra/public-ingress")):
            path.chmod(0o755)
        self.cli(["git", "remote", "add", "origin", "https://github.com/codex-k8s/kodex.git"])
        directory = BASE / "material"
        directory.mkdir(mode=0o700)
        self.cli(["node", "--input-type=module", "-e", MATERIAL])
        self.fill("Подготовленные ключи (0700)", directory)
        return ["--material", directory, "--cluster-uid", uid(1), "--namespace-uid", uid(2), "--kubeconfig", CONFIG]

    def exercise(self):
        tool = sys.argv[1]
        module = runner if tool == "proof" else trust
        write(BASE / "responses", dict(namespace(), deployment=deployment(tool), trust=uid(6),
              installer=dict(metadata=metadata("kodex-installation-profile", 4), data={})))
        self.actions = dict(module.ACTIONS, choose="Выбрать файл…")
        self.fill("Операция", module.TOOLS[tool][0])
        self.window.update()
        self.fill("Шаг", module.STEPS["plan"])
        self.window.update()
        self.fill("Личный каталог (0700)", self.folder)
        script = ["node", "tools/release/" + module.TOOLS[tool][1] + ".mjs"]
        command = [*script, "plan", "--context", CONTEXT, "--output", CONSOLE, *self.inputs(tool)]
        for mode in ("deny", "drift"):
            self.mode(mode)
            self.cli(command, ok=False)
            marker = BASE / ("denied" if mode == "deny" else "drift")
            self.assertTrue(marker.exists())
            marker.unlink()
            self.assertFalse(CONSOLE.exists())
            self.mode(mode)
            self.assertIn(uid(1), self.invoke("review"))
            self.assertIn("Результат не подтверждён", self.invoke("apply", True))
            self.assertTrue(marker.exists())
            marker.unlink()
            self.assertFalse(list(self.folder.glob("*.json")))
        self.mode("ready")
        result = self.cli(command)
        self.assertIn(uid(1) if tool == "proof" else uid(2), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(list(self.folder.glob("*.json")))
        message = self.invoke("apply", True)
        self.assertIn("SHA-256", message)
        path, = [p for p in self.folder.glob("*.json") if not p.name.endswith(".binding.json")]
        for doc in (path, CONSOLE):
            self.assertEqual(doc.stat().st_mode & 0o777, 0o600)
        expected = json.loads(CONSOLE.read_bytes())
        actual = json.loads(path.read_bytes())
        self.assertIn(module.fingerprint(expected), result)
        self.assertIn(module.fingerprint(actual), message)
        if tool != "material":
            self.assertNotEqual(expected.pop("intent"), actual.pop("intent"))
        self.assertTrue(expected == actual, "Plans differ")
        self.assertFalse(EFFECT.exists())
        if tool == "material":
            self.assertEqual(actual["publicTrustAppend"]["uid"], uid(6))
            for p in (BASE / "material").iterdir():
                self.assertTrue(p.read_bytes() not in path.read_bytes() + message.encode() + result.encode())
            return
        phase = "apply" if tool == "proof" else "observe"
        self.fill("Шаг", module.STEPS[phase])
        self.window.update()
        self.choose("plan", path)
        command = [*script, phase, "--context", CONTEXT, "--plan", CONSOLE]
        if tool == "sidecar":
            before, = json.loads(self.cli(command))["targets"]
            self.assertEqual((before["name"], before["spec"], before["ready"]), (GATEWAY, "BEFORE", True))
            self.assertIn(uid(2), self.invoke("review"))
            self.assertIn("Подтверждена исходная конфигурация", self.invoke("apply", True))
        else:
            self.apply_hold(command, path, actual["target"])

    def apply_hold(self, command, path, target):
        operations = target["patch"]
        self.assertEqual(operations[-1], dict(op="add", path="/spec/template/spec/containers/0/env", value=[
            dict(name="IMAGE_ADMISSION_CONTROLLER_HOLD_PROOF_JOBS", value="true"),
            dict(name="IMAGE_ADMISSION_CONTROLLER_PROOF_HOLD_UNTIL", value=target["until"])]))
        journal = BASE / "journal"
        rolled = BASE / "rolled"
        output = self.cli([*command, "--confirm", "APPLY_STAGING_IMAGE_PROOF_HOLD", "--evidence", journal])
        self.assertEqual(json.loads(output), dict(status="PASS", action="enable", target=HOLD))
        self.assertTrue(rolled.exists())
        self.assertEqual(json.loads(EFFECT.read_bytes()), operations)
        self.assertEqual([op["value"] for op in operations[:3]], [uid(5), "7", HOLD])
        EFFECT.unlink()
        rolled.unlink()
        self.assertIn(uid(1), self.invoke("review"))
        self.invoke("apply", False)
        self.assertFalse(EFFECT.exists())
        self.assertIn("Штатный исполнитель подтвердил шаг", self.invoke("apply", True))
        self.assertTrue(rolled.exists())
        self.assertEqual(json.loads(EFFECT.read_bytes()), operations)
        for source, plan in ((journal, CONSOLE), (path.with_suffix(".jsonl"), path)):
            entries = [json.loads(row) for row in source.read_text().splitlines()]
            self.assertEqual([row["status"] for row in entries], ["INTENT", "PASS"])
            self.assertEqual(entries[0]["planSHA256"], runner.fingerprint(json.loads(plan.read_bytes())))


if __name__ == "__main__":
    case = DeliveryEquivalence()
    case.prepare()
    if sys.argv[1] == "proof":
        case.open("Исполнители и допуск образов…", "Выпуск", runner, case.exercise)
    else:
        case.open("Доставка доверия и издатель очистки…", "Политика RPC", trust, case.exercise)
    print("PASS")
