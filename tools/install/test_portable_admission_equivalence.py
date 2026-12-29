"""Команда сборки, проекция сканера и сверка результата с отчётом Control Center."""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

from test_portable_trust_fixture import BASE, DesktopPair


STUB = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import json, os, sys
root = Path("/fixture")
mode = (root/"mode").read_text()
a = sys.argv[1:]
def fail():
    (root/"unexpected").touch()
    sys.exit(2)

def emit(value):
    print(json.dumps(value))
    sys.exit(0)

phase=mode if mode in ("scan","sign") else "admit"
cache="watch" if phase=="admit" else "phase"
if (os.environ["KUBECONFIG"]!="/home/s/.kube/config" or a[0]!="--context=k3d-kodex"
    or not a[1].startswith("--cache-dir=/tmp/kodex-admission-"+cache+"-")
    or a[2:5]!=["--request-timeout=5s","-n","kodex-system"]):
    fail()
a=a[5:]
identity="c"*32
run="v20261005235959-"+"a"*40
name="mc-admit-"+identity+"-"+phase
common=dict(namespace="kodex-system",id=identity,phase=phase,containers=[
    dict(name=phase,command=["/bin/sh","/opt/kodex/image-admission.sh",phase])])
job=dict(common,name=name,uid="aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",managed="true",runId=run,
         serviceAccount="image-admission",automount=False,restartPolicy="Never")
pod=dict(common,name=name+"-fixture",uid="bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
         owners=[dict(name=name,kind="Job",uid=job["uid"],controller=True)])
if phase!="admit":
    job["serviceAccount"]="kodex-image-scanner" if phase=="scan" else "kodex-image-signer"
    pod["termination"]=dict(reason="Completed",exitCode=0,signal=0,startedAt="2026-10-06T00:01:00Z",
                            finishedAt="2026-10-06T00:01:30Z")
if mode=="denied":
    (root/"denied").touch()
    print("private-diagnostic",file=sys.stderr)
    sys.exit(1)
if a[-2]=="-o" and a[-1].startswith("go-template="):
    if a[:-2]==["get","jobs","-l","kodex.dev/image-admission-orchestrated=true,kodex.dev/image-admission-phase=admit"]:
        emit([job])
    if a[:-2]==["get","job",name]:
        if mode=="foreign":
            (root/"replaced").touch()
            job["uid"]="dddddddd-dddd-dddd-dddd-dddddddddddd"
        emit(job)
    if a[:-2]==["get","pods","-l","kodex.dev/image-admission-id="+identity+",kodex.dev/image-admission-phase="+phase]:
        emit([pod])
if a in (["--request-timeout=0","logs",pod["name"],"-c","admit","--follow","--tail=20"],
         ["logs",pod["name"],"-c","admit","--tail=20"]):
    (root/"read").touch()
    print("private-diagnostic")
    diagnostic=json.loads((root/"projection").read_bytes())
    print(json.dumps(dict(diagnostic,buildRef="imgbld_unrelated",artifactRef="imgart_unrelated")))
    emit(diagnostic)
fail()
'''
APP = Path("/app")
OUTPUT = BASE / "pending.json"
RUN = "v20261005235959-" + "a"*40
JOB = "mc-admit-" + "c"*32 + "-"


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class AdmissionEquivalence(DesktopPair, unittest.TestCase):
    def test_build_report(self):
        app = Path(__file__).resolve().parents[2] / "services/staff/control-center"
        mounts = []
        for name in ("node_modules", "package.json", "src", "tsconfig.json", "tsconfig.app.json",
                     "tsconfig.node.json", "tsconfig.e2e.json", "vite.config.ts"):
            mounts.extend(("--ro-bind", app / name, APP / name))
        root = Path(__file__).resolve().parents[2]
        mounts.extend(("--tmpfs", "/work", "--ro-bind", root/"deploy/k8s/base/image-supply-chain/image-admission.sh",
                       "/src/image-admission.sh"))
        for name in ("jq","sha256sum","awk","base64","tr","rm"):
            mounts.extend(("--ro-bind", Path(shutil.which(name)).resolve(), BASE/name))
        env = {k: os.environ[k] for k in ("PATH","HOME","GOCACHE","GOPATH","GOMODCACHE","TMPDIR") if k in os.environ}
        env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off",
                   CGO_ENABLED="0", GOMAXPROCS="1", GOMEMLIMIT="620MiB")
        with tempfile.TemporaryDirectory() as tmp:
            name="image-vulnerability-report-validator"
            subprocess.run(["go","build","-mod=readonly","-buildvcs=false","-p=1","-o",Path(tmp,name),"./cmd/"+name],
                           cwd=root/"services/jobs/role-image-builder", env=env, timeout=300, check=True)
            mounts.extend(("--ro-bind",Path(tmp,name),BASE/name))
            self.sandbox(__file__, "admission", STUB, mounts, timeout=100)

    def projection(self):
        source = Path("/src/image-admission.sh").read_text()
        def function(name):
            match = re.search(r"^"+name+r"\(\) \{\n[\s\S]*?^\}", source, re.MULTILINE)
            self.assertIsNotNone(match)
            return match.group()
        def finding(name, advisory, severity, fixes):
            return dict(artifact=dict(name=name, type="npm", version="1.0.0"),
                        vulnerability=dict(id=advisory,severity=severity,
                            fix=dict(state="fixed" if fixes else "not-fixed",versions=fixes)))
        claim = dict(artifactId="imgart_synthetic",manifestDigest="sha256:"+"a"*64,
                     admissionAttemptRef="imgadm_synthetic",admissionAttempt=1,
                     scopeKind="ORGANIZATION",organizationRef="org_synthetic",projectRef="",
                     recipeId="imgrec_synthetic",recipeVersion=3,recipeGeneration=2,
                     buildId="imgbld_synthetic",buildVersion=5,buildAttempt=1,
                     policyRevision=1,policySHA256="f"*64)
        work = Path("/work/evidence.readback")
        work.mkdir()
        (work.parent/"owner-claim.json").write_text(json.dumps(claim))
        fixed = finding("synthetic-package","CVE-2026-1234","High",["1.0.1"])
        scanner = dict(matches=[fixed,fixed,finding("unfixed-package","CVE-2026-1234","High",[])],
                       ignoredMatches=[finding("suppressed-package","SYNTHETIC-1234","Unknown",[])],
                       kodexPolicy=dict(schema="kodex.dev/fix-available-high-or-critical/v1",policyRevision=1,
                            policySHA256=claim["policySHA256"],highOrCriticalMatchCount=3,
                            blockingMatchCount=2,unresolvedNoFixMatchCount=1))
        raw = json.dumps(scanner).encode()
        digest = hashlib.sha256(raw).hexdigest()
        (work/"vulnerability.json").write_bytes(raw)
        (work/"sbom.json").write_text("{}")
        self.cli(["/bin/sh","-eu","-"],data=(function("create_vulnerability_projection")+
                    "\ncreate_vulnerability_projection /work/evidence.readback\n").encode())
        (work/"vulnerability-report.next.json").rename(work/"vulnerability-report.json")
        receipt = dict(artifactId=claim["artifactId"],imageDigest=claim["manifestDigest"],
                       admissionAttemptRef=claim["admissionAttemptRef"],admissionAttempt=1,
                       verdict="REJECTED",vulnerabilityEvidenceSHA256=digest,riskAcceptanceSHA256="")
        (work/"admission.receipt.json").write_text(json.dumps(receipt))
        stdout = self.cli(["/bin/sh","-eu","-"],data=(function("emit_admission_diagnostic")+
                    "\nADMISSION_RUN_ID="+RUN+"\nemit_admission_diagnostic\n").encode())
        self.assertNotIn("synthetic-package", stdout)
        self.assertEqual(json.loads(stdout)["version"], 2)
        (BASE/"projection").write_text(stdout)
        return digest

    def exercise(self):
        digest = self.projection()
        for phase in ("scan","sign"):
            self.mode(phase)
            observed = self.cli(["node","tools/diagnostics/watch-image-admission-phase.mjs",
                                 "--job-ref",JOB+phase,"--admission-run-id",RUN,"--timeout-seconds","5"])
            terminal = json.loads(observed.splitlines()[-1])
            self.assertEqual((terminal["event"],terminal["admissionRunId"],terminal["phase"],terminal["exitCode"]),
                             ("PHASE_TERMINATION_OBSERVED",RUN,phase,0))
        command = ["node", "tools/diagnostics/watch-image-admission.mjs", "--recipe-ref", "imgrec_synthetic",
                   "--recipe-generation", "2", "--build-ref", "imgbld_synthetic", "--pending-output", OUTPUT,
                   "--timeout-seconds"]
        self.mode("foreign")
        attempt = subprocess.run([*command, "2"], stdin=subprocess.DEVNULL, capture_output=True, timeout=9)
        self.safe((attempt.stdout+attempt.stderr).decode())
        self.assertEqual(attempt.returncode, 2)
        self.assertEqual(json.loads(attempt.stdout.splitlines()[-1])["observation"], "UNKNOWN_NO_DIAGNOSTIC")
        self.assertTrue((BASE / "replaced").exists())
        self.assertFalse(OUTPUT.exists() or (BASE / "read").exists())

        self.mode("ready")
        events = self.cli([*command, "8"])
        self.assertNotIn("synthetic-package", events)
        self.assertEqual(json.loads(events.splitlines()[-1])["event"], "OBSERVED_PENDING_OWNER_CONFIRMATION")
        self.assertEqual(OUTPUT.stat().st_mode & 0o777, 0o600)
        pending = json.loads(OUTPUT.read_bytes())
        self.assertEqual(pending["confirmation"], "PENDING_OWNER_CONFIRMATION")
        self.assertEqual(pending["reason"], "VULNERABILITY")
        self.assertFalse((BASE / "unexpected").exists())

        # Отдельный процесс получает только синтетический ответ API из оснастки
        # веб-приложения. Закрытое наблюдение CLI остаётся в каталоге оператора.
        env = dict(PATH=str(BASE), HOME="/tmp", LANG="C.UTF-8", KODEX_DEV_CACHE_DIR="/tmp/vite",
                   KODEX_TEST_ADMISSION_PAIR=digest, NO_COLOR="1", RAYON_NUM_THREADS="1")
        result = subprocess.run(["node", "node_modules/vitest/vitest.mjs", "run", "--maxWorkers=1", "--no-cache",
                                 "--configLoader", "runner", "src/features/role-images/admission-observation.test.ts"],
                                cwd=APP, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=38)
        self.safe((result.stdout+result.stderr).decode())
        self.assertEqual(result.returncode, 0, result.stderr.decode()[:800])
        line, = [row for row in result.stdout.decode().splitlines() if row.startswith("ADMISSION_PAIR ")]
        visible = json.loads(line.removeprefix("ADMISSION_PAIR "))
        self.assertEqual(len(visible), 14)
        self.assertEqual(visible, {field: pending[field] for field in visible})
        confirmed = BASE/"known.json"
        check = ["node","tools/diagnostics/watch-image-admission.mjs","--job-ref",JOB+"admit",
                 "--admission-run-id",RUN,"--artifact-ref",visible["artifactRef"],
                 "--image-digest",visible["imageDigest"],"--output",confirmed,"--timeout-seconds"]
        self.mode("denied")
        attempt = subprocess.run([*check,"1"],stdin=subprocess.DEVNULL,capture_output=True,timeout=9)
        self.safe((attempt.stdout+attempt.stderr).decode())
        self.assertEqual(attempt.returncode,2)
        self.assertTrue((BASE/"denied").exists())
        self.assertFalse(confirmed.exists())
        self.mode("ready")
        event = json.loads(self.cli([*check,"6"]).splitlines()[-1])
        self.assertFalse(event.pop("remediationSaved"))
        self.assertTrue(event.pop("diagnosticSaved"))
        self.assertEqual(confirmed.stat().st_mode & 0o777, 0o600)
        self.assertEqual(json.loads(confirmed.read_bytes()),event)
        self.assertEqual(event,{k:v for k,v in pending.items() if k!="confirmation"})
        self.assertFalse((BASE/"unexpected").exists())


if __name__ == "__main__":
    case = AdmissionEquivalence()
    case.prepare()
    case.exercise()
    print("PASS")
