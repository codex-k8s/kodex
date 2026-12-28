"""Два запуска штатной привязки политики с отдельными журналами и моделью защищённой записи."""

import json
import os
from pathlib import Path
import sys
import unittest
from unittest.mock import patch

import portable_runner_delivery as panel
import portable_operation
from test_portable_gui import descendants
from test_portable_observations_equivalence import BASE, CONFIG, CONTEXT, ObservationSandbox
import test_portable_release_fixture as release


BINDING = "runtime-role-pod-exact-secret-projection"
POLICY = "kodex-image-admission-policy-new"
IMAGE = "pull.example.invalid/kodex/agent-runner@sha256:" + "a" * 64
COMMAND = "tools/release/runtime-role-policy-binding.mjs"
CLIENT = r'''#!/usr/bin/python3 -BIS
import sys
from pathlib import Path
sys.path.insert(0, "/src/tools/install")
import json, os
import test_portable_release_fixture as release
CONFIG = Path("/home/s/.kube/config")
CONTEXT = "k3d-kodex"
BASE = Path("/fixture")
BINDING = "runtime-role-pod-exact-secret-projection"
POLICY = "kodex-image-admission-policy-new"


def request(args):
    if args[:5] != ["--context", CONTEXT, "-n", release.NS, "patch"]:
        release.main()
        return
    assert Path(os.environ["KUBECONFIG"]).read_bytes() == CONFIG.read_bytes()
    assert args[5:-1] == ["validatingadmissionpolicybinding", BINDING, "--type=json", "-p"]
    state = json.loads(release.STATE.read_bytes())
    binding = state["objects"]["validatingadmissionpolicybinding/" + BINDING]
    after = json.loads(json.dumps(binding["spec"]))
    after["paramRef"]["name"] = POLICY
    assert not state["writes"] and json.loads(args[-1]) == [
        dict(op="test", path="/metadata/uid", value=release.uid(3)),
        dict(op="test", path="/metadata/resourceVersion", value="101"),
        dict(op="replace", path="/spec", value=after),
    ]
    state["writes"].append(after)
    binding["spec"] = after
    binding["metadata"]["resourceVersion"] = "102"
    release.STATE.write_text(json.dumps(state))
    if (BASE / "mode").read_text() == "lost":
        sys.exit(1)


try:
    request(sys.argv[1:])
except Exception:
    (Path("/fixture") / "unexpected").touch()
    sys.exit(2)
'''


def model():
    data = release.cluster("binding")
    objects = data["objects"]
    for name, key, value in (("image-admission-controller", "IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP", POLICY),
                             ("runtime-controller", "RUNTIME_CONTROLLER_DEFAULT_ROLE_IMAGE_REFERENCE", IMAGE)):
        container = dict(name=name, env=[dict(name=key, value=value)])
        objects["deployment/" + name] = dict(spec=dict(template=dict(spec=dict(containers=[container]))))
    objects["configmap/" + POLICY] = dict(
        apiVersion="v1", kind="ConfigMap", metadata=release.meta(4, POLICY), immutable=True,
        data=dict(nodeReadbackImage=IMAGE, pullRegistryHost="pull.example.invalid",
                  promotedPullRepository="pull.example.invalid/kodex/roles", pullCredentialGeneration="1",
                  trustedRoleBaseDigest="sha256:" + "a" * 64))
    metadata = release.meta(3, BINDING)
    del metadata["namespace"]
    objects["validatingadmissionpolicybinding/" + BINDING] = dict(
        apiVersion="admissionregistration.k8s.io/v1", kind="ValidatingAdmissionPolicyBinding", metadata=metadata,
        spec=dict(policyName=BINDING, validationActions=["Deny"],
                  paramRef=dict(name="kodex-image-admission-policy-old", namespace=release.NS, parameterNotFoundAction="Deny")))
    return data


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class RoleEquivalence(ObservationSandbox, unittest.TestCase):
    actions = panel.ACTIONS

    def test_role(self):
        self.sandbox(__file__, "ok", CLIENT)

    def test_lost_role(self):
        self.sandbox(__file__, "lost", CLIENT)

    def command(self, step, *args, ok=True):
        result = self.cli(["node", COMMAND, step, "--context", CONTEXT, *args], ok=ok)
        return json.loads(result) if ok else result.strip()

    def set_step(self, step):
        self.fill("Шаг", panel.STEPS[step])
        self.window.update()

    def exercise(self):
        from tkinter import ttk
        self.init_release()
        folder = BASE / "journal"
        folder.mkdir(mode=0o700)
        lost = (BASE / "mode").read_text() == "lost"
        original = json.dumps(model())
        release.STATE.write_text(original)
        direct = BASE / "cli.json"
        journal = direct.with_suffix(".jsonl")
        result = self.command("plan", "--output", direct)
        self.assertEqual((result["status"], result["policyName"]), ("PLANNED", POLICY))
        self.fill("Операция", panel.TOOLS["binding"][0])
        self.set_step("plan")
        self.fill("Личный каталог (0700)", folder)
        self.assertIn(release.uid(1), self.operation("review"))
        self.operation("apply", "cancel")
        self.assertFalse(list(folder.glob("*.json")))
        self.assertIn("SHA-256 плана", self.operation("apply", "ok"))
        plan, = (path for path in folder.glob("runner-binding-*.json") if len(path.suffixes) == 1)
        expected = json.loads(direct.read_bytes())
        actual = json.loads(plan.read_bytes())
        expected.pop("id")
        actual.pop("id")
        self.assertEqual(actual, expected)
        self.assertEqual(self.command("inspect", "--plan", direct)["state"], "OLD")
        self.set_step("apply")
        choose = next(w for w in descendants(self.frame) if isinstance(w, ttk.Button) and w.cget("text") == "Выбрать файл…")
        self.assertTrue(choose.winfo_viewable())
        with patch("tkinter.filedialog.askopenfilename", return_value=str(plan)):
            choose.invoke()
        self.assertIn(IMAGE, self.operation("review"))
        self.operation("apply", "cancel")
        self.assertFalse(plan.with_suffix(".jsonl").exists())
        self.assertEqual(release.STATE.read_text(), original)
        result = self.command("apply", "--plan", direct, "--evidence", journal,
                              "--confirm", "APPLY-STAGING-RUNTIME-BINDING", ok=not lost)
        self.assertEqual(result if lost else result["status"], "RUNTIME_BINDING_TRANSITION_FAILED" if lost else "PASS")
        self.assertEqual(self.command("inspect", "--plan", direct)["state"], "NEW")
        final = release.STATE.read_bytes()
        release.STATE.write_text(original)
        result = self.operation("apply", "ok")
        self.assertIn(portable_operation.UNKNOWN if lost else "подтвердил шаг", result)
        self.assertEqual(release.STATE.read_bytes(), final)

        def events(path):
            return [json.loads(row)["status"] for row in path.read_bytes().splitlines()]

        self.assertEqual(events(journal), ["INTENT", "UNKNOWN" if lost else "PASS"])
        self.assertEqual(events(journal), events(plan.with_suffix(".jsonl")))
        self.set_step("inspect")
        self.assertIn(IMAGE, self.operation("review"))
        self.assertIn("Привязка политики подтверждена", self.operation("apply", "ok"))
        self.set_step("apply")
        self.assertIn("Исполнитель подтвердил завершение", self.operation("receipt"))
        self.assertIn(IMAGE, self.operation("review"))
        self.assertIn("Повторный запуск не выполнялся", self.operation("apply", "ok"))
        self.assertIn("Исполнитель подтвердил завершение", self.operation("receipt"))
        self.assertEqual(release.STATE.read_bytes(), final)
        self.assertFalse((BASE / "unexpected").exists())


if __name__ == "__main__":
    if Path.cwd() != Path("/src") or not (BASE / "fixture").samefile(CONFIG):
        raise SystemExit("Isolated fixture required")
    case = RoleEquivalence()
    case.mode(sys.argv[1])
    case.open_tool("Исполнители и допуск образов…", CONTEXT, CONFIG, case.exercise, "Выпуск")
    print("PASS")
