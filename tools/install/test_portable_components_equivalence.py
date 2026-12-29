"""Проверка состава, отказов и установки сертификатов через настоящий install.sh."""

import hashlib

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


# Перечень допустимых действий исчерпывающий. После чтения UID обычная проверка
# останавливается на готовности. Отдельный сценарий моделирует Helm и cert-manager.
CLIENT = r'''#!/usr/bin/python3 -IS
import json, os, sys
from pathlib import Path
base = Path(sys.argv[0]).resolve().parent
args = sys.argv[1:]
if Path(sys.argv[0]).name == "helm":
    assert os.environ["HELM_DRIVER"] == "secret"
    if args[0] == "pull":
        (Path(args[args.index("--destination")+1]) / "test.tgz").write_bytes(b"fixture-chart")
    else:
        assert args[:2] == ["upgrade", "--install"] and "--wait" in args
        if args[2] == "kodex-trust-manager":
            assert args[4:7] == ["--namespace", "cert-manager", "--values"]
            assert Path(args[7]).name == "trust-manager-values.yaml"
            assert args[8:] == ["--rollback-on-failure", "--wait", "--timeout", "10m"]
        else:
            assert args[2] == "cert-manager" and "--atomic" in args and "crds.enabled=true" in args
        settings = {k:v for k,v in os.environ.items() if k.startswith("HELM_KUBE")}
        assert settings == {"HELM_KUBECONTEXT": "fixture"} and os.environ["KUBECONFIG"] == os.environ["KODEX_TARGET_KUBECONFIG"]
        with (base / "installs").open("a") as out:
            out.write(args[2]+"\n")
    sys.exit(0)
if Path(sys.argv[0]).name == "gh":
    assert args[:3] == ["api", "repos/codex-k8s/kodex/git/ref/heads/main", "--jq"]
    assert os.environ["GH_TOKEN"] == "synthetic-private"
    print("a" * 40)
    sys.exit(0)
if Path(sys.argv[0]).name == "git":
    if args == ["rev-parse", "--show-toplevel"]:
        print(os.getcwd())
    elif args == ["ls-files", "--error-unmatch", "--", "install.sh"]:
        print("install.sh")
    elif args == ["rev-parse", "HEAD"]:
        print("a" * 40)
    else:
        assert args == ["status", "--porcelain", "--untracked-files=no"]
    sys.exit(0)
assert args[0] == "--kubeconfig" and args[2:4] == ["--context", "fixture"]
path = Path(args[1])
if path != base.parent / "connection":
    assert path.name == "kubeconfig.json" and path.parent.name.startswith("kodex-connection-")
assert path.stat().st_mode & 0o777 == 0o600
if (base / "mode").exists():
    command = args[4:]
    mode = (base / "mode").read_text()
    if command == ["get", "--raw=/readyz"]:
        sys.exit(0)
    if command[:5] == ["-n","cert-manager","get","secrets","-l"]:
        release = "kodex-trust-manager" if mode.startswith("trust-") else "cert-manager"
        assert command[5:] == ["owner=helm,name=" + release, "-o", "name"]
        sys.exit(0)
    if mode.startswith("trust-"):
        if command in (["get", "namespace", "cert-manager"],
                        ["-n","cert-manager","wait","--for=condition=Available","deployment/cert-manager","--timeout=180s"]):
            sys.exit(0)
        if command[:4] == ["--request-timeout=15s", "get", "namespace", "kodex-trust"]:
            assert command[4:] in (["--ignore-not-found", "-o", "json"], ["-o","json"])
            print(json.dumps({"metadata":{"name":"kodex-trust","uid":"10000000-0000-4000-8000-000000000003",
                                          "labels":{"app.kubernetes.io/part-of":"kodex"}}}))
            sys.exit(0)
        if command == ["get", "customresourcedefinition", "bundles.trust.cert-manager.io"]:
            sys.exit(0)
        name = "kodex-trust-manager"
        labels = {"app.kubernetes.io/instance":name,"app.kubernetes.io/name":"trust-manager"}
        selector = ",".join(k+"="+v for k,v in labels.items())
        meta = dict(uid="10000000-0000-4000-8000-000000000004",namespace="cert-manager",name=name,generation=3,labels=labels)
        deployment = dict(apiVersion="apps/v1",kind="Deployment",metadata=meta,spec=dict(replicas=1),
                          status=dict(observedGeneration=3,replicas=1,readyReplicas=1,updatedReplicas=1,availableReplicas=1))
        ns = ["-n","cert-manager"]
        if command == ns + ["get","deployment","-l",selector,"-o","json"]:
            print(json.dumps({"items":[deployment]}))
            sys.exit(0)
        if command == ns + ["rollout","status","deployment/"+name,"--timeout=180s"]:
            sys.exit(0)
        if command == ns + ["get","deployment",name,"-o","json"]:
            if mode == "trust-replaced":
                meta["uid"] = "10000000-0000-4000-8000-000000000005"
            if mode == "trust-relabeled":
                labels["app.kubernetes.io/instance"] = "other"
            if mode == "trust-draining":
                deployment["status"]["terminatingReplicas"] = 1
            if mode == "trust-updating":
                deployment["status"]["replicas"] = 2
            if mode == "trust-terminating":
                meta["deletionTimestamp"] = "2026-01-10T00:00:00Z"
            with (base / "checks").open("a") as out:
                out.write(mode+"\n")
            print(json.dumps(deployment))
            sys.exit(0)
    if command == ["create", "namespace", "cert-manager", "--dry-run=client", "-o", "yaml"]:
        print('{"kind":"Namespace","metadata":{"name":"cert-manager"}}')
        sys.exit(0)
    if command == ["apply", "--server-side", "--field-manager=kodex-install", "-f", "-"]:
        data = json.load(sys.stdin)
        if data["kind"] == "ClusterIssuer":
            (base / "issuer").write_text(json.dumps(data))
        else:
            assert data["kind"] == "Namespace" and data["metadata"]["name"] == "cert-manager"
        sys.exit(0)
    if command[:4] == ["-n", "cert-manager", "rollout", "status"]:
        assert command[4] in ("deployment/cert-manager", "deployment/cert-manager-webhook", "deployment/cert-manager-cainjector")
        sys.exit(0)
    if command == ["get", "clusterissuer", "letsencrypt-production", "-o", "json"]:
        issuer = json.loads((base / "issuer").read_text())
        issuer["metadata"]["generation"] = 2
        issuer["status"] = {"conditions":[{"type":"Ready","status":"True","observedGeneration":1 if mode == "old" else 2}]}
        if mode == "foreign":
            issuer["spec"]["acme"]["server"] = "https://foreign.invalid/directory"
        print(json.dumps(issuer))
        sys.exit(0)
if "config" in args:
    if "jsonpath={.contexts[0].name}" in args:
        print("fixture")
    else:
        print(json.dumps({"current-context":"fixture", "contexts":[{"name":"fixture","context":{"cluster":"test","user":"test"}}],
                          "clusters":[{"name":"test","cluster":{"server":"https://fixture.invalid"}}], "users":[{"name":"test","user":{"token":"synthetic-private"}}]}))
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
        self.yq = shutil.which("yq")
        self.kubectl = shutil.which("kubectl")
        previous = os.umask(0o077)
        self.addCleanup(os.umask, previous)
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.tools = self.root / "bin"
        self.tools.mkdir(mode=0o700)
        for command in ("bash", "stat", "dirname", "mktemp", "mkdir", "cp", "chmod", "rm", "python3"):
            (self.tools / command).symlink_to(shutil.which(command))
        for command in ("kubectl", "git", "gh"):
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

    def check_driver(self, key, parts, document, history):
        uses_helm = key in ("cert-manager", "trust", "management", "arc")
        for driver in ("configmap", "memory", "sql", "secret", "secrets", ""):
            with self.subTest(driver=driver), patch.dict(os.environ, HELM_DRIVER=driver), patch.dict(self.env, HELM_DRIVER=driver):
                direct = self.console(parts, document)
                review = self.operation("plan")
                blocked = uses_helm and driver in ("configmap", "memory", "sql")
                self.assertEqual(direct.returncode != 0, blocked)
                self.assertEqual(self.button("apply").instate(("disabled",)), blocked)
                if blocked:
                    self.assertIn(b"Helm Secret storage is required", direct.stderr)
                    self.assertIn("HELM_DRIVER", review)
                else:
                    self.assertIn("Компоненты", review)
        if uses_helm:
            with patch.dict(os.environ, HELM_DRIVER="sql"):
                self.assertIn("HELM_DRIVER", self.operation("apply", "ok"))
            self.assertTrue(self.button("apply").instate(("disabled",)))
        self.assertFalse(list(history.iterdir()))
        self.assertFalse(self.refusal.exists())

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
            self.check_driver(key, parts, valid, history)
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
            if key == "cert-manager":
                self.certificates()
            if key == "trust":
                self.trust_manager(valid)
            elif key == "identity":
                import test_portable_component_identity
                test_portable_component_identity.verify(self, self.yq, self.kubectl)
            elif key == "management":
                import test_portable_component_management
                test_portable_component_management.verify(self, self.yq)
            elif key == "secrets":
                import test_portable_component_secrets
                test_portable_component_secrets.verify(self, valid)
            elif key in ("arc", "platform"):
                import test_portable_components_delivery
                test_portable_components_delivery.verify(self, key, parts)
            elif key == "registry":
                import test_portable_component_registry
                test_portable_component_registry.verify(self)

        self.open_tool("Установка по компонентам…", "fixture", self.config, exercise, tab="Установка")

    def trust_manager(self, valid):
        # Установщик, команды Helm и две независимые сверки готовности.
        release = self.root / "release"
        scripts = release / "tools/install"
        scripts.mkdir(parents=True)
        for name in ("target_kubectl.py", "load-env.sh", "ensure_namespace.py"):
            shutil.copy(panel.INSTALL.parent / "tools/install" / name, scripts)
        source = panel.INSTALL.parent / "infra/service-infrastructure"
        infra = release / "infra/service-infrastructure"
        infra.mkdir(parents=True)
        for name in ("bootstrap.sh", "trust-manager-values.yaml"):
            shutil.copy(source / name, infra)
        lock = json.loads((source / "charts.lock.json").read_bytes())
        lock["charts"][0]["sha256"] = hashlib.sha256(b"fixture-chart").hexdigest()
        (infra / "charts.lock.json").write_text(json.dumps(lock))
        installer = shutil.copy(panel.INSTALL, release)
        for command in ("jq", "sha256sum", "find"):
            (self.tools / command).symlink_to(shutil.which(command, path=os.defpath))
        (self.tools / "helm").symlink_to(self.tools / "kubectl")
        self.env.update(HELM_KUBECONTEXT="other", HELM_KUBEAPISERVER="https://other.invalid")
        modes = ("trust-ready", "trust-replaced", "trust-terminating", "trust-updating", "trust-relabeled", "trust-draining")
        with patch.object(panel, "INSTALL", Path(installer)):
            for mode in modes:
                with self.subTest(mode=mode):
                    (self.tools / "mode").write_text(mode)
                    folder = self.root / mode
                    folder.mkdir(mode=0o700)
                    self.fill("Личный каталог журнала (0700)", folder)
                    direct = self.console("trust", valid, apply=True)
                    self.assertIn("Компоненты", self.operation("plan"))
                    result = self.operation("apply", "ok")
                    if mode == "trust-ready":
                        self.assertEqual(direct.returncode, 0, direct.stderr[-240:])
                        self.assertIn("Установщик завершил", result)
                        done, = folder.glob("*.done.json")
                        self.assertEqual(json.loads(done.read_bytes())["state"], "VERIFIED")
                    else:
                        self.assertNotEqual(direct.returncode, 0)
                        self.assertIn(b"trust-manager deployment is not fully ready", direct.stderr)
                        self.assertEqual(result, portable_operation.UNKNOWN)
                        self.assertFalse(list(folder.glob("*.done.json")))
        self.assertFalse((self.tools / "unexpected").exists())
        self.assertEqual((self.tools / "checks").read_text().splitlines(), [m for m in modes for _ in range(2)])
        self.assertEqual((self.tools / "installs").read_text().splitlines(), ["kodex-trust-manager"] * (len(modes) * 2))

    def certificates(self):
        # Временная копия отличается только хешем локальной модели архива Helm.
        release = self.root / "release"
        scripts = release / "tools/install"
        scripts.mkdir(parents=True)
        for name in ("bootstrap-cert-manager.sh", "target_kubectl.py", "load-env.sh"):
            shutil.copy(panel.INSTALL.parent / "tools/install" / name, scripts)
        installer = shutil.copy(panel.INSTALL, release)
        lock = json.loads((panel.INSTALL.parent / "tools/install/components.lock.json").read_bytes())
        cert, = [c for c in lock["charts"] if c["name"] == "cert-manager"]
        cert["sha256"] = hashlib.sha256(b"fixture-chart").hexdigest()
        (scripts / "components.lock.json").write_text(json.dumps(lock))
        for command in ("jq", "sha256sum", "find"):
            (self.tools / command).symlink_to(shutil.which(command, path=os.defpath))
        # Проигрываем только последнюю попытку ожидания Ready.
        seq = self.tools / "seq"
        seq.write_text('#!/bin/bash\n[[ "$*" == "1 60" ]] && echo 60\n')
        seq.chmod(0o700)
        (self.tools / "helm").symlink_to(self.tools / "kubectl")
        self.values.update(ACME_EMAIL="issuer@fixture.invalid", INGRESS_CLASS="ingress-fixture")
        valid = self.file("acme", "")
        self.env.update(HELM_KUBECONTEXT="other", HELM_KUBEAPISERVER="https://other.invalid")
        with patch.object(panel, "INSTALL", Path(installer)):
            self.fill("Файл .kodex-env (0600)", valid)
            for mode in ("ready", "foreign", "old"):
                with self.subTest(mode=mode):
                    (self.tools / "mode").write_text(mode)
                    folder = self.root / mode
                    folder.mkdir(mode=0o700)
                    self.fill("Личный каталог журнала (0700)", folder)
                    direct = self.console("cert-manager", valid, apply=True)
                    if mode == "ready":
                        self.assertEqual(direct.returncode, 0)
                    else:
                        self.assertNotEqual(direct.returncode, 0)
                        self.assertIn(b"ACME ClusterIssuer is not ready", direct.stderr)
                    issued = (self.tools / "issuer").read_bytes()
                    self.assertEqual(json.loads(issued)["spec"]["acme"]["email"], self.values["ACME_EMAIL"])
                    (self.tools / "issuer").unlink()
                    self.assertIn("Компоненты", self.operation("plan"))
                    result = self.operation("apply", "ok")
                    self.assertEqual(issued, (self.tools / "issuer").read_bytes())
                    if mode == "ready":
                        self.assertIn("Установщик завершил", result)
                        done, = folder.glob("*.done.json")
                        self.assertEqual(json.loads(done.read_bytes())["state"], "VERIFIED")
                    else:
                        self.assertEqual(result, portable_operation.UNKNOWN)
                        self.assertFalse(list(folder.glob("*.done.json")))
        self.assertFalse((self.tools / "unexpected").exists())
        self.assertEqual((self.tools / "installs").read_text().splitlines(), ["cert-manager"] * 6)


for component in CASES:
    setattr(ComponentEquivalence, "test_" + component.replace("-", "_"),
            lambda self, key=component: self.check(key))
