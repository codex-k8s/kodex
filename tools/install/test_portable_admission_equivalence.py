"""Предварительное наблюдение отказа допуска и независимый отчёт Control Center."""

import json
import os
from pathlib import Path
import subprocess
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

if (os.environ["KUBECONFIG"]!="/home/s/.kube/config" or a[0]!="--context=k3d-kodex"
    or not a[1].startswith("--cache-dir=/tmp/kodex-admission-watch-")
    or a[2:5]!=["--request-timeout=5s","-n","kodex-system"]):
    fail()
a=a[5:]
identity="c"*32
run="v20261005235959-"+"a"*40
name="mc-admit-"+identity+"-admit"
common=dict(namespace="kodex-system",id=identity,phase="admit",containers=[
    dict(name="admit",command=["/bin/sh","/opt/kodex/image-admission.sh","admit"])])
job=dict(common,name=name,uid="aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",managed="true",runId=run,
         serviceAccount="image-admission",automount=False,restartPolicy="Never")
pod=dict(common,name=name+"-fixture",uid="bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
         owners=[dict(name=name,kind="Job",uid=job["uid"],controller=True)])
if a[-2]=="-o" and a[-1].startswith("go-template="):
    if a[:-2]==["get","jobs","-l","kodex.dev/image-admission-orchestrated=true,kodex.dev/image-admission-phase=admit"]:
        emit([job])
    if a[:-2]==["get","job",name]:
        if mode=="foreign":
            (root/"replaced").touch()
            job["uid"]="dddddddd-dddd-dddd-dddd-dddddddddddd"
        emit(job)
    if a[:-2]==["get","pods","-l","kodex.dev/image-admission-id="+identity+",kodex.dev/image-admission-phase=admit"]:
        emit([pod])
if a==["--request-timeout=0","logs",pod["name"],"-c","admit","--follow","--tail=20"]:
    (root/"read").touch()
    print("private-diagnostic")
    diagnostic=dict(event="IMAGE_ADMISSION_DIAGNOSTIC",version=1,admissionRunId=run,
        artifactRef="imgart_synthetic",imageDigest="sha256:"+"a"*64,vulnerabilityEvidenceSha256="d"*64,
        recipeRef="imgrec_synthetic",recipeGeneration=2,buildRef="imgbld_synthetic",verdict="REJECTED",
        reason="VULNERABILITY",failureCode=None,blockingMatchCount=2,unresolvedNoFixMatchCount=1,
        highOrCriticalMatchCount=3,remediation=[dict(cve="CVE-2026-1234",package="synthetic-package",
            version="1.0.0",fixes=["1.0.1"])])
    print(json.dumps(dict(diagnostic,buildRef="imgbld_unrelated")))
    emit(diagnostic)
fail()
'''
APP = Path("/app")
OUTPUT = BASE / "pending.json"


@unittest.skipUnless(os.environ.get("DISPLAY"), "Xvfb required")
class AdmissionEquivalence(DesktopPair, unittest.TestCase):
    def test_build_report(self):
        app = Path(__file__).resolve().parents[2] / "services/staff/control-center"
        mounts = []
        for name in ("node_modules", "package.json", "src", "tsconfig.json", "tsconfig.app.json",
                     "tsconfig.node.json", "tsconfig.e2e.json", "vite.config.ts"):
            mounts.extend(("--ro-bind", app / name, APP / name))
        self.sandbox(__file__, "admission", STUB, mounts)

    def exercise(self):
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
                   KODEX_TEST_ADMISSION_PAIR="1", NO_COLOR="1", RAYON_NUM_THREADS="1")
        result = subprocess.run(["node", "node_modules/vitest/vitest.mjs", "run", "--maxWorkers=1", "--no-cache",
                                 "--configLoader", "runner", "src/features/role-images/admission-observation.test.ts"],
                                cwd=APP, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=38)
        self.safe((result.stdout+result.stderr).decode())
        self.assertEqual(result.returncode, 0, result.stderr.decode()[:800])
        line, = [row for row in result.stdout.decode().splitlines() if row.startswith("ADMISSION_PAIR ")]
        visible = json.loads(line.removeprefix("ADMISSION_PAIR "))
        self.assertEqual(len(visible), 9)
        self.assertEqual(visible, {field: pending[field] for field in visible})


if __name__ == "__main__":
    case = AdmissionEquivalence()
    case.prepare()
    case.exercise()
    print("PASS")
