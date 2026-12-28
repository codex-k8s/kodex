"""Через настоящий install.sh проверяем состав и отказ до запуска каждого компонента."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import portable_components as panel
import portable_operation
from test_portable_gui import NetworkTools, descendants


# Перечень допустимых действий исчерпывающий. После чтения UID готовность
# отклоняется всегда, включая прямой CLI. Команды установки в PATH отсутствуют.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, sys
from pathlib import Path
base = Path(sys.argv[0]).resolve().parent
args = sys.argv[1:]
if Path(sys.argv[0]).name == "git":
    if args == ["rev-parse", "HEAD"]:
        print("a" * 40)
    else:
        assert args == ["status", "--porcelain", "--untracked-files=no"]
    sys.exit(0)
assert args[0] == "--kubeconfig" and args[2:4] == ["--context", "fixture"]
path = Path(args[1])
if path != base.parent / "connection":
    assert path.name == "kubeconfig.json" and path.parent.name.startswith("kodex-connection-")
assert path.stat().st_mode & 0o777 == 0o600
if "config" in args:
    if "jsonpath={.contexts[0].name}" in args:
        print("fixture")
    else:
        print(json.dumps({"current-context":"fixture", "contexts":[{"name":"fixture"}],
                          "clusters":[{"cluster":{"server":"https://fixture.invalid"}}], "users":[{"user":{}}]}))
elif "namespace" in args:
    name = args[args.index("namespace") + 1]
    index = ["kube-system", "kodex-system"].index(name) + 1
    print(json.dumps({"kind":"Namespace","metadata":{"name":name,"uid":"10000000-0000-4000-8000-%012d" % index}}))
elif args[4:] == ["get", "--raw=/readyz"]:
    with (base / "refused").open("a") as out:
        out.write("denied\n")
    print("synthetic-refusal-diagnostic", file=sys.stderr)
    sys.exit(1)
else:
    (base / "unexpected").touch()
    sys.exit(1)
'''

# Штатные зависимости частей намеренно заданы независимо от кода мастера.
CASES = {
    "cert-manager": ("cert-manager", "ACME_EMAIL"),
    "identity": ("identity", "OWNER_USERNAME"),
    "trust": ("trust", "NAMESPACE"),
    "management": ("identity,management", "PUBLIC_IPV4_CIDR"),
    "registry": ("registry", "CLUSTER_ISSUER"),
    "arc": ("registry,arc", "GITHUB_ARC_TOKEN"),
    "secrets": ("secrets", "S3_REGION"),
    "platform": ("platform", "GITHUB_OWNER_PAT"),
}


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class ComponentEquivalence(NetworkTools, unittest.TestCase):
    actions = panel.ACTIVE

    def setUp(self):
        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.tools = self.root / "bin"
        self.tools.mkdir(mode=0o700)
        for command in ("bash", "stat", "dirname", "mktemp", "mkdir", "cp", "chmod", "rm", "python3"):
            (self.tools / command).symlink_to(shutil.which(command))
        for command in ("kubectl", "git"):
            binary = self.tools / command
            binary.write_text(CLIENT)
            binary.chmod(0o700)
        self.env = dict(PATH=str(self.tools), HOME=str(self.root), LANG="C.UTF-8")
        env = patch.dict(os.environ, self.env | dict(KUBECONFIG="/dev/null"))
        env.start()
        self.addCleanup(env.stop)
        self.config = panel.write(self.root, "connection", b"fixture")
        self.values = dict(INSTALL_MODE="existing-kubernetes", NAMESPACE="kodex-system", KUBECONFIG=self.config,
                           KUBE_CONTEXT="fixture", MATERIAL_DIRECTORY=self.root / "material")
        for key in ("ACME_EMAIL INGRESS_CLASS OIDC_HOST CONTROL_HOST GRAFANA_HOST HEADLAMP_HOST CLUSTER_ISSUER "
                    "INGRESS_NAMESPACE INGRESS_POD_NAME KEYCLOAK_ADMIN_USERNAME KEYCLOAK_ADMIN_INITIAL_PASSWORD "
                    "OWNER_USERNAME OWNER_EMAIL OWNER_INITIAL_PASSWORD OIDC_CONNECT_ADDRESS OIDC_TARGET_PORT "
                    "REGISTRY_HOST PROMOTED_PULL_HOST GITHUB_ARC_TOKEN GITHUB_OWNER_PAT OIDC_TLS_SERVER_NAME "
                    "OIDC_NAMESPACE OIDC_POD_NAME OIDC_POD_COMPONENT PUBLIC_TLS_ALLOWED_IPV4_ADDRESSES "
                    "S3_ENDPOINT S3_REGION S3_BUCKET S3_ACCESS_KEY S3_SECRET_KEY PUBLIC_IPV4_CIDR "
                    "RELEASE_REGISTRY_USERNAME RELEASE_REGISTRY_PASSWORD").split():
            self.values[key] = "fixture.invalid" if key.endswith("HOST") else "synthetic-private"
        self.refusal = self.tools / "refused"

    def file(self, name, omit):
        raw = "".join(f"KODEX_{key}={value}\n" for key, value in self.values.items() if key != omit)
        return panel.write(self.root, name, raw.encode())

    def console(self, parts, document, *, apply=False):
        args = [panel.INSTALL, "--env-file", document, "--non-interactive", "--components", parts]
        if not apply:
            args.append("--check-configuration")
        result = subprocess.run(args, capture_output=True, timeout=10, env=self.env)
        self.assertNotIn(b"synthetic-private", result.stdout + result.stderr)
        return result

    def check(self, key):
        from tkinter import ttk
        parts, missing = CASES[key]
        valid = self.file("configuration", "")
        invalid = self.file("missing", missing)
        history = self.root / "history"
        history.mkdir(mode=0o700)
        self.assertNotEqual(self.console(parts, invalid).returncode, 0)
        self.assertEqual(self.console(parts, valid).stdout, b"Kodex installation configuration checked\n")

        def exercise():
            self.fill("Личный каталог журнала (0700)", history)
            for name in parts.split(","):
                check = next(w for w in descendants(self.frame) if isinstance(w, ttk.Checkbutton)
                             and w.cget("text") == panel.PARTS[name])
                self.assertTrue(check.winfo_viewable())
                check.invoke()
            self.fill("Файл .kodex-env (0600)", invalid)
            self.assertIn("Проверьте права", self.operation("plan"))
            self.assertTrue(self.button("apply").instate(("disabled",)))
            self.fill("Файл .kodex-env (0600)", valid)
            review = self.operation("plan")
            self.assertEqual(review.splitlines()[0], "Компоненты · " + ", ".join(panel.PARTS[n] for n in parts.split(",")))
            self.assertIn("10000000-0000-4000-8000-000000000001", review)
            self.assertNotIn("synthetic-private", review)
            self.operation("apply", "cancel")
            self.assertFalse(list(history.iterdir()))
            self.assertFalse(self.refusal.exists())
            direct = self.console(parts, valid, apply=True)
            self.assertNotEqual(direct.returncode, 0)
            self.assertIn(b"Kubernetes API is unavailable", direct.stderr)
            self.assertEqual(self.refusal.read_text(), "denied\n")
            self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
            self.assertEqual(self.refusal.read_text(), "denied\ndenied\n")
            self.assertTrue(self.button("apply").instate(("disabled",)))
            record = json.loads(next(history.glob("*-last.json")).read_text())
            self.assertEqual(record["state"], "STARTED")
            self.assertIn(record["attempt"], self.operation("status"))
            self.assertEqual(self.operation("plan"), review)
            self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
            self.assertEqual(self.refusal.read_text(), "denied\ndenied\n")
            self.assertFalse((self.tools / "unexpected").exists())
            self.assertFalse((self.root / "material").exists())
            self.assertFalse(any("synthetic-" in p.read_text() for p in history.glob("*.json")))

        self.open_tool("Установка по компонентам…", "fixture", self.config, exercise, tab="Установка")


for component in CASES:
    setattr(ComponentEquivalence, "test_" + component.replace("-", "_"),
            lambda self, key=component: self.check(key))
