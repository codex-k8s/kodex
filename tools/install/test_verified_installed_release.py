"""Проверяет подписанные стабильные теги и кандидаты вместе с точным чтением установленного выпуска."""
from copy import deepcopy
from dataclasses import replace
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import yaml

import capture_release_installation as snapshot
from deployment_profile import Rejected, fingerprint
from test_capture_release_installation import HEADS, InstallationState, TARGET
from verified_installed_release import VERIFIER, WORKLOADS, load_verified_release, verify_acquired_render, verify_release_images

SOURCE = "a" * 40
DIGEST = "sha256:" + "b" * 64
REGISTRY = {"push": "push.example.invalid", "node_pull": "pull.example.invalid", "repository_prefix": "kodex"}
PROFILE = {"version": 1, "identity": {"mode": "bundled"}, "public_tls": {"mode": "managed"}}


class ReleaseState(InstallationState):
    """Использует прежние наблюдения и добавляет точную установочную декларацию."""
    def __init__(self, release, drift=False):
        super().__init__()
        self.release = release
        self.drift = drift
        self.installation_reads = 0
        self.discovered = False

    def discover(self, resources):
        if resources != self.release.resources:
            raise AssertionError("Unexpected resource set")
        self.discovered = True

    def get(self, resource):
        if not self.discovered or resource != self.release.installation:
            raise AssertionError("Unexpected installation read")
        self.installation_reads += 1
        value = deepcopy(resource)
        value["metadata"].update(uid="10000000-0000-0000-0000-000000000057",
                                 resourceVersion="new" if self.drift and self.installation_reads == 2 else "original")
        return value


class VerifiedInstalledReleaseTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.key = self.root / "signer-private.pem"
        self.public = self.root / "signer.pem"
        self.openssl("genpkey", "-algorithm", "ED25519", "-out", self.key)
        self.openssl("pkey", "-in", self.key, "-pubout", "-out", self.public)
        self.signer = hashlib.sha256(self.openssl("pkey", "-pubin", "-in", self.public, "-outform", "DER")).hexdigest()
        components = json.loads(VERIFIER.with_name("images.json").read_text())["images"]
        self.refs = {entry["component"]: self.ref(entry["component"]) for entry in components}
        self.lock = {"schema_version": 2, "profile": "web-only", "schema_heads": HEADS, "source_sha": SOURCE,
                     "build_run_id": "local", "registry": REGISTRY,
                     "images": [{"component": component, "repository": f"kodex/{component}", "digest": DIGEST,
                                 "pull_ref": ref} for component, ref in self.refs.items()],
                     "external_images": [{"component": "admission-tools", "digest": DIGEST,
                                          "pull_ref": self.ref("admission-tools")}],
                     "role_image_input": {"repository": "kodex/role-image-inputs", "manifest_digest": DIGEST,
                                          "payload_sha256": "c" * 64, "source_sha256": "d" * 64,
                                          "pull_ref": self.ref("role-image-inputs")}}
        self.assets = self.root / "assets"
        self.assets.mkdir()
        self.lock_path = self.assets / "release-lock.json"
        self.lock_path.write_text(json.dumps(self.lock))
        self.lock_sha = hashlib.sha256(self.lock_path.read_bytes()).hexdigest()
        installation = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {
            "name": "kodex-installation-profile", "namespace": "kodex-system",
            "labels": {"app.kubernetes.io/part-of": "kodex", "app.kubernetes.io/managed-by": "kodex-install"}},
            "data": {"source.sha": SOURCE, "release-lock.sha256": self.lock_sha, "schema-heads.json": json.dumps(HEADS),
                     "profile.json": json.dumps(PROFILE), "profile.sha256": fingerprint(PROFILE)}}
        self.resources = [installation, *({"apiVersion": "apps/v1", "kind": "Deployment",
                                          "metadata": {"name": name, "namespace": "kodex-system",
                                                       "labels": {"kodex.dev/profile": "web-only"}},
                                          "spec": {"template": {
                                              "metadata": {"labels": {"kodex.dev/profile": "web-only"}},
                                              "spec": {"containers": [{"name": name, "image": self.refs[name]}]}}}}
                                         for name in WORKLOADS)]
        self.render = self.root / "render.yaml"
        self.evidence = self.root / "evidence.json"

    @staticmethod
    def ref(component):
        return f"pull.example.invalid/kodex/{component}@{DIGEST}"

    @staticmethod
    def openssl(*command):
        return subprocess.run(["openssl", *map(str, command)], capture_output=True, check=True, timeout=10).stdout

    def historical_profile(self):
        profile = "web-with-mattermost"
        self.lock["profile"] = profile
        self.lock_path.write_text(json.dumps(self.lock))
        self.lock_sha = hashlib.sha256(self.lock_path.read_bytes()).hexdigest()
        self.resources[0]["data"]["release-lock.sha256"] = self.lock_sha
        for workload in self.resources[1:]:
            for item in (workload, workload["spec"]["template"]):
                item["metadata"]["labels"]["kodex.dev/profile"] = profile

    def signed(self, tag, repository="codex-k8s/kodex"):
        manifest = self.assets / "release-manifest.json"
        signature = self.assets / "release-manifest.sig"
        manifest.write_text(json.dumps({"schema": "kodex.update-manifest/v1", "repository": repository,
                                        "sourceSHA": SOURCE, "profile": self.lock["profile"], "tag": tag,
                                        "schemaHeads": HEADS, "releaseLockSHA256": self.lock_sha}, separators=(",", ":")))
        self.openssl("pkeyutl", "-sign", "-rawin", "-inkey", self.key, "-in", manifest, "-out", signature)
        return manifest, signature

    def write_evidence(self, tag):
        self.signed(tag)
        self.render.write_text(yaml.safe_dump_all(self.resources))
        self.evidence.touch(mode=0o600)
        self.evidence.write_text(json.dumps({"tag": tag, "directory": str(self.assets), "publicKey": str(self.public),
                                              "signerSHA256": self.signer, "render": str(self.render),
                                              "renderSHA256": hashlib.sha256(self.render.read_bytes()).hexdigest()}))

    def test_fork_readback_requires_its_profile_and_signed_repository(self):
        tag = "v0.1.0-beta.1"
        repository = "example-org/kodex-fork"
        self.write_evidence(tag)
        self.signed(tag, repository)
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED$"):
            load_verified_release(str(self.evidence), None)
        source = self.root / "source.json"
        source.touch(mode=0o600)
        profile = dict(schema="kodex.update-source/v1", repository=repository, channel="rc",
                       publicKey=str(self.public), signerSHA256=self.signer, nodePull=REGISTRY["node_pull"],
                       sourceRegistry=REGISTRY["push"], repositoryPrefix=REGISTRY["repository_prefix"])
        source.write_text(json.dumps(profile))
        evidence = json.loads(self.evidence.read_bytes())
        del evidence["publicKey"], evidence["signerSHA256"]
        self.evidence.write_text(json.dumps(dict(evidence, sourceProfile=str(source))))
        release = load_verified_release(str(self.evidence), None)
        self.assertEqual(release.snapshot["tag"], tag)
        self.assets.chmod(0o700)
        # Проверяем исходный каталог и при чтении через временную копию.
        for field in ("sourceProfile", "publicKey", "gitTokenFile"):
            with self.subTest(untrusted=field):
                inside = self.assets / field
                inside.touch(mode=0o600)
                altered = dict(profile)
                operator = inside if field == "sourceProfile" else self.root / f"source-{field}.json"
                if field != "sourceProfile":
                    inside.write_bytes(self.public.read_bytes() if field == "publicKey" else b"fixture")
                    altered[field] = str(inside)
                    operator.touch(mode=0o600)
                operator.write_text(json.dumps(altered))
                self.evidence.write_text(json.dumps(dict(evidence, sourceProfile=str(operator))))
                with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED$"):
                    load_verified_release(str(self.evidence), None)
            inside.unlink()
        self.evidence.write_text(json.dumps(dict(evidence, sourceProfile=str(source))))
        for file in self.assets.iterdir():
            file.chmod(0o600)
        shim = self.root / "offline.mjs"
        shim.write_text("""
globalThis.fetch = async (url) => {
  if (url.href !== "https://api.github.com/repos/example-org/kodex-fork/git/ref/tags/v0.1.0-beta.1")
    throw new Error("Unexpected request");
  return Response.json({ref: "refs/tags/v0.1.0-beta.1", object: {type: "commit", sha: "a".repeat(40)}});
};
""")
        env = dict(PATH=os.environ["PATH"], HOME=str(self.root), NODE_OPTIONS="--import=" + str(shim))
        installer = str(VERIFIER.parents[2] / "install.sh")
        acquired = subprocess.run([installer, "--signed-release", "--source-profile", str(source),
                                   "--tag", tag, "--bundle", str(self.assets), "--output-parent", str(self.root)],
                                  env=env, capture_output=True, check=True, timeout=15)
        receipt = self.root / "acquired.json"
        receipt.touch(mode=0o600)
        receipt.write_bytes(acquired.stdout)
        self.render.chmod(0o600)
        verify_acquired_render(self.render, receipt)
        self.resources[0]["data"]["source.sha"] = "b" * 40
        self.render.write_text(yaml.safe_dump_all(self.resources))
        rejected = subprocess.run([installer, "--portable-release", "--mode", "plan", "--source-profile", str(source),
                                   "--signed-tag", tag, "--signed-bundle", str(self.assets), "--render", str(self.render),
                                   "--render-sha256", hashlib.sha256(self.render.read_bytes()).hexdigest()],
                                  env=env, capture_output=True, check=False, timeout=15)
        self.assertNotEqual(rejected.returncode, 0)
        self.assertIn(b"RELEASE_SNAPSHOT_PACKAGE_PINS_MISMATCH", rejected.stderr)
        self.resources[0]["data"]["source.sha"] = SOURCE
        self.render.write_text(yaml.safe_dump_all(self.resources))
        source.write_text(json.dumps(dict(profile, repository="example-org/other-fork")))
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED$"):
            load_verified_release(str(self.evidence), None)

    def test_signed_stable_and_rc_are_used_after_readback(self):
        for tag, next_tag in (("v1.2.3", "v1.2.4"), ("v1.2.3-rc.2", "v1.2.3-rc.3")):
            with self.subTest(tag=tag):
                self.write_evidence(tag)
                release = load_verified_release(str(self.evidence), None)
                state = ReleaseState(release)
                with patch.object(snapshot.bootstrap_completion, "verify_jobs") as verify_jobs, \
                     patch.object(snapshot, "verify_readback") as verify:
                    captured = snapshot.capture(state, TARGET, release)
                verify_jobs.assert_called_once_with(state, release.resources)
                verify.assert_called_once_with(state, release.resources, None, require_workload_readiness=True)
                self.assertEqual(state.installation_reads, 2)
                self.assertEqual(captured, {"profile": "web-only", "schemaHeads": HEADS, "tag": tag})
                output = self.root / f"installed-{tag}.json"
                snapshot.save_snapshot(output, captured)
                manifest, signature = self.signed(next_tag)
                check = subprocess.run(["node", str(VERIFIER), "verify", "--manifest", str(manifest),
                                        "--signature", str(signature), "--public-key", str(self.public),
                                        "--release-lock", str(self.lock_path), "--tag", next_tag, "--source-sha", SOURCE,
                                        "--signer-sha256", self.signer, "--installed", str(output)],
                                       capture_output=True, check=True, timeout=15)
                self.assertEqual(json.loads(check.stdout)["status"], "SAME_SCHEMA_CANDIDATE")

    def test_rejects_retired_signed_release_without_changing_the_package(self):
        self.historical_profile()
        tag = "v1.2.3"
        self.write_evidence(tag)
        original = {p.name: p.read_bytes() for p in self.assets.iterdir()}
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED$"):
            load_verified_release(str(self.evidence), None)
        self.lock_path.chmod(0o600)
        self.render.chmod(0o600)
        receipt = self.root / "receipt.json"
        receipt.write_text(json.dumps({"status": "RELEASE_ACQUIRED", "directory": str(self.assets),
                                      "sourceSHA": SOURCE, "schemaHeads": HEADS, "profile": "web-with-mattermost",
                                      "releaseLockSHA256": self.lock_sha}))
        receipt.chmod(0o600)
        for fresh in (False, True):
            with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_PROFILE_MISMATCH$"):
                verify_acquired_render(self.render, receipt, fresh=fresh)
        self.assertEqual({p.name: p.read_bytes() for p in self.assets.iterdir()}, original)

    def test_acquired_release_binds_fresh_render_and_jobs_to_signed_digests(self):
        self.lock_path.chmod(0o600)
        receipt = self.root / "receipt.json"
        receipt.touch(mode=0o600)
        receipt.write_text(json.dumps({"status": "RELEASE_ACQUIRED", "directory": str(self.assets),
                                      "sourceSHA": SOURCE, "schemaHeads": HEADS, "releaseLockSHA256": self.lock_sha,
                                      "profile": "web-only"}))
        self.render.touch(mode=0o600)
        self.render.write_text(yaml.safe_dump_all(self.resources))
        verify_acquired_render(self.render, receipt, fresh=True)
        workload_profile = self.resources[1]["spec"]["template"]["metadata"]["labels"]
        workload_profile["kodex.dev/profile"] = "web-with-mattermost"
        self.render.write_text(yaml.safe_dump_all(self.resources))
        for fresh in (False, True):
            with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_PROFILE_MISMATCH$"):
                verify_acquired_render(self.render, receipt, fresh=fresh)
        workload_profile["kodex.dev/profile"] = "web-only"
        self.resources[0]["data"]["source.sha"] = "e" * 40
        self.render.write_text(yaml.safe_dump_all(self.resources))
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_PACKAGE_PINS_MISMATCH$"):
            verify_acquired_render(self.render, receipt, fresh=True)
        self.resources[0]["data"]["source.sha"] = SOURCE
        historical_job = {"kind": "Job", "metadata": {"name": "migration"},
                          "spec": {"template": {"spec": {"containers": [{"image": "other.example.invalid/kodex/control-plane@" + DIGEST}]}}}}
        template = historical_job["spec"]["template"]
        historical_job["metadata"]["labels"] = {"kodex.dev/profile": "web-only"}
        template["metadata"] = {"labels": {"kodex.dev/profile": "web-only"}}
        self.render.write_text(yaml.safe_dump_all([*self.resources, historical_job]))
        verify_acquired_render(self.render, receipt)
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH$"):
            verify_acquired_render(self.render, receipt, fresh=True)
        # При допустимом образе метки исторического Job тоже проверяются.
        template["spec"]["containers"][0]["image"] = self.refs["control-plane"]
        template["metadata"] = {"labels": {"kodex.dev/profile": "web-with-mattermost"}}
        self.render.write_text(yaml.safe_dump_all([*self.resources, historical_job]))
        for fresh in (False, True):
            with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_PROFILE_MISMATCH$"):
                verify_acquired_render(self.render, receipt, fresh=fresh)

    def test_signed_job_requires_the_image_of_its_own_component(self):
        for name, component in (("control-plane-migrate", "control-plane"),
                                ("control-plane-broker-bootstrap", "control-plane"),
                                ("internal-rpc-authority-migrate", "internal-rpc-authority"),
                                ("email-bridge-migration", "email-bridge-migration"),
                                ("release-artifact-materializer", "image-admission"),
                                ("release-materializer-" + SOURCE, "image-admission")):
            job = deepcopy(self.resources[1])
            job["kind"], job["metadata"]["name"] = "Job", name
            main, = job["spec"]["template"]["spec"]["containers"]
            for mode in ("planned", "fresh"):
                with self.subTest(job=name, mode=mode):
                    main["image"] = self.ref(component)
                    verify_release_images([*self.resources, job], self.lock, **{mode: True})
                    main["image"] = self.ref("runtime-controller")
                    with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH$"):
                        verify_release_images([*self.resources, job], self.lock, **{mode: True})

    def test_planned_release_recognizes_only_preserved_bootstrap_jobs(self):
        import bootstrap_upgrade as upgrade
        import release_materializer
        from test_bootstrap_upgrade import fixture

        for mode, source, target in (
            ("forward", upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            ("images", upgrade.MODEL_CHOICE_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            ("forward", upgrade.MODEL_CHOICE_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA),
            ("images", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.GIT_WORKSPACE_SCHEMA),
            ("images", upgrade.GIT_WORKSPACE_SCHEMA, upgrade.GIT_WORKSPACE_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.APPLICATION_RELEASE_SCHEMA),
            ("forward", upgrade.GIT_WORKSPACE_SCHEMA, upgrade.APPLICATION_RELEASE_SCHEMA),
            ("images", upgrade.APPLICATION_RELEASE_SCHEMA, upgrade.APPLICATION_RELEASE_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.GIT_WORKFLOW_SCHEMA),
            ("forward", upgrade.APPLICATION_RELEASE_SCHEMA, upgrade.GIT_WORKFLOW_SCHEMA),
            ("images", upgrade.GIT_WORKFLOW_SCHEMA, upgrade.GIT_WORKFLOW_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.AUTOMATIONS_SCHEMA),
            ("forward", upgrade.GIT_WORKFLOW_SCHEMA, upgrade.AUTOMATIONS_SCHEMA),
            ("images", upgrade.AUTOMATIONS_SCHEMA, upgrade.AUTOMATIONS_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.GIT_TRANSFER_SCHEMA),
            ("forward", upgrade.AUTOMATIONS_SCHEMA, upgrade.GIT_TRANSFER_SCHEMA),
            ("images", upgrade.GIT_TRANSFER_SCHEMA, upgrade.GIT_TRANSFER_SCHEMA),
            ("forward", upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.COORDINATOR_RETRY_SCHEMA),
            ("forward", upgrade.GIT_TRANSFER_SCHEMA, upgrade.COORDINATOR_RETRY_SCHEMA),
            ("images", upgrade.COORDINATOR_RETRY_SCHEMA, upgrade.COORDINATOR_RETRY_SCHEMA),
            ("adoption", upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA, upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA),
        ):
            with self.subTest(mode=mode):
                _, new, before, _, profile = fixture(source, target)
                if source == target:
                    profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
                job = upgrade.completion.desired_jobs(new)[upgrade.MIGRATION]
                job["spec"]["template"]["spec"]["containers"][0]["image"] = self.ref("control-plane")
                materializer, _ = release_materializer.resolve(new)
                materializer["spec"]["template"]["spec"]["containers"][0]["image"] = self.ref("image-admission")
                after = upgrade.render_bytes(new)
                profile["target_render_sha256"] = upgrade.sha(after)
                resources = upgrade.prepare(before, after, profile)
                if mode == "adoption":
                    # В этом режиме нет профиля upgrade. Историю сохраняет версия materializer.
                    resources = [row for row in resources if not row["metadata"]["name"].startswith("kodex-bootstrap-upgrade-")]
                resources.extend(self.resources[1:])
                lock = self.lock | {"schema_heads": profile["to_schema_heads"]}
                verify_release_images(resources, lock, planned=True)
                with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH$"):
                    verify_release_images(resources, lock, fresh=True)
                # При смене схемы проверяется новая миграция. При замене образов — новый materializer.
                if mode != "adoption":
                    changed = (upgrade.completion.desired_jobs(resources)[upgrade.MIGRATION] if mode == "forward"
                               else release_materializer.resolve(resources, versioned_required=True)[0])
                    changed["spec"]["template"]["spec"]["containers"][0]["image"] = "old.invalid/kodex/control-plane@" + DIGEST
                    with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH$"):
                        verify_release_images(resources, lock, planned=True)

    def test_exact_candidate_tag_is_preserved_in_installation_snapshot(self):
        tag = "-prealpha/desktop"
        self.write_evidence(tag)
        release = load_verified_release(str(self.evidence), None)
        state = ReleaseState(release)
        with patch.object(snapshot.bootstrap_completion, "verify_jobs"), \
             patch.object(snapshot, "verify_readback"):
            captured = snapshot.capture(state, TARGET, release)
        self.assertEqual(captured, {"profile": "web-only", "schemaHeads": HEADS, "tag": tag})

    def test_rejects_replaced_signature_lock_and_render(self):
        tag = "v1.2.3"
        for filename, code in (("release-manifest.sig", "RELEASE_SNAPSHOT_SIGNED_PACKAGE_REJECTED"),
                               ("release-lock.json", "RELEASE_SNAPSHOT_RELEASE_LOCK_MISMATCH"),
                               ("render.yaml", "RELEASE_SNAPSHOT_RENDER_DIGEST_MISMATCH")):
            with self.subTest(filename=filename):
                self.lock_path.write_text(json.dumps(self.lock))
                self.write_evidence(tag)
                path = self.render if filename == "render.yaml" else self.assets / filename
                path.write_bytes(b"not release evidence")
                with self.assertRaisesRegex(Rejected, f"^{code}$"):
                    load_verified_release(str(self.evidence), None)

    def test_rejects_live_installation_drift_before_writing(self):
        self.write_evidence("v1.2.3")
        release = load_verified_release(str(self.evidence), None)
        wrong_profile = replace(release, snapshot=release.snapshot | {"profile": "web-with-mattermost"})
        wrong_schema = replace(release, snapshot=release.snapshot | {"schemaHeads": HEADS | {"control-plane": 7}})
        for selected, drift, code in ((wrong_profile, False, "RELEASE_SNAPSHOT_SIGNED_INSTALLATION_DRIFT"),
                                      (wrong_schema, False, "RELEASE_SNAPSHOT_SIGNED_INSTALLATION_DRIFT"),
                                      (release, True, "RELEASE_SNAPSHOT_CHANGED")):
            with self.subTest(code=code, drift=drift):
                state = ReleaseState(selected, drift=drift)
                with patch.object(snapshot.bootstrap_completion, "verify_jobs"), \
                     patch.object(snapshot, "verify_readback") as verify:
                    with self.assertRaisesRegex(Rejected, f"^{code}$"):
                        snapshot.capture(state, TARGET, selected)
                self.assertEqual(verify.call_count, int(drift))

    def test_stock_readiness_failure_blocks_the_known_tag(self):
        self.write_evidence("v1.2.3")
        release = load_verified_release(str(self.evidence), None)
        state = ReleaseState(release)
        with patch.object(snapshot.bootstrap_completion, "verify_jobs"), \
             patch.object(snapshot, "verify_readback", side_effect=Rejected("LIVE_WORKLOAD_NOT_READY")):
            with self.assertRaisesRegex(Rejected, "^LIVE_WORKLOAD_NOT_READY$"):
                snapshot.capture(state, TARGET, release)
        self.assertEqual(state.installation_reads, 1)

    def test_rejects_core_and_other_platform_images_outside_lock(self):
        core = self.resources[1]["spec"]["template"]["spec"]["containers"][0]
        original = core["image"]
        core["image"] = self.ref("control-api-gateway")
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_CORE_IMAGE_MISMATCH$"):
            verify_release_images(self.resources, self.lock)
        core["image"] = original
        template = self.resources[1]["spec"]["template"]["spec"]
        template["initContainers"] = [{"image": self.ref("backup-controller").replace("pull.", "drift.")}]
        with self.assertRaisesRegex(Rejected, "^RELEASE_SNAPSHOT_LOCKED_IMAGE_MISMATCH$"):
            verify_release_images(self.resources, self.lock)


if __name__ == "__main__":
    unittest.main()
