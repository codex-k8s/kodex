"""Проверки CLI, профилей и безопасного повторного запуска мастера."""

from contextlib import nullcontext, redirect_stderr, redirect_stdout
import copy
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import call, patch

import yaml

import portable_preflight as native_preflight
import portable_wizard as wizard
import portable_desktop as desktop
from deployment_profile import transform
from portable_preflight import summarize_resources
from test_deployment_profile import BUNDLED, EXTERNAL


NAMESPACE = "12345678-1000-4000-8000-0123456789ab"
CLUSTER = "12345678-2000-4000-8000-0123456789ab"
TARGET = {"clusterUID": CLUSTER, "namespaceUID": NAMESPACE, "hasInstallation": False,
          "kubeconfigSHA256": "a" * 64, "resolvedKubeconfigSHA256": "b" * 64, "oidcCASHA256": None}
STORAGE = {"classes": [], "usesDefaultClass": False, "usesStaticVolumes": False}
HEADS = {"control-plane": 1, "internal-rpc-authority": 2, "email-bridge": 3}


class WizardTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        render = subprocess.run(["kubectl", "kustomize", str(wizard.ROOT / "deploy/k8s/profiles/web-only")],
                                capture_output=True, check=True, text=True, timeout=60)
        cls.resources = [item for item in yaml.safe_load_all(
            render.stdout.replace("__KODEX_PUBLIC_HOST__", "app.example.invalid")) if item is not None]

    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name)
        self.config = {"schema": wizard.FORMAT, "identity": "bundled", "tls": "managed", "context": "fixture",
                       "kubeconfig": str(self.state / "kubeconfig"), "render": str(self.state / "candidate.yaml"),
                       "render_sha256": "f" * 64}
        self.candidate = {"status": "PLANNED", "sourceSHA": "1" * 40, "schemaHeads": HEADS, "storage": STORAGE,
                          "releaseLockSHA256": "1" * 64, "renderSHA256": self.config["render_sha256"],
                          "images": ["example.invalid/kodex/runtime@sha256:" + "a" * 64]}

    def stage_contexts(self, path, current, *names):
        wizard.write_json(path, {
            "apiVersion": "v1", "kind": "Config", "current-context": current,
            "clusters": [{"name": "synthetic", "cluster": {"server": "https://127.0.0.1:9"}}],
            "users": [{"name": "synthetic", "user": {"token": "synthetic"}}],
            "contexts": [{"name": name, "context": {"cluster": "synthetic", "user": "synthetic"}} for name in names],
        })

    def profiled_resources(self, identity, tls):
        profile = {"version": 1, "identity": copy.deepcopy((BUNDLED if identity == "bundled" else EXTERNAL)["identity"]),
                   "public_tls": copy.deepcopy((BUNDLED if tls == "managed" else EXTERNAL)["public_tls"])}
        result = transform(self.resources, profile, "app.example.invalid")
        result[-1]["data"].update({"source.sha": self.candidate["sourceSHA"], "release-lock.sha256": "1" * 64,
                                  "schema-heads.json": json.dumps(HEADS)})
        return result

    def stage_render(self, identity, tls, *, resources=None):
        if resources is None:
            resources = self.profiled_resources(identity, tls)
        raw = yaml.dump_all(resources, Dumper=getattr(yaml, "CSafeDumper", yaml.SafeDumper)).encode()
        Path(self.config["render"]).write_bytes(raw)
        return self.config | {"identity": identity, "tls": tls, "render_sha256": wizard.checksum(raw)} | (
            {"oidc_ca_file": str(self.state / "ca.pem")} if identity == "external" else {}) | (
            {"ingress_namespace": "ingress", "ingress_deployment": "controller", "ingress_service": "ingress"}
            if tls == "external" else {})

    def plan_cli(self, config, name):
        config_path = self.state / name
        config_path.touch(mode=0o600)
        config_path.write_text(json.dumps(config))
        return self.run_cli(self.state, "--config", str(config_path), "--phase", "plan")

    def run_cli(self, state, *options):
        return subprocess.run([str(wizard.ROOT / "install.sh"), "--portable-wizard",
                               "--state-directory", str(state), *options],
                              capture_output=True, text=True, timeout=90)

    def saved_preflight(self, **overrides):
        receipt = {"schema": wizard.PREFLIGHT_FORMAT, "configuration": self.config, "target": TARGET,
                   "plan": self.candidate, "preflight": {"storageClasses": [], "defaultStorageClass": None, "storageClassUIDs": {},
                                                         "volumeProvisioning": "NOT_RUN", "installationDryRun": "PASS"}} | overrides
        wizard.write_json(self.state / "preflight.json", receipt)
        (self.state / "preflight.json").chmod(0o600)

    def saved_interrupted_installation(self, **overrides):
        self.saved_preflight(target=TARGET | {"namespaceUID": None})
        preimage = self.state / "preimage"
        preimage.mkdir(mode=0o700)
        marker = preimage / "apply-started.sha256"
        marker.touch(mode=0o600)
        marker.write_text(self.config["render_sha256"] + "\n")
        timestamp = "2026-01-01T00:00:00Z"
        completion = {"schema": wizard.bootstrap_completion.SCHEMA, "origin": "LIVE_CAPTURE",
                      "cluster_uid": CLUSTER, "namespace_uid": NAMESPACE, "created_at": timestamp, "evidence": {},
                      "jobs": [{"name": name, "job_uid": CLUSTER, "desired_sha256": "a" * 64,
                                "observed_seal": "b" * 64, "completion_time": timestamp}
                               for name in wizard.bootstrap_completion.JOBS]} | overrides
        path = preimage / "bootstrap-completion.json"
        wizard.write_json(path, completion)
        return path, wizard.checksum(path.read_bytes())

    def test_four_profiles_through_shell_plan_without_a_kubeconfig(self):
        for identity in wizard.IDENTITY:
            for tls in wizard.TLS:
                with self.subTest(identity=identity, tls=tls):
                    result = self.plan_cli(self.stage_render(identity, tls), f"{identity}-{tls}.json")
                    if result.returncode:
                        logs = [file.read_text()[-1200:] for file in self.state.glob("plan-*.log")]
                        self.fail((result.stderr, logs))
                    summary = json.loads(result.stdout)
                    self.assertEqual((summary["identityMode"], summary["publicTLSMode"]), (identity, tls))
                    self.assertEqual(summary["schemaHeads"], HEADS)
                    self.assertTrue(summary["images"])
                    self.assertTrue(summary["storage"]["usesDefaultClass"])
        self.assertFalse((self.state / "preimage").exists())

    def test_rejects_retired_render_before_reading_cluster(self):
        # Профиль меняется при согласованном дайджесте. Любая попытка доступа
        # к кластеру фиксируется заглушкой, в том числе при прямом apply.
        resources = self.profiled_resources("bundled", "managed")
        for item in resources:
            labels = item["metadata"].get("labels", {})
            if "kodex.dev/profile" in labels:
                labels["kodex.dev/profile"] = "web-with-mattermost"
        marker = self.state / "access"
        stub = self.state / "kubectl"
        stub.write_text('#!/bin/sh\n: >"$HOME/access"\nexit 1\n')
        stub.chmod(0o700)
        raw = yaml.dump_all(resources, Dumper=getattr(yaml, "CSafeDumper", yaml.SafeDumper)).encode()
        Path(self.config["render"]).write_bytes(raw)
        for mode in ("preflight-install", "apply", "preflight", "readback"):
            with self.subTest(mode=mode):
                result = subprocess.run([wizard.ROOT / "install.sh", "--portable-release", "--mode", mode,
                                         "--context", "fixture", "--render", self.config["render"],
                                         "--render-sha256", wizard.checksum(raw)], timeout=90, capture_output=True,
                                        env={"HOME": str(self.state), "PATH": str(self.state) + os.pathsep + os.environ["PATH"]})
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(marker.exists())
                self.assertIn(b"INSTALL_TARGET_PROFILE_REJECTED", result.stderr)

    def stage_signed_fork(self, identity, tls):
        import test_verified_installed_release as publisher

        issuer = publisher.VerifiedInstalledReleaseTest()
        self.addCleanup(issuer.doCleanups)
        issuer.setUp()
        tag, repo = "v0.1.0-beta.2", "example-org/kodex-fork"
        issuer.signed(tag, repo)
        issuer.assets.chmod(0o700)
        for file in issuer.assets.iterdir():
            file.chmod(0o600)
        profile = dict(schema="kodex.update-source/v1", repository=repo, channel="rc",
                       signerSHA256=issuer.signer, publicKey=str(issuer.public), gitTokenFile=str(issuer.root / "git"),
                       sourceRegistry=publisher.REGISTRY["push"], nodePull=publisher.REGISTRY["node_pull"],
                       repositoryPrefix=publisher.REGISTRY["repository_prefix"])
        source = issuer.root / "source.json"
        wizard.write_json(source, profile)
        resources = self.profiled_resources(identity, tls)
        for key in ("source.sha", "release-lock.sha256", "schema-heads.json"):
            resources[-1]["data"][key] = issuer.resources[0]["data"][key]
        for item in resources:
            if item["kind"] not in ("Deployment", "DaemonSet", "StatefulSet", "CronJob", "Job"):
                continue
            spec = item["spec"]
            if item["kind"] == "CronJob":
                spec = spec["jobTemplate"]["spec"]
            pod = spec["template"]["spec"]
            for container in (*pod.get("initContainers", []), *pod["containers"]):
                name = container["image"].split("@")[0].split("/")[-1]
                if name == "image-admission-tools":
                    name = "admission-tools"
                if name in issuer.refs or name == "admission-tools":
                    container["image"] = issuer.ref(name)
        config = self.stage_render(identity, tls, resources=resources)
        config.update(signed_tag=tag, signed_bundle=str(issuer.assets), source_profile=str(source))
        return config, issuer

    def test_signed_fork_survives_portable_restore_without_transferring_trust_files(self):
        config, issuer = self.stage_signed_fork("external", "external")
        tag, source = config["signed_tag"], Path(config["source_profile"])
        profile = wizard.read_json(source)
        plan = self.plan_cli(config, "fork.json")
        self.assertEqual(plan.returncode, 0, plan.stderr)
        self.assertEqual(json.loads(plan.stdout)["releaseLockSHA256"], issuer.lock_sha)
        config = wizard.validate(config)
        wizard.export_profile(config, self.state)
        archive = self.state / "portable-profile.json"
        portable = wizard.read_portable_profile(archive)
        self.assertEqual(portable["signed_tag"], tag)
        self.assertNotIn(str(issuer.root), archive.read_text())
        self.assertNotIn(str(self.state), archive.read_text())
        target = self.state / "restored"
        target.mkdir(mode=0o700)
        public = target / "public.pem"
        public.write_bytes(issuer.public.read_bytes())
        moved = target / "source.json"
        wizard.write_json(moved, profile | {"publicKey": str(public), "gitTokenFile": str(target / "git")})
        local = {key: config[key] for key in wizard.TARGET_FIELDS | wizard.TARGET_OPTIONAL if key in config}
        local.update(source_profile=str(moved), signed_bundle=str(issuer.assets), context="second")
        with self.assertRaisesRegex(wizard.Rejected, "SIGNED_RELEASE_REQUIRED"):
            wizard.restore_profile(portable, {key: value for key, value in local.items() if key != "source_profile"}, target)
        with self.assertRaisesRegex(wizard.Rejected, "RELEASE_SOURCE_CHANGED"):
            wizard.restore_profile(portable | {"issuer_sha256": "0" * 64}, local, target)
        self.assertFalse((target / "installation.json").exists())
        wizard.restore_profile(portable, local, target)
        restored = wizard.read_json(target / "installation.json")
        self.assertEqual(restored["signed_tag"], tag)
        self.assertEqual(restored["source_profile_sha256"], wizard.checksum(moved.read_bytes()))
        self.assertNotEqual(config["source_profile_sha256"], restored["source_profile_sha256"])
        for mode in ("preflight-install", "apply", "readback", "resume-plan", "resume"):
            with self.subTest(mode=mode):
                completion = (target / "proof", "a" * 64) if mode in wizard.RESUME_MODES else None
                argv = wizard.installation_command(restored, mode, target, target=TARGET, completion=completion)
                for key in ("signed_tag", "signed_bundle", "source_profile", "source_profile_sha256"):
                    self.assertEqual(argv[argv.index("--" + key.replace("_", "-")) + 1], restored[key])
        # Даже корректно подписанная ведомость не разрешает подмену образа в рендере.
        raw = Path(config["render"]).read_bytes()
        modified = raw.replace(issuer.refs["control-plane"].encode(), issuer.refs["runtime-controller"].encode())
        self.assertNotEqual(modified, raw)
        Path(config["render"]).write_bytes(modified)
        with self.assertRaisesRegex(wizard.Rejected, "SIGNED_RELEASE_REJECTED"):
            wizard.plan(config | {"render_sha256": wizard.checksum(modified)}, target)
        Path(config["render"]).write_bytes(raw)
        Path(config["kubeconfig"]).touch(mode=0o600)
        moved.write_bytes(source.read_bytes())
        with self.assertRaisesRegex(wizard.Rejected, "RELEASE_SOURCE_CHANGED"):
            wizard.validate(restored)
        # Изменение после чтения настроек отклоняет и сам исполнитель до обращения к Git и цели.
        argv = wizard.installation_command(restored, "preflight-install", target, target=TARGET)
        result = subprocess.run(argv, capture_output=True, timeout=15, env=wizard.connection_environment())
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"UPDATE_SOURCE_CHANGED", result.stderr)

    def test_signed_plan_rejects_unlisted_migration_image_before_export(self):
        config, issuer = self.stage_signed_fork("bundled", "managed")
        resources = list(wizard.safe_render_documents(wizard.verified_render(config)))
        job = wizard.bootstrap_completion.desired_jobs(resources)["control-plane-migrate"]
        migrate, = job["spec"]["template"]["spec"]["containers"]
        self.assertEqual(migrate["image"], issuer.refs["control-plane"])
        migrate["image"] = migrate["image"].partition("@")[0] + "@sha256:" + "d" * 64
        changed = config | self.stage_render("bundled", "managed", resources=resources)
        result = self.plan_cli(changed, "invalid-job.json")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("SIGNED_RELEASE_REJECTED", result.stderr)
        with self.assertRaisesRegex(wizard.Rejected, "^SIGNED_RELEASE_REJECTED$"):
            wizard.export_profile(wizard.validate(changed), self.state)
        self.assertFalse((self.state / "portable-profile.json").exists())

    def test_signed_queue_upgrade_checks_tag_and_rejoins_without_repeating_the_write(self):
        from test_installation_parked_queue import InstallerTests

        config, issuer = self.stage_signed_fork("external", "external")
        config = wizard.validate(config)
        git_file = issuer.root / "git"
        git_file.write_text("synthetic")
        git_file.chmod(0o600)
        # Перехватываем только запрос тега. Локальный комплект проверяют штатные Node, Python и shell.
        transport = issuer.root / "transport.mjs"
        transport.write_text("""
import assert from "node:assert/strict";
globalThis.fetch = async (url, options) => {
  const tag = "v0.1.0-beta.2";
  assert.equal(String(url), "https://api.github.com/repos/example-org/kodex-fork/git/ref/tags/" + tag);
  assert.equal(options.headers.authorization, "Bearer synthetic");
  return Response.json({ ref: "refs/tags/" + tag, object: { type: "commit", sha: process.env.TEST_REF } });
};
""")
        environment = {"NODE_OPTIONS": "--import=" + transport.as_uri(), "TEST_REF": "b" * 40}
        for drift in (True, False):
            with self.subTest(drift=drift), tempfile.TemporaryDirectory() as temporary:
                if not drift:
                    environment["TEST_REF"] = "a" * 40
                with patch.dict(os.environ, environment):
                    invoke, preimage, receipt = InstallerTests().installer_fixture(
                        Path(temporary), interruption="after-upgrade", signed=config)
                result, calls = invoke(wizard_upgrade=True)
                if drift:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("UPDATE_TAG_SOURCE_MISMATCH", result.stderr)
                    self.assertEqual(calls, [])
                    self.assertFalse(preimage.exists())
                    continue
                self.assertEqual(result.returncode, 75, result.stderr)
                self.assertEqual(calls.count("deploy:upgrade"), 1)
                self.assertEqual((preimage / "parked-queue.json").read_bytes(), receipt.read_bytes())
                self.assertEqual((preimage / "candidate-render.yaml").read_bytes(), Path(config["render"]).read_bytes())
                receipt.unlink()
                result, calls = invoke("readback", recover=True, wizard_readback=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, ["queue:verify", "deploy:readback", "queue:verify"])
                self.assertIn("PARKED_QUEUE_VERIFIED", result.stdout)

    def test_desktop_and_cli_plan_the_same_release(self):
        config = self.stage_render("bundled", "managed")
        cli = self.plan_cli(config, "profile.json")
        self.assertEqual(cli.returncode, 0)
        review = desktop.execute("plan", dict(state=str(self.state), config=str(self.state / "profile.json")))
        plan = json.loads(cli.stdout)
        for key in ("renderSHA256", "sourceSHA"):
            self.assertIn(plan[key], review.summary)
        self.assertIn(f"Образы  {len(plan['images'])}", review.summary)
        self.assertFalse((self.state / "preimage").exists())
        self.assertNotIn(config["kubeconfig"], review.summary)

    def test_portable_profile_restores_four_topologies_with_new_operator_paths(self):
        for identity in wizard.IDENTITY:
            for tls in wizard.TLS:
                with self.subTest(identity=identity, tls=tls):
                    config = self.stage_render(identity, tls)
                    source_state = self.state / f"source-{identity}-{tls}"
                    source_state.mkdir(mode=0o700)
                    wizard.write_json(source_state / "installation.json", config)
                    # Полный CLI-прогон охватывает оба внешних источника. Все четыре
                    # комбинации уже проходят штатный plan в отдельном тесте.
                    cli_round_trip = identity == "external" and tls == "external"
                    candidate = self.candidate | {
                        "renderSHA256": config["render_sha256"], "releaseLockSHA256": "1" * 64,
                    }
                    if cli_round_trip:
                        exported = self.run_cli(source_state, "--config", str(source_state / "installation.json"),
                                                "--phase", "export-profile")
                        self.assertEqual(exported.returncode, 0, exported.stderr)
                    else:
                        with patch.object(wizard, "plan", return_value=candidate):
                            wizard.export_profile(wizard.render_options(config), source_state)
                    archive = source_state / "portable-profile.json"
                    profile = wizard.read_portable_profile(archive)
                    self.assertEqual(profile["options"], {key: choices[0] for key, choices in wizard.OPTIONS.items()})
                    self.assertEqual((profile["identity"], profile["tls"]), (identity, tls))
                    self.assertEqual(profile["render_sha256"], config["render_sha256"])
                    self.assertEqual(profile["source_sha"], self.candidate["sourceSHA"])
                    self.assertEqual(set(profile), wizard.PORTABLE_FIELDS)
                    self.assertNotIn(str(self.state), archive.read_text())
                    self.assertEqual(archive.stat().st_mode & 0o777, 0o600)

                    restored_state = self.state / f"restored-{identity}-{tls}"
                    restored_state.mkdir(mode=0o700)
                    render = restored_state / "render.yaml"
                    render.write_bytes(Path(config["render"]).read_bytes())
                    local = {"render": str(render), "kubeconfig": str(restored_state / "new-kubeconfig"),
                             "context": "new-context"}
                    if identity == "external":
                        local["oidc_ca_file"] = str(restored_state / "new-ca.pem")
                    if tls == "external":
                        local.update(ingress_namespace="new-ingress", ingress_deployment="new-controller",
                                     ingress_service="new-service")
                    else:
                        local["tls_ipv4"] = "192.0.2.18"
                    wizard.write_json(restored_state / "target.json", local)
                    if cli_round_trip:
                        restored = self.run_cli(restored_state, "--portable-profile", str(archive), "--target-inputs",
                                                str(restored_state / "target.json"), "--phase", "restore-profile")
                        self.assertEqual(restored.returncode, 0, restored.stderr)
                    else:
                        with patch.object(wizard, "plan", return_value=candidate):
                            wizard.restore_profile(profile, local, restored_state)
                    saved = wizard.read_json(restored_state / "installation.json")
                    self.assertEqual(saved, {"schema": wizard.FORMAT, "identity": identity, "tls": tls,
                                             "render_sha256": config["render_sha256"], **profile["options"], **local})
                    self.assertFalse((restored_state / "preflight.json").exists())
                    self.assertFalse((restored_state / "preimage").exists())

    def test_portable_profile_rejects_unknown_fields_mutated_render_and_release_drift(self):
        config = self.stage_render("bundled", "managed")
        local = {key: config[key] for key in wizard.TARGET_FIELDS}
        candidate = self.candidate | {"renderSHA256": config["render_sha256"], "releaseLockSHA256": "1" * 64}
        profile = wizard.portable_profile_for(config, candidate)
        archive = self.state / "portable.json"
        wizard.write_json(archive, profile | {"kubeconfig": "fixture-local-path"})
        with self.assertRaisesRegex(wizard.Rejected, "PORTABLE_PROFILE_REJECTED"):
            wizard.read_portable_profile(archive)
        with self.assertRaisesRegex(wizard.Rejected, "PORTABLE_TARGET_INPUTS_REJECTED"):
            wizard.restore_profile(profile, local | {"render_sha256": config["render_sha256"]}, self.state)
        with self.assertRaisesRegex(wizard.Rejected, "RENDER_DIGEST_MISMATCH"):
            wizard.restore_profile(profile | {"render_sha256": "0" * 64}, local, self.state)
        with patch.object(wizard, "plan", return_value=candidate | {"releaseLockSHA256": "2" * 64}):
            with self.assertRaisesRegex(wizard.Rejected, "PORTABLE_PROFILE_PLAN_MISMATCH"):
                wizard.restore_profile(profile, local, self.state)
        with patch.object(wizard, "plan", return_value=candidate | {"sourceSHA": "2" * 40}), \
             patch.object(wizard, "target_state") as target:
            with self.assertRaisesRegex(wizard.Rejected, "PORTABLE_PROFILE_PLAN_MISMATCH"):
                wizard.preflight(config, self.state, portable_profile=profile)
            target.assert_not_called()
        self.assertFalse((self.state / "installation.json").exists())
        self.assertFalse((self.state / "preflight.json").exists())

    def test_interactive_plan_exports_profile_without_applying_and_reuses_the_same_file(self):
        candidate = self.candidate | {
            "renderSHA256": self.config["render_sha256"], "releaseLockSHA256": "1" * 64, "images": [],
        }
        self.saved_preflight(plan=candidate)
        output = io.StringIO()
        with patch.object(wizard, "render_options", return_value=self.config), \
             patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "plan", return_value=candidate), \
             patch.object(wizard, "reconcile") as apply, \
             patch.object(wizard, "ask", side_effect=["+", "+", "fixtuer", ""]), redirect_stdout(output):
            self.assertEqual(wizard.interactive(self.config, self.state), {"status": "PLANNED"})
        apply.assert_not_called()
        archive = self.state / "portable-profile.json"
        self.assertEqual(wizard.read_portable_profile(archive), wizard.portable_profile_for(self.config, candidate))
        self.assertEqual(archive.stat().st_mode & 0o777, 0o600)
        self.assertIn(str(self.state / "preflight.json"), output.getvalue())
        self.assertEqual(output.getvalue().count(str(archive)), 2)
        self.assertIn("Имя не совпало", output.getvalue())
        saved = archive.read_bytes()
        with patch.object(wizard, "plan", return_value=candidate | {"sourceSHA": "2" * 40}):
            with self.assertRaisesRegex(wizard.Rejected, "PORTABLE_PROFILE_EXPORT_CONFLICT"):
                wizard.export_profile(self.config, self.state)
        self.assertEqual(archive.read_bytes(), saved)

    def test_interactive_installed_menu_retries_invalid_choice(self):
        self.saved_preflight()
        result = {"status": "READ_BACK"}
        output = io.StringIO()
        with patch.object(wizard, "render_options", return_value=self.config), \
             patch.object(wizard, "load_preflight") as load, \
             patch.object(wizard, "show_receipt"), \
             patch.object(wizard, "target_state", return_value=TARGET | {"hasInstallation": True}), \
             patch.object(wizard, "ask", side_effect=["2", "1"]), \
             patch.object(wizard, "check_installed", return_value=result) as readback, \
             patch.object(wizard, "reconcile") as apply, redirect_stdout(output):
            self.assertEqual(wizard.interactive(self.config, self.state), result)
        load.assert_called_once_with(self.config, self.state)
        readback.assert_called_once_with(self.config, self.state)
        apply.assert_not_called()
        self.assertIn("Введите номер из списка", output.getvalue())

    def test_interactive_resume_retries_menu_and_context_before_continuing(self):
        self.saved_interrupted_installation()
        proof = {"status": wizard.RESUME_READY}
        result = {"status": "RESUMED_AND_READ_BACK"}
        for confirmation, expected in (("", proof), (self.config["context"], result)):
            with self.subTest(confirmation=confirmation):
                output = io.StringIO()
                with patch.object(wizard, "render_options", return_value=self.config), \
                     patch.object(wizard, "load_preflight") as load, \
                     patch.object(wizard, "show_receipt"), \
                     patch.object(wizard, "ask", side_effect=["3", "2", "fixtuer", confirmation]), \
                     patch.object(wizard, "resume_installation", side_effect=[proof, result]) as resume, \
                     patch.object(wizard, "reconcile") as apply, redirect_stdout(output):
                    self.assertEqual(wizard.interactive(self.config, self.state), expected)
                expected_calls = [call(self.config, self.state, check_only=True)]
                if confirmation:
                    expected_calls.append(call(self.config, self.state))
                self.assertEqual(resume.call_args_list, expected_calls)
                load.assert_called_once_with(self.config, self.state)
                apply.assert_not_called()
                self.assertIn("Введите номер из списка", output.getvalue())
                self.assertIn("Имя не совпало", output.getvalue())

    def test_portable_restore_collects_only_target_specific_inputs(self):
        config = self.stage_render("external", "external")
        candidate = self.candidate | {"renderSHA256": config["render_sha256"], "releaseLockSHA256": "1" * 64}
        profile = wizard.portable_profile_for(config, candidate)
        different = self.state / "different-render.yaml"
        different.write_text("kind: List\n")
        self.stage_contexts(Path(config["kubeconfig"]), "default", "default", "disposable")
        Path(config["oidc_ca_file"]).touch(mode=0o600)
        answers = [str(different), config["render"], "relative-kubeconfig", config["kubeconfig"],
                   "disposable", str(self.state / "missing-ca.pem"), config["oidc_ca_file"],
                   "our-ingress", "our-controller", "our-service"]
        with patch.object(wizard, "ask", side_effect=answers) as ask, \
             patch.object(wizard, "choose") as choose, patch("builtins.print") as output:
            restored = wizard.collect(profile)
            choose.assert_not_called()
            self.assertEqual(ask.call_count, len(answers))
            self.assertTrue(any("сохранённой в профиле" in call.args[0] for call in output.call_args_list))
            output.assert_any_call(wizard.CONNECTION_FILE_HELP["KUBECONFIG_FILE_UNAVAILABLE"])
            output.assert_any_call(wizard.CONNECTION_FILE_HELP["OIDC_CA_FILE_UNAVAILABLE"])
        expected = config | {"context": "disposable", "ingress_namespace": "our-ingress",
                             "ingress_deployment": "our-controller", "ingress_service": "our-service",
                             **profile["options"]}
        self.assertEqual(restored, expected)

    def test_interactive_render_correction_preserves_identity_and_tls_selection(self):
        wrong = self.state / "wrong-render.yaml"
        wrong.write_text("kind: List\n")
        render = self.state / "render-fixture.yaml"
        render.write_text("kind: List\nitems: []\n")
        digest = wizard.checksum(render.read_bytes())
        kubeconfig = self.state / "kubeconfig-fixture"
        self.stage_contexts(kubeconfig, "disposable", "disposable")
        public_kubeconfig = self.state / "public-kubeconfig-fixture"
        public_kubeconfig.touch(mode=0o600)
        public_kubeconfig.chmod(0o644)
        answers = [str(self.state / "missing.yaml"), str(wrong), "wrong", digest, "",
                   str(render), digest, str(public_kubeconfig), str(kubeconfig), "disposable", "", ""]
        with patch.object(wizard, "ask", side_effect=answers) as ask, \
             patch.object(wizard, "choose", side_effect=["bundled", "managed"]) as choose, \
             patch.object(wizard, "installer") as installer, patch("builtins.print") as output:
            config = wizard.collect()
            self.assertEqual(ask.call_count, len(answers))
            self.assertEqual(choose.call_count, 2)
            installer.assert_not_called()
            output.assert_any_call(wizard.CONNECTION_FILE_HELP["KUBECONFIG_FILE_UNAVAILABLE"])
        self.assertEqual(config, {
            "schema": wizard.FORMAT, "identity": "bundled", "tls": "managed", "context": "disposable",
            "kubeconfig": str(kubeconfig), "render": str(render), "render_sha256": digest,
        })
        messages = [call.args[0] for call in output.call_args_list]
        self.assertTrue(any("файл render.yaml недоступен" in message.lower() for message in messages))
        self.assertTrue(any("64 строчных шестнадцатеричных" in message for message in messages))
        self.assertTrue(any("отличается от суммы файла" in message for message in messages))

    def test_interactive_context_selection_retries_and_uses_current_context(self):
        malformed = self.state / "malformed"
        malformed.touch(mode=0o600)
        malformed.write_text("invalid: [")
        empty = self.state / "empty"
        self.stage_contexts(empty, "")
        kubeconfig = Path(self.config["kubeconfig"])
        unsafe_name = "bad\x1b[2J\x00extra"
        self.stage_contexts(kubeconfig, "fixture", "alternate", "fixture", unsafe_name)
        answers = [str(malformed), str(empty), str(kubeconfig), "fixutre", ""]
        with patch.object(wizard, "ask", side_effect=answers) as ask, patch("builtins.print") as output:
            target = wizard.collect_kubernetes_target()
        self.assertEqual(target, {"context": "fixture", "kubeconfig": str(kubeconfig)})
        self.assertEqual(ask.call_args_list, [call("Абсолютный путь к kubeconfig")] * 3 +
                         [call("Имя контекста Kubernetes (Enter — fixture)")] * 2)
        output.assert_any_call("  alternate")
        output.assert_any_call("  fixture")
        output.assert_any_call("Контекст с таким именем отсутствует в выбранном kubeconfig.")
        self.assertFalse(any("extra" in item.args[0] for item in output.call_args_list))

    def test_interactive_context_without_valid_current_requires_an_explicit_choice(self):
        kubeconfig = Path(self.config["kubeconfig"])
        self.stage_contexts(kubeconfig, "missing", "alternate")
        with patch.object(wizard, "ask", side_effect=[str(kubeconfig), "", "alternate"]) as ask, patch("builtins.print"):
            target = wizard.collect_kubernetes_target()
        self.assertEqual(target["context"], "alternate")
        self.assertEqual(ask.call_args_list[1:], [call("Имя контекста Kubernetes")] * 2)

    def test_tampered_render_and_wrong_profile_rejected(self):
        valid = self.stage_render("bundled", "managed")
        denied = self.plan_cli(valid | {"render_sha256": "0" * 64}, "wrong-digest.json")
        self.assertIn("RENDER_DIGEST_MISMATCH", denied.stderr)
        denied = self.plan_cli(valid | {"identity": "external", "oidc_ca_file": str(self.state / "ca")}, "wrong-topology.json")
        self.assertIn("SELECTED_PROFILE_DIFFERS_FROM_RENDER", denied.stderr)
        self.assertFalse((self.state / "preflight.json").exists())

    def test_missing_storage_rejected_and_latest_default_selected(self):
        storage_class = {"metadata": {"name": "fixture", "uid": NAMESPACE, "creationTimestamp": "2026-01-01T00:00:00Z", "annotations": {
            "storageclass.kubernetes.io/is-default-class": "true"}}}
        with patch.object(wizard, "kubectl", return_value={"items": [storage_class]}):
            mode = STORAGE | {"usesDefaultClass": True}
            self.assertEqual(wizard.read_storage_classes(self.config, mode)["defaultStorageClass"], "fixture")
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_CLASS_MISSING"):
                wizard.read_storage_classes(self.config, mode | {"classes": ["absent"]})
        other = copy.deepcopy(storage_class)
        other["metadata"]["name"] = "other"
        other["metadata"]["uid"] = CLUSTER
        other["metadata"]["creationTimestamp"] = "2026-01-02T00:00:00Z"
        with patch.object(wizard, "kubectl", return_value={"items": [storage_class, other]}):
            self.assertEqual(wizard.read_storage_classes(self.config, mode)["defaultStorageClass"], "other")

    def test_storage_details_cover_only_pinned_explicit_and_default_classes(self):
        def storage_class(name, uid, **details):
            is_default = name == "standard"
            return {"metadata": {
                "name": name, "uid": uid,
                "creationTimestamp": "2026-01-01T00:00:00Z",
                "annotations": {"storageclass.kubernetes.io/is-default-class": str(is_default).lower()},
            }, **details}

        immediate = storage_class("fast", CLUSTER, provisioner="example.invalid/csi")
        wait_for_pod = storage_class("standard", NAMESPACE, provisioner="example.invalid/csi",
                                     reclaimPolicy="Retain", volumeBindingMode="WaitForFirstConsumer")
        unused = storage_class("unrelated", "unused")
        with patch.object(wizard, "kubectl", return_value={"items": [immediate, wait_for_pod, unused]}) as read:
            actual = wizard.read_storage_classes(self.config, {
                "classes": ["fast"], "usesDefaultClass": True, "usesStaticVolumes": False,
            })
        read.assert_called_once_with(self.config, "get", "storageclasses", "-o", "json")
        self.assertEqual(actual["storageClassUIDs"], {"fast": CLUSTER, "standard": NAMESPACE})
        self.assertEqual(actual["storageClassDetails"], {
            "fast": {"bindingMode": "Immediate", "provisioner": "example.invalid/csi", "reclaimPolicy": "Delete"},
            "standard": {"bindingMode": "WaitForFirstConsumer", "provisioner": "example.invalid/csi", "reclaimPolicy": "Retain"},
        })
        self.assertEqual(actual["volumeProvisioning"], "NOT_RUN")

    def test_legacy_storage_receipt_checks_uid_and_new_receipt_checks_details(self):
        legacy = {"storageClasses": ["fast"], "defaultStorageClass": None,
                  "storageClassUIDs": {"fast": CLUSTER}, "volumeProvisioning": "NOT_RUN"}
        current = legacy | {"storageClassDetails": {
            "fast": {"bindingMode": "Immediate", "provisioner": "example.invalid/csi", "reclaimPolicy": "Delete"},
        }}
        wizard.verify_storage_receipt(legacy, current)
        wizard.verify_storage_receipt(current, current)
        changed = copy.deepcopy(current)
        changed["storageClassDetails"]["fast"]["reclaimPolicy"] = "Retain"
        with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_STORAGE_MISMATCH"):
            wizard.verify_storage_receipt(current, changed)
        with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_STORAGE_MISMATCH"):
            wizard.verify_storage_receipt(legacy, current | {"storageClassUIDs": {"fast": NAMESPACE}})

    def test_plan_uses_kubernetes_storage_class_semantics_for_each_claim_type(self):
        pod_spec = {"containers": [{"image": "example.invalid/fixture:1"}]}
        cases = [
            ({"spec": {}}, STORAGE | {"usesDefaultClass": True}),
            ({"spec": {"storageClassName": None}}, STORAGE | {"usesDefaultClass": True}),
            ({"spec": {"storageClassName": ""}}, STORAGE | {"usesStaticVolumes": True}),
            ({"spec": {"storageClassName": "fast"}}, STORAGE | {"classes": ["fast"]}),
            ({"metadata": {"annotations": {"volume.beta.kubernetes.io/storage-class": "legacy"}},
              "spec": {"storageClassName": "fast"}}, STORAGE | {"classes": ["legacy"]}),
        ]
        for claim, expected in cases:
            resources = [
                claim | {"kind": "PersistentVolumeClaim"},
                {"kind": "StatefulSet", "spec": {"volumeClaimTemplates": [claim], "template": {"spec": pod_spec}}},
                {"kind": "Pod", "spec": pod_spec | {"volumes": [
                    {"name": "scratch", "ephemeral": {"volumeClaimTemplate": claim}},
                ]}},
            ]
            for resource in resources:
                with self.subTest(claim=claim, kind=resource["kind"]):
                    self.assertEqual(summarize_resources([resource])["storage"], expected)

    def test_installation_rejects_external_auth_before_cluster_read_or_installer(self):
        path = Path(self.config["kubeconfig"])
        self.stage_contexts(path, "fixture", "fixture")
        view = wizard.read_json(path)
        key = "STATIC_KUBECONFIG_REQUIRED"
        self.assertIn("встроенным токеном", wizard.failure_help(key))
        self.saved_preflight()
        cases = [
            ("user", "exec", {"apiVersion": "client.authentication.k8s.io/v1", "command": "external",
                              "interactiveMode": "Never"}),
            ("user", "tokenFile", str(self.state / "unused")),
            ("user", "auth-provider", {"name": "external"}),
            ("user", "as", "other"),
            ("cluster", "proxy-url", "https://proxy.invalid"),
        ]
        for section, field, value in cases:
            modified = copy.deepcopy(view)
            modified[section+"s"][0][section][field] = value
            wizard.write_json(path, modified, replace=True)
            with self.subTest(field=field), patch.object(wizard, "kubectl") as read, \
                 patch.object(wizard, "invoke_installer") as install:
                for call, args in (
                    (wizard.target_state, (self.config,)),
                    (wizard.check_storage, (self.config, STORAGE | {"usesDefaultClass": True}, TARGET)),
                    (wizard.check_node_storage, (self.config, TARGET)),
                    (wizard.probe_storage, (self.config, self.state)),
                ):
                    with self.assertRaisesRegex(wizard.Rejected, key):
                        call(*args)
                with self.assertRaisesRegex(wizard.Rejected, key):
                    wizard.installer(self.config, "apply", self.state, target=TARGET)
                read.assert_not_called()
                install.assert_not_called()

    def test_static_installation_uses_minimal_environment_including_storage_probe(self):
        path = Path(self.config["kubeconfig"])
        self.stage_contexts(path, "fixture", "fixture")
        source = wizard.read_json(path)
        source["users"][0]["user"] = {"client-certificate-data": "Y2VydA==", "client-key-data": "a2V5"}
        wizard.write_json(path, source, replace=True)
        with patch.dict(os.environ, KUBERC="/unused", KUBECTL_KUBERC="true", KUBECONFIG="/other",
                        HTTPS_PROXY="https://unused.invalid", KUBERNETES_MASTER="https://unused.invalid"):
            with patch.object(wizard, "namespace_uid", side_effect=[CLUSTER, None]):
                self.assertEqual(wizard.target_state(self.config)["clusterUID"], CLUSTER)
            with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, stdout=b"")) as run:
                wizard.kubectl_bytes(self.config, "config", "view")
                probe = wizard.storage_probe.Kubernetes(self.config, environment=wizard.connection_environment(str(path)))
                probe.get("Pod", "fixture")
                self.assertEqual(run.call_count, 2)
            with patch.object(subprocess, "Popen") as start, redirect_stderr(io.StringIO()):
                start.return_value.__enter__.return_value.wait.return_value = 0
                wizard.invoke_installer(self.config, "readback", self.state, target=TARGET)
                start.assert_called_once()
            for invocation in [*run.call_args_list, start.call_args]:
                env = invocation.kwargs["env"]
                self.assertEqual(env["KUBERC"], "off")
                self.assertEqual(env["KUBECTL_KUBERC"], "false")
                self.assertEqual(env["KUBECONFIG"], str(path))
                self.assertFalse({"HTTPS_PROXY", "KUBERNETES_MASTER"} & env.keys())

    def test_storage_classes_follow_only_verified_snapshot_after_source_change(self):
        path = Path(self.config["kubeconfig"])
        self.stage_contexts(path, "fixture", "fixture")
        with wizard.sealed_connection(self.config) as (pinned, fingerprints):
            flattened = Path(pinned["kubeconfig"]).read_bytes()
        target = TARGET | fingerprints
        expected = STORAGE | {"usesDefaultClass": True}
        calls = []

        def observe(snapshot, *args):
            pinned = Path(snapshot["kubeconfig"])
            self.assertNotEqual(pinned, path)
            self.assertEqual(pinned.read_bytes(), flattened)
            calls.append(pinned)
            if args == ("get", "namespace", "kube-system", "--ignore-not-found", "-o", "json"):
                # Исходный файл меняется между сверкой UID и чтением хранилища.
                path.write_bytes(path.read_bytes() + b"\n")
                return dict(kind="Namespace", metadata=dict(name="kube-system", uid=CLUSTER))
            self.assertEqual(args, ("get", "storageclasses", "-o", "json"))
            return {"items": []}

        with patch.object(wizard, "kubectl", side_effect=observe):
            with self.assertRaisesRegex(wizard.Rejected, "TARGET_CHANGED_DURING_PREFLIGHT"):
                wizard.check_storage(self.config, expected, target | {"clusterUID": NAMESPACE})
            self.assertEqual(len(calls), 1)
            path.write_bytes(path.read_bytes()[:-1])
            wizard.check_storage(self.config, expected, target)
            self.assertEqual(len(calls), 3)
            self.assertEqual(calls[1], calls[2])
            self.assertTrue(all(not path.exists() for path in calls))
            with self.assertRaisesRegex(wizard.Rejected, "CONNECTION_MATERIAL_CHANGED"):
                wizard.check_storage(self.config, expected, target)
            self.saved_preflight(target=target)
            with self.assertRaisesRegex(wizard.Rejected, "STORAGE_PROBE_TARGET_CHANGED"):
                wizard.probe_storage(self.config, self.state)
            self.assertEqual(len(calls), 3)

    def test_node_storage_observes_only_verified_target_and_counts_unknown(self):
        pinned = self.config | {"kubeconfig": str(self.state / "pinned")}
        fingerprints = {key: TARGET[key] for key in ("kubeconfigSHA256", "resolvedKubeconfigSHA256", "oidcCASHA256")}
        def node(*statuses):
            return {"status": {"conditions": [{"type": "DiskPressure", "status": value} for value in statuses]}}

        nodes = {"kind": "List", "items": [node("True"), node("False"), node(), node("Unknown"), node("True", "False")]}
        with patch.object(wizard, "sealed_connection", return_value=nullcontext((pinned, fingerprints))), \
             patch.object(wizard, "namespace_uid", return_value=CLUSTER) as namespace, \
             patch.object(wizard, "kubectl", return_value=nodes) as kubectl:
            self.assertEqual(wizard.check_node_storage(self.config, TARGET),
                             {"nodes": 5, "diskPressure": 1, "unknownDiskPressure": 3})
            namespace.assert_called_once_with(pinned, "kube-system")
            kubectl.assert_called_once_with(pinned, "get", "nodes", "-o", "json")
            kubectl.reset_mock()
            with self.assertRaisesRegex(wizard.Rejected, "CONNECTION_MATERIAL_CHANGED"):
                wizard.check_node_storage(self.config, TARGET | {"kubeconfigSHA256": "mismatch"})
            namespace.return_value = NAMESPACE
            with self.assertRaisesRegex(wizard.Rejected, "TARGET_CHANGED_DURING_PREFLIGHT"):
                wizard.check_node_storage(self.config, TARGET)
            kubectl.assert_not_called()
            namespace.return_value = CLUSTER
            kubectl.side_effect = wizard.Rejected("KUBERNETES_READ_FAILED")
            self.assertIsNone(wizard.check_node_storage(self.config, TARGET))
            kubectl.side_effect = subprocess.TimeoutExpired("kubectl", 16)
            self.assertIsNone(wizard.check_node_storage(self.config, TARGET))

    def test_receipt_distinguishes_named_default_and_static_storage_from_provisioning(self):
        receipt = {"configuration": self.config, "target": TARGET,
                   "plan": self.candidate | {
                       "renderSHA256": "f" * 64, "releaseLockSHA256": "1" * 64, "images": [],
                       "storage": {"classes": ["fast"], "usesDefaultClass": True, "usesStaticVolumes": True},
                   }, "preflight": {"storageClasses": ["fast"], "defaultStorageClass": "standard",
                                   "volumeProvisioning": "NOT_RUN"}}
        with patch("builtins.print") as output:
            wizard.show_receipt(receipt)
            receipt["preflight"]["defaultStorageClass"] = None
            wizard.show_receipt(receipt)
            receipt["preflight"]["storageClassDetails"] = {
                "fast": {"bindingMode": "Immediate", "provisioner": "example.invalid/csi", "reclaimPolicy": "Delete"},
                "standard": {"bindingMode": "WaitForFirstConsumer", "provisioner": "example.invalid/csi",
                             "reclaimPolicy": "Retain"},
                "static": {"bindingMode": "WaitForFirstConsumer", "provisioner": "kubernetes.io/no-provisioner",
                           "reclaimPolicy": "Delete"},
            }
            receipt["preflight"]["nodeStorageObservation"] = {"nodes": 5, "diskPressure": 1, "unknownDiskPressure": 3}
            wizard.show_receipt(receipt)
            receipt["preflight"]["nodeStorageObservation"] = None
            wizard.show_receipt(receipt)
        messages = [call.args[0].strip() for call in output.call_args_list]
        self.assertIn("fast — привязка при создании PVC. Динамический том удаляется после удаления PVC.", messages)
        self.assertIn("standard — привязка после назначения Pod на узел. Динамический том сохраняется после удаления PVC.", messages)
        self.assertIn("static — привязка после назначения Pod на узел. Требуется подготовленный PV.", messages)
        self.assertIn("Классы хранения из плана — fast", messages)
        self.assertIn("Класс хранения по умолчанию — standard", messages)
        self.assertIn("Требуются статические тома. Сверьте подготовленные PV.", messages)
        self.assertIn("Выдача томов и доступная ёмкость требуют проверки в целевом кластере.", messages)
        self.assertIn("Состояние дисков на момент проверки. Узлов 5, с DiskPressure 1, без сведений 3.", messages)
        self.assertIn("Перед применением проверьте свободное место и inode на узлах с DiskPressure.", messages)
        self.assertIn("Состояние дисков узлов недоступно. Для проверки нужен доступ к списку узлов Kubernetes.", messages)
        self.assertIn("Класс хранения по умолчанию отсутствует. Проверьте статические тома для PVC без класса.", messages)

    def test_stale_storage_plan_must_be_rechecked_before_apply(self):
        self.saved_preflight()
        candidate = self.candidate | {"storage": STORAGE | {"usesDefaultClass": True}}
        with patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "plan", return_value=candidate), \
             patch.object(wizard, "installer") as installer, \
             patch.object(wizard, "kubectl") as kubectl:
            with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_PLAN_MISMATCH"):
                wizard.reconcile(self.config, self.state)
        installer.assert_not_called()
        kubectl.assert_not_called()

    def test_existing_installation_and_drift_do_not_reach_apply(self):
        self.saved_preflight()
        with patch.object(wizard, "installer") as call:
            for delta in ({"clusterUID": "other"}, {"hasInstallation": True}, {"kubeconfigSHA256": "changed"}):
                with self.subTest(delta=delta), patch.object(wizard, "target_state", return_value=TARGET | delta):
                    with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_TARGET_MISMATCH"):
                        wizard.reconcile(self.config, self.state)
            with self.assertRaisesRegex(wizard.Rejected, "PREFLIGHT_CONFIGURATION_MISMATCH"):
                wizard.reconcile(self.config | {"context": "wrong"}, self.state)
        call.assert_not_called()

    def test_post_intent_retry_only_checks_native_readback(self):
        self.saved_preflight()
        def native(_, mode, state, *, target):
            self.assertEqual(target["clusterUID"], CLUSTER)
            if mode == "apply":
                preimage = state / "preimage"
                preimage.mkdir(mode=0o700)
                marker = preimage / "apply-started.sha256"
                marker.touch(mode=0o600)
                marker.write_text(self.config["render_sha256"] + "\n")
                raise wizard.Rejected("APPLY_FAILED")
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "installer", side_effect=native) as installer:
            with self.assertRaisesRegex(wizard.Rejected, "APPLY_FAILED"):
                wizard.reconcile(self.config, self.state)
            self.assertEqual(wizard.reconcile(self.config, self.state)["status"], "READ_BACK")
        self.assertEqual([call.args[1] for call in installer.call_args_list], ["apply", "readback"])

    def test_readback_summary_names_only_verified_pins_and_never_grants_resume(self):
        path = self.state / wizard.READBACK_FILENAME
        with patch.object(wizard, "plan", return_value=self.candidate | {"unexpected": "omit-this"}), \
             patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "installer") as installer:
            installer.side_effect = wizard.Rejected("READBACK_FAILED")
            with self.assertRaisesRegex(wizard.Rejected, "READBACK_FAILED"):
                wizard.check_installed(self.config, self.state)
            self.assertFalse(path.exists())
            installer.side_effect = None
            result = wizard.check_installed(self.config, self.state)
            receipt = wizard.read_json(path)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            self.assertEqual(result["receipt"], path.name)
            self.assertEqual(receipt["clusterUID"], TARGET["clusterUID"])
            for key in ("sourceSHA", "schemaHeads", "renderSHA256", "releaseLockSHA256", "images"):
                self.assertEqual(receipt[key], self.candidate[key])
            self.assertNotIn("omit-this", path.read_text())
            self.assertNotIn("kubeconfig", path.read_text())
            installer.side_effect = wizard.Rejected("READBACK_FAILED")
            with self.assertRaisesRegex(wizard.Rejected, "READBACK_FAILED"):
                wizard.check_installed(self.config, self.state)
            self.assertEqual(installer.call_count, 3)
            self.assertEqual(wizard.read_json(path), receipt)
            installer.side_effect = None
            path.unlink()
            path.symlink_to("other")
            with self.assertRaisesRegex(wizard.Rejected, "READBACK_SUMMARY_WRITE_FAILED"):
                wizard.check_installed(self.config, self.state)
            self.assertFalse((self.state / "other").exists())

    def test_readback_rejects_replaced_namespace_before_native_read(self):
        self.saved_preflight()
        for namespace_uid in ("99999999-9999-4999-8999-999999999999", None):
            with self.subTest(namespace_uid=namespace_uid), \
                 patch.object(wizard, "plan", return_value=self.candidate), \
                 patch.object(wizard, "target_state", return_value=TARGET | {"namespaceUID": namespace_uid}), \
                 patch.object(wizard, "installer") as installer:
                with self.assertRaisesRegex(wizard.Rejected, "READBACK_TARGET_MISMATCH"):
                    wizard.check_installed(self.config, self.state)
                installer.assert_not_called()

    def test_readback_pins_observed_namespace_with_or_without_preflight(self):
        receipt_path = self.state / "preflight.json"
        for prepared_target in (None, TARGET | {"namespaceUID": None}, TARGET):
            with self.subTest(prepared_target=prepared_target):
                if prepared_target is not None:
                    self.saved_preflight(target=prepared_target)
                with patch.object(wizard, "plan", return_value=self.candidate), \
                     patch.object(wizard, "target_state", return_value=TARGET), \
                     patch.object(wizard, "installer") as installer:
                    self.assertEqual(wizard.check_installed(self.config, self.state)["status"], "READ_BACK")
                    installer.assert_called_once_with(self.config, "readback", self.state, target=TARGET)
                command = wizard.installation_command(self.config, "readback", self.state, target=TARGET)
                index = command.index("--expected-installation-namespace")
                self.assertEqual(command[index + 1], TARGET["namespaceUID"])
                receipt_path.unlink(missing_ok=True)

    def test_readback_requires_an_observed_namespace(self):
        target = TARGET | {"namespaceUID": None}
        with (
            patch.object(wizard, "plan", return_value=self.candidate),
            patch.object(wizard, "target_state", return_value=target),
            patch.object(wizard, "installer") as installer,
        ):
            with self.assertRaisesRegex(wizard.Rejected, "READBACK_NAMESPACE_MISSING"):
                wizard.check_installed(self.config, self.state)
            self.saved_preflight(target=target)
            with self.assertRaisesRegex(wizard.Rejected, "READBACK_NAMESPACE_MISSING"):
                wizard.check_installed(self.config, self.state)
            installer.assert_not_called()

    def test_pre_intent_retry_can_apply_with_preserved_evidence(self):
        self.saved_preflight()
        preimage = self.state / "preimage"
        preimage.mkdir(mode=0o700)
        (preimage / "failure.txt").write_text("synthetic inventory read failure")
        with patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "installer") as installer:
            self.assertEqual(wizard.reconcile(self.config, self.state)["status"], "APPLIED_AND_READ_BACK")
        self.assertEqual([call.args[1] for call in installer.call_args_list], ["apply"])
        self.assertFalse(preimage.exists())
        self.assertEqual(len(list(self.state.glob("pre-apply-*/preimage/failure.txt"))), 1)

    def test_empty_history_check_and_apply_use_the_same_pinned_bootstrap(self):
        completion = self.saved_interrupted_installation()
        target = TARGET | {"hasInstallation": True}
        def native(config, mode, directory, **pins):
            if mode == "readback":
                raise wizard.Rejected("READBACK_FAILED")
            argv = wizard.installation_command(config, mode, directory, **pins)
            self.assertEqual(argv[argv.index("--mode") + 1], "resume-authority-bootstrap")
            self.assertEqual(argv[argv.index("--expected-installation-namespace") + 1], target["namespaceUID"])
            self.assertEqual(argv[argv.index("--bootstrap-completion-sha256") + 1], completion[1])
            self.assertEqual("--resume-check-only" in argv, mode == "initial-resume-plan")
            self.assertEqual("--preimage-directory" in argv, mode == "initial-resume")
            return {"status": wizard.INITIAL_RESUME_READY}
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "target_state", return_value=target), \
             patch.object(wizard, "installer", side_effect=native) as install:
            proof = wizard.resume_installation(self.config, self.state, check_only=True, initial=True)
            self.assertEqual(proof["status"], wizard.INITIAL_RESUME_READY)
            self.assertFalse(list(self.state.glob("resume-*")))
            result = wizard.resume_installation(self.config, self.state, initial=True)
            self.assertEqual(result["status"], "RESUMED_AND_READ_BACK")
            self.assertEqual([c.args[1] for c in install.call_args_list],
                             ["readback", "initial-resume-plan", "readback", "initial-resume"])

    def saved_workloads(self):
        import test_egress_secret_access
        import test_kubernetes_api_profile

        raw = yaml.safe_dump_all(test_egress_secret_access.fixture() + test_kubernetes_api_profile.fixture()).encode()
        self.config["render_sha256"] = wizard.checksum(raw)
        self.candidate.update(renderSHA256=self.config["render_sha256"], images=[])
        Path(self.config["render"]).write_bytes(raw)
        self.completion = self.saved_interrupted_installation()
        self.previous = self.state / "preimage" / "candidate-render.yaml"
        self.previous.touch(mode=0o600)
        self.previous.write_bytes(raw)
        self.proof = {"status": wizard.WORKLOAD_RESUME_READY, "deployments": 2, "inventorySHA256": "e" * 64,
                      "migrations": "VERIFIED_NOT_REPEATED", "authorityHistory": "PRESERVED_NOT_REPLAYED"}
        self.active_target = TARGET | {"hasInstallation": True}
        self.fields = dict(state=str(self.state), resume_stage="workloads-egress", **self.config)
        for replacement in (patch.object(wizard, "render_options", side_effect=lambda config: config),
                            patch.object(wizard, "target_state", return_value=self.active_target),
                            patch.object(wizard, "plan", side_effect=lambda config, state:
                                         self.candidate | {"renderSHA256": wizard.checksum(wizard.verified_render(config))})):
            replacement.start()
            self.addCleanup(replacement.stop)
        self.review = desktop.execute("preflight", self.fields)

    def test_workload_restart_checks_source_and_same_native_flags_before_a_single_attempt(self):
        self.saved_workloads()
        completed = False
        stage = "workloads"
        def native(config, mode, directory, **pins):
            nonlocal completed
            argv = wizard.installation_command(config, mode, directory, **pins)
            self.assertEqual(argv[argv.index("--expected-cluster-uid") + 1], CLUSTER)
            self.assertEqual(argv[argv.index("--expected-installation-namespace") + 1], NAMESPACE)
            self.assertEqual(argv[argv.index("--bootstrap-completion-sha256") + 1], self.completion[1])
            raw = wizard.verified_render(config)
            if mode == "readback":
                if not completed:
                    raise wizard.Rejected("READBACK_FAILED")
                self.assertEqual(wizard.checksum(raw), checked.workload["renderSHA256"])
                return
            self.assertEqual(argv[argv.index("--mode") + 1], "resume-workloads")
            self.assertIn("--preserve-observability-profile", argv)
            self.assertEqual(argv[argv.index("--buildkit-runtime-profile") + 1], "standard")
            self.assertEqual(argv[argv.index("--previous-render") + 1], str(self.previous))
            self.assertEqual(argv[argv.index("--previous-render-sha256") + 1], self.config["render_sha256"])
            self.assertEqual("--repair-egress-secret-access" in argv, stage == "workloads-egress")
            self.assertEqual("--repair-kubernetes-api-endpoints" in argv, stage == "workloads-api")
            self.assertEqual(raw == self.previous.read_bytes(), stage == "workloads")
            if mode == "workload-resume-plan":
                self.assertIn("--resume-check-only", argv)
                self.assertNotIn("--preimage-directory", argv)
                self.assertNotIn("--expected-resume-inventory-sha256", argv)
                return self.proof
            self.assertEqual(mode, "workload-resume")
            self.assertNotIn("--resume-check-only", argv)
            self.assertEqual(argv[argv.index("--expected-resume-inventory-sha256") + 1], self.proof["inventorySHA256"])
            self.assertEqual(directory, self.state / wizard.WORKLOAD_ATTEMPT)
            self.assertEqual(argv[argv.index("--preimage-directory") + 1], str(directory / "preimage"))
            self.assertEqual(wizard.read_json(directory / "intent.json")["renderSHA256"], wizard.checksum(raw))
            completed = True

        with patch.object(wizard, "installer", side_effect=native) as install:
            for stage in ("workloads", "workloads-api", "workloads-egress"):
                self.fields["resume_stage"] = stage
                with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_REVIEW_REQUIRED"):
                    desktop.execute("resume", self.fields, self.review)
                checked = desktop.execute("resume-plan", self.fields, self.review)
                self.assertEqual(checked.workload["stage"], stage)
                self.assertIn(checked.workload["renderSHA256"], checked.details())
                self.assertIn(self.config["render_sha256"], checked.details())
                self.assertFalse(wizard.workload_started(self.state))
            for stage_change in ("workloads-api", "published"):
                with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_REVIEW_REQUIRED"):
                    desktop.execute("resume", self.fields | {"resume_stage": stage_change}, checked)
            self.assertEqual(desktop.execute("resume", self.fields, checked), "RESUMED_AND_READ_BACK")
            confirmed = wizard.read_json(self.state / wizard.READBACK_FILENAME)
            self.assertEqual(confirmed["renderSHA256"], checked.workload["renderSHA256"])
            resumed = desktop.execute("preflight", self.fields)
            self.assertTrue(resumed.readback_only)
            self.assertEqual(desktop.execute("readback", self.fields, resumed), "READ_BACK")
            self.assertEqual(wizard.reconcile(self.config, self.state)["status"], "READ_BACK")
            self.assertEqual([c.args[1] for c in install.call_args_list].count("workload-resume"), 1)
        self.assertEqual(wizard.checksum(self.previous.read_bytes()), self.config["render_sha256"])

    def test_composed_profile_binds_inventory_reloads_from_intent_and_never_reapplies(self):
        import portable_upgrade_delivery as delivery

        self.saved_workloads()
        fields = dict(directory=str(self.state), context=self.config["context"], kubeconfig=self.config["kubeconfig"],
                      mirrors="", step=delivery.STEPS["resume"])
        fields.update((key, choices[0]) for key, (_, choices) in delivery.POLICY.items())
        fields.update(api="Исправить", egress="Исправить")
        started = False

        def native(config, mode, directory, **pins):
            nonlocal started
            if mode == "readback":
                if not started:
                    raise wizard.Rejected("READBACK_FAILED")
                intent = wizard.read_json(self.state / wizard.WORKLOAD_ATTEMPT / "intent.json")
                self.assertEqual(config["render_sha256"], intent["renderSHA256"])
                self.assertTrue(intent["profile"]["api"] and intent["profile"]["egress"])
                return
            argv = wizard.installation_command(config, mode, directory, **pins)
            self.assertIn("--repair-kubernetes-api-endpoints", argv)
            self.assertIn("--repair-egress-secret-access", argv)
            if mode == "workload-resume-plan":
                return self.proof
            self.assertEqual(mode, "workload-resume")
            self.assertEqual(argv[argv.index("--expected-resume-inventory-sha256") + 1], self.proof["inventorySHA256"])
            started = True
            raise wizard.Rejected("WORKLOAD_RESUME_FAILED")

        with patch.object(wizard, "installer", side_effect=native) as install:
            review = delivery.execute("review", fields)
            with self.assertRaises(wizard.Rejected):
                delivery.execute("apply", fields | {"api": "Сохранить"}, review)
            self.assertFalse(wizard.workload_started(self.state))
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_RESUME_FAILED"):
                delivery.execute("apply", fields, review)
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_READBACK_REQUIRED"):
                delivery.execute("apply", fields, review)
            self.assertIn("зарегистрирована", delivery.execute("receipt", fields))
            inspect = fields | {"step": delivery.STEPS["inspect"], "api": "Сохранить", "egress": "Сохранить"}
            self.assertIn("подтверждён", delivery.execute("apply", inspect, delivery.execute("review", inspect)))
            self.assertEqual([call.args[1] for call in install.call_args_list].count("workload-resume"), 1)

    def test_workload_no_repeat_after_unknown_outcome_or_interrupted_intent(self):
        self.saved_workloads()
        with patch.object(wizard, "installer", side_effect=[
                wizard.Rejected("READBACK_FAILED"), self.proof, wizard.Rejected("READBACK_FAILED"), self.proof,
                wizard.Rejected("WORKLOAD_RESUME_FAILED"), wizard.Rejected("READBACK_FAILED"), None]) as install:
            checked = wizard.resume_workloads(self.config, self.state, "workloads")
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_RESUME_FAILED"):
                wizard.resume_workloads(self.config, self.state, "workloads", approval=checked)
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_OUTCOME_UNKNOWN"):
                wizard.resume_workloads(self.config, self.state, "workloads", approval=checked)
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_READBACK_REQUIRED"):
                wizard.resume_installation(self.config, self.state)
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_READBACK_REQUIRED"):
                wizard.resume_workloads(self.config, self.state, "workloads-api")
            self.assertEqual(wizard.check_installed(self.config, self.state)["status"], "READ_BACK")
            (self.state / wizard.WORKLOAD_ATTEMPT / "intent.json").unlink()
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_READBACK_REQUIRED"):
                wizard.reconcile(self.config, self.state)
            self.assertEqual([c.args[1] for c in install.call_args_list][-3:], ["workload-resume", "readback", "readback"])

    def test_workload_review_rejects_unproven_inputs_and_changed_inventory(self):
        self.saved_workloads()
        for delta, reason in (({"inventorySHA256": "bad"}, "INSTALLER_RECEIPT_REJECTED"),
                              ({"inventorySHA256": "a" * 64}, "WORKLOAD_REVIEW_REQUIRED"),
                              ({"deployments": True}, "INSTALLER_RECEIPT_REJECTED"),
                              ({"deployments": 3}, "WORKLOAD_REVIEW_REQUIRED"),
                              ({"authorityHistory": "UNKNOWN"}, "INSTALLER_RECEIPT_REJECTED")):
            with self.subTest(delta=delta), patch.object(wizard, "installer", side_effect=[
                    wizard.Rejected("READBACK_FAILED"), self.proof, wizard.Rejected("READBACK_FAILED"), self.proof | delta]):
                checked = wizard.resume_workloads(self.config, self.state, "workloads")
                with self.assertRaisesRegex(wizard.Rejected, reason):
                    wizard.resume_workloads(self.config, self.state, "workloads", approval=checked)
        with patch.object(wizard, "installer", side_effect=[wizard.Rejected("READBACK_FAILED"),
                                                            wizard.Rejected("WORKLOAD_RESUME_PLAN_FAILED")]):
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_RESUME_PLAN_FAILED"):
                wizard.resume_workloads(self.config, self.state, "workloads")
        with patch.object(wizard, "installer") as install:
            self.assertEqual(desktop.execute("resume-plan", self.fields, self.review), "ORIGINAL_READ_BACK")
            self.assertEqual([call.args[1] for call in install.call_args_list], ["readback"])
            install.reset_mock()
            with patch.object(wizard, "target_state", return_value=self.active_target | {"namespaceUID": CLUSTER}):
                with self.assertRaisesRegex(wizard.Rejected, "RESUME_TARGET_MISMATCH"):
                    wizard.resume_workloads(self.config, self.state, "workloads")
            self.previous.write_bytes(b"changed")
            with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_PREDECESSOR_MISMATCH"):
                wizard.resume_workloads(self.config, self.state, "workloads")
            install.assert_not_called()
        self.assertFalse(wizard.workload_started(self.state))

    def test_workload_native_plan_accepts_only_the_named_egress_correction(self):
        path = Path(self.config["render"])
        # Из полного профиля нужны шлюз, брокер, реальные образы, тома и данные версии.
        resources = [item for item in self.profiled_resources("bundled", "managed")
                     if item["kind"] in ("StatefulSet", "PersistentVolumeClaim")
                     or item["metadata"]["name"] in ("egress-gateway", "secret-broker", "kodex-installation-profile")]
        gateway = next(item for item in resources if item["kind"] == "Deployment" and item["metadata"]["name"] == "egress-gateway")
        security = gateway["spec"]["template"]["spec"]["securityContext"]
        security.pop("fsGroup")
        security.pop("fsGroupChangePolicy")
        def native_plan(raw):
            path.write_bytes(raw)
            argv = ["portable_preflight.py", "--plan", "--render", str(path), "--sha256", wizard.checksum(raw)]
            with patch.object(sys, "argv", argv), redirect_stdout(io.StringIO()) as stdout:
                native_preflight.main()
            return json.loads(stdout.getvalue())

        raw = yaml.safe_dump_all(resources).encode()
        previous = native_plan(raw)
        self.assertTrue(previous["images"])
        self.assertTrue(previous["storage"]["usesDefaultClass"])
        desired = wizard.workload_render("workloads-egress", raw)
        actual = native_plan(desired)
        self.assertEqual(actual, previous | {"renderSHA256": wizard.checksum(desired)})
        with self.assertRaisesRegex(wizard.Rejected, "WORKLOAD_PROFILE_UNCHANGED"):
            wizard.workload_render("workloads-egress", desired)

    def test_published_authority_resume_plans_and_rejoins_without_replaying_apply(self):
        completion = self.saved_interrupted_installation()
        published = TARGET | {"hasInstallation": True}
        completed = False

        def native(_, mode, directory, *, target, completion):
            self.assertEqual(target, published)
            self.assertEqual(wizard.checksum(completion[0].read_bytes()), completion[1])
            if mode == "readback" and not completed:
                raise wizard.Rejected("READBACK_FAILED")
            if mode == "resume-plan":
                self.assertEqual(directory, self.state)
                return {"status": wizard.RESUME_READY}
            if mode == "resume":
                self.assertEqual(directory.parent, self.state)
                self.assertTrue(directory.name.startswith("resume-"))
                self.assertEqual(directory.stat().st_mode & 0o777, 0o700)
                self.assertFalse((directory / "preimage").exists())

        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "target_state", return_value=published), \
             patch.object(wizard, "installer", side_effect=native) as install:
            self.assertEqual(wizard.resume_installation(self.config, self.state, check_only=True)["status"], wizard.RESUME_READY)
            self.assertEqual(list(self.state.glob("resume-*")), [])
            result = wizard.resume_installation(self.config, self.state)
            self.assertEqual(result["status"], "RESUMED_AND_READ_BACK")
            completed = True
            self.assertEqual(wizard.resume_installation(self.config, self.state)["status"], "READ_BACK")
        self.assertEqual([call.args[1] for call in install.call_args_list], ["readback", "resume-plan", "readback", "resume", "readback"])
        self.assertTrue(all(call.kwargs["completion"] == completion for call in install.call_args_list))
        self.assertEqual(wizard.checksum(completion[0].read_bytes()), completion[1])
        self.assertEqual([item.name for item in self.state.glob("resume-*")], [result["attempt"]])

    def test_resume_rejects_changed_target_and_missing_or_unproven_completion(self):
        path, _ = self.saved_interrupted_installation()
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "installer") as install:
            for delta in ({"clusterUID": NAMESPACE}, {"namespaceUID": None}, {"namespaceUID": CLUSTER},
                          {"resolvedKubeconfigSHA256": "0" * 64}, {"oidcCASHA256": "0" * 64}):
                with self.subTest(delta=delta), patch.object(wizard, "target_state", return_value=TARGET | delta):
                    with self.assertRaisesRegex(wizard.Rejected, "RESUME_TARGET_MISMATCH"):
                        wizard.resume_installation(self.config, self.state)
            with patch.object(wizard, "plan", return_value=self.candidate | {"schemaHeads": {}}):
                with self.assertRaisesRegex(wizard.Rejected, "RESUME_PLAN_MISMATCH"):
                    wizard.resume_installation(self.config, self.state)
            value = json.loads(path.read_bytes())
            value["origin"] = "RECONCILED_VERIFIED_PREFLIGHT"
            path.write_text(json.dumps(value))
            with self.assertRaisesRegex(wizard.Rejected, "RESUME_COMPLETION_RECEIPT_REJECTED"):
                wizard.resume_installation(self.config, self.state)
            path.unlink()
            with self.assertRaisesRegex(wizard.Rejected, "RESUME_COMPLETION_RECEIPT_REQUIRED"):
                wizard.resume_installation(self.config, self.state)
            install.assert_not_called()

    def test_interrupted_resume_preserves_attempt_before_retry_and_keeps_native_failure_closed(self):
        self.saved_interrupted_installation()
        with patch.object(wizard, "plan", return_value=self.candidate), patch.object(wizard, "target_state", return_value=TARGET), \
             patch.object(wizard, "installer", side_effect=[
                 wizard.Rejected("READBACK_FAILED"), wizard.Rejected("RESUME_FAILED"),
                 wizard.Rejected("READBACK_FAILED"), wizard.Rejected("RESUME_PLAN_FAILED"),
                 wizard.Rejected("CONNECTION_MATERIAL_CHANGED"),
             ]) as install:
            with self.assertRaisesRegex(wizard.Rejected, "RESUME_FAILED"):
                wizard.resume_installation(self.config, self.state)
            attempt, = self.state.glob("resume-*")
            with self.assertRaisesRegex(wizard.Rejected, "RESUME_PLAN_FAILED"):
                wizard.resume_installation(self.config, self.state, check_only=True)
            with self.assertRaisesRegex(wizard.Rejected, "CONNECTION_MATERIAL_CHANGED"):
                wizard.resume_installation(self.config, self.state)
        self.assertEqual([item for item in self.state.glob("resume-*")], [attempt])
        self.assertEqual([call.args[1] for call in install.call_args_list], ["readback", "resume", "readback", "resume-plan", "readback"])

    def test_preflight_dispatches_native_install_dry_run_and_rejects_missing_tls(self):
        preflight = {"status": "PREFLIGHT_PASSED", "login": "NOT_RUN"}
        with patch.object(wizard, "target_state", return_value=TARGET), patch.object(wizard, "plan", return_value=self.candidate), \
             patch.object(wizard, "installer", return_value=preflight) as installer, \
             patch.object(wizard, "check_node_storage", return_value=None) as node_storage:
            with self.assertRaisesRegex(wizard.Rejected, "MANAGED_TLS_PUBLIC_ADDRESSES_REQUIRED"):
                wizard.preflight(self.config, self.state)
            installer.assert_not_called()
            result = wizard.preflight(self.config | {"tls_ipv4": "192.0.2.17"}, self.state)
            self.assertEqual(result["preflight"]["installationDryRun"], "PASS")
            self.assertIsNone(result["preflight"]["nodeStorageObservation"])
        node_storage.assert_called_once_with(self.config | {"tls_ipv4": "192.0.2.17"}, TARGET)
        self.assertEqual([call.args[1] for call in installer.call_args_list], ["preflight-install"])

    def test_kubernetes_read_failure_covers_cluster_and_external_proxy(self):
        code = "KUBERNETES_READ_FAILED"
        message = wizard.failure_help(code)
        self.assertEqual(message, native_preflight.DEPENDENCY_FAILURE_HELP[code])
        self.assertIn("права оператора на чтение ресурсов выбранного кластера", message)
        self.assertIn("При проверке внешнего прокси", message)

    def test_native_preflight_exports_only_known_dependency_failure_codes(self):
        config = self.stage_render("external", "external")
        command = ["portable_preflight.py", "--render", config["render"], "--sha256",
                   config["render_sha256"], "--context", "fixture", "--oidc-ca-file", config["oidc_ca_file"]]
        prefix = native_preflight.PREFLIGHT_REJECTION
        for code, expected in (("OIDC_DNS_FAILED", f"{prefix} OIDC_DNS_FAILED"),
                               ("PRIVATE_FIXTURE_DIAGNOSTIC", prefix)):
            with self.subTest(code=code), patch.object(sys, "argv", command), \
                 patch.object(native_preflight, "resolve_exact", side_effect=native_preflight.Rejected(code)), \
                 self.assertRaises(SystemExit) as error:
                native_preflight.main()
            self.assertEqual(error.exception.code, expected)

    def test_wizard_propagates_only_known_dependency_codes_from_native_log(self):
        marker = "PRIVATE_FIXTURE_DIAGNOSTIC"
        for code, expected in (("OIDC_DNS_FAILED", "OIDC_DNS_FAILED"), (marker, "PREFLIGHT_INSTALL_FAILED")):
            command = [sys.executable, "-c", "import sys; print(sys.argv[1]); print(sys.argv[2]); sys.exit(1)",
                       marker, f"{wizard.PREFLIGHT_REJECTION} {code}"]
            terminal = io.StringIO()
            with self.subTest(code=code), patch.object(wizard, "installation_command", return_value=command), \
                 redirect_stderr(terminal), self.assertRaisesRegex(wizard.Rejected, f"^{expected}$"):
                wizard.invoke_installer(self.config, "preflight-install", self.state, target=TARGET)
            self.assertNotIn(marker, terminal.getvalue())

    def test_live_invocation_uses_private_snapshots_and_rejects_credential_drift(self):
        resolved = {"current-context": "fixture",
                    "contexts": [{"name": "fixture", "context": {"cluster": "fixture", "user": "fixture"}}],
                    "clusters": [{"name": "fixture", "cluster": {"server": "https://cluster.example.invalid"}}],
                    "users": [{"name": "fixture", "user": {"token": "synthetic"}}]}
        raw = json.dumps(resolved).encode()
        kubeconfig = Path(self.config["kubeconfig"])
        kubeconfig.touch(mode=0o600)
        kubeconfig.write_bytes(b"first synthetic config")
        ca = self.state / "ca.pem"
        ca.write_bytes(b"first synthetic CA")
        config = self.config | {"identity": "external", "oidc_ca_file": str(ca)}
        target = TARGET | {"kubeconfigSHA256": wizard.checksum(kubeconfig.read_bytes()),
                           "resolvedKubeconfigSHA256": wizard.checksum(raw), "oidcCASHA256": wizard.checksum(ca.read_bytes())}
        copies = []
        def verify(pinned, mode, state, *, target, completion):
            kubeconfig.write_bytes(b"different synthetic config")
            ca.write_bytes(b"different synthetic CA")
            copies.extend((Path(pinned["kubeconfig"]), Path(pinned["oidc_ca_file"])))
            self.assertEqual(copies[0].read_bytes(), raw)
            self.assertEqual(copies[1].read_bytes(), b"first synthetic CA")
            self.assertEqual(copies[0].stat().st_mode & 0o777, 0o600)
        with patch.object(wizard, "kubectl_bytes", return_value=raw), patch.object(wizard, "invoke_installer", side_effect=verify) as native:
            wizard.installer(config, "apply", self.state, target=target)
            with self.assertRaisesRegex(wizard.Rejected, "CONNECTION_MATERIAL_CHANGED"):
                wizard.installer(config, "apply", self.state, target=target)
        self.assertEqual(native.call_count, 1)
        self.assertTrue(all(not path.exists() for path in copies))
        resolved["clusters"][0]["cluster"]["insecure-skip-tls-verify"] = True
        with patch.object(wizard, "kubectl_bytes", return_value=json.dumps(resolved).encode()):
            with self.assertRaisesRegex(wizard.Rejected, "KUBERNETES_TLS_REQUIRED"):
                wizard.installer(config, "apply", self.state, target=target)

    def test_plan_input_and_concurrent_operations_fail_closed(self):
        with self.assertRaisesRegex(wizard.Rejected, "CONFIGURATION_SCHEMA_REJECTED"):
            wizard.validate(self.config | {"password": "synthetic"})
        with self.assertRaisesRegex(wizard.Rejected, "ABSOLUTE_PATH_REQUIRED"):
            wizard.validate(self.config | {"render": "relative"})
        with wizard.lock_directory(self.state):
            with self.assertRaisesRegex(wizard.Rejected, "WORK_DIRECTORY_IN_USE"):
                with wizard.lock_directory(self.state):
                    self.fail("second operation obtained the lock")


if __name__ == "__main__":
    unittest.main()
