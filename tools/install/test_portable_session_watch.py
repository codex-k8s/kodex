"""Проверка наблюдения за архивом на синтетической конфигурации без сетевых обращений."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import time
from unittest.mock import patch

from test_portable_kubernetes import DesktopFixture
import portable_session_watch as panel

SESSION = "ses_fixture01"
ORG = "org_fixture01"
PROJECT = "prj_fixture01"
PRIVATE = "private-fixture-content"
CONNECTION = {
    "current-context": panel.CONTEXT,
    "contexts": [{"name": panel.CONTEXT, "context": {"cluster": "fixture", "user": "fixture"}}],
    "clusters": [{"name": "fixture", "cluster": {"server": "https://127.0.0.1:12345"}}],
    "users": [{"name": "fixture", "user": {"token": PRIVATE}}],
}
WORKER = {"podRef": "worker-test-1", "jobRef": "job-test-1"}


def line(event, **fields):
    value = {"event": event, **fields}
    if event != "WATCH_FINISHED":
        value.setdefault("sessionRef", SESSION)
    return (json.dumps(value) + "\n").encode()


START = line("WATCH_STARTED")
BOUND = line("PVC_BINDING_VERIFIED")
OBSERVED = line("WORKER_OBSERVED", **WORKER)
END = line("WATCH_FINISHED", observation="WORKER_OBSERVED")
ABSENT = line("WATCH_FINISHED", observation="UNKNOWN_NO_WORKER")
FAILURE = line("WORKER_LOG_STAGE", stage="TASK_BINDING_INVALID", **WORKER)


class SessionWatch(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.config = self.root / "fixture"
        self.config.touch(mode=0o600)
        self.config.write_text(PRIVATE)
        self.fields = dict(context=panel.CONTEXT, kubeconfig=str(self.config), organization=ORG, project=PROJECT,
                           session=SESSION, seconds="1")
        self.enterContext(patch.object(panel, "CONFIG", self.config))
        self.view = json.loads(json.dumps(CONNECTION))

    def observe(self, data, **changes):
        def fake(command, timeout, *, kubeconfig, keep=4096):
            self.assertEqual(kubeconfig, str(self.config))
            self.assertNotIn(PRIVATE, repr(command))
            self.assertEqual(command[2:4], ["node", str(panel.WATCHER)])
            self.assertEqual(keep, panel.LIMIT)
            self.assertEqual(timeout, int(self.fields["seconds"]) + 57)
            return data

        with patch.object(panel, "invoke", side_effect=fake) as called:
            result = panel.execute("watch", self.fields | changes)
        self.assertNotIn(PRIVATE, result)
        return result, called

    def test_scope_and_arguments_fail_before_process(self):
        for changes in ({"context": "other"}, {"kubeconfig": "/unrelated"}, {"session": "--help"},
                        {"session": "ses_value\ninvalid"}, {"organization": "ses_fixture"}, {"project": "prj_../abc"},
                        {"seconds": "0"}, {"seconds": "181"}, {"seconds": "1.5"}):
            result, process = self.observe(b"", **changes)
            self.assertIn(result, (panel.SCOPE, panel.INPUT))
            process.assert_not_called()
        self.config.chmod(0o644)
        self.assertEqual(self.observe(b"")[0], panel.SCOPE)
        self.config.unlink()
        self.config.symlink_to(self.root)
        self.assertEqual(self.observe(b"")[0], panel.SCOPE)

    def test_unavailable_or_incomplete_is_never_success(self):
        self.assertEqual(self.observe(START + ABSENT)[0], panel.UNBOUND)
        self.assertEqual(self.observe(START + BOUND + ABSENT)[0], panel.NO_WORKER)
        for invalid in (b"", START, START + OBSERVED + END, START + BOUND + END,
                        START + BOUND + FAILURE + END, START + BOUND + OBSERVED + ABSENT,
                        START + BOUND + OBSERVED + line("WORKER_LOG_STAGE", stage=PRIVATE, **WORKER) + END,
                        START + BOUND + OBSERVED + line("WORKER_LOG_STAGE", stage="UNKNOWN", sessionRef="ses_other", **WORKER) + END,
                        START + BOUND + OBSERVED + FAILURE + END + PRIVATE.encode(),
                        b"x" * panel.LIMIT, b'{"event":"WATCH_STARTED","event":"WATCH_FINISHED"}\n'):
            self.assertEqual(self.observe(invalid)[0], panel.UNKNOWN)

    def test_bound_report_no_project_or_log_disclosure(self):
        self.fields["seconds"] = "180"
        unknown = line("WORKER_LOG_STAGE", stage="UNKNOWN", shape={"text": PRIVATE}, **WORKER)
        result, calls = self.observe(START + BOUND + OBSERVED + unknown + FAILURE * 2 + END +
                                     line("WORKER_LOG_UNAVAILABLE", **WORKER), project="")
        self.assertEqual(result.count("TASK_BINDING_INVALID"), 1)
        self.assertIn("недоступно", result)
        for text in (SESSION, ORG, WORKER["podRef"], WORKER["jobRef"]):
            self.assertNotIn(text, result)
        commands = [call.args[0] for call in calls.call_args_list]
        self.assertNotIn("--project-ref", commands[-1])
        self.assertFalse(Path(commands[-1][1].removeprefix("TMPDIR=")).exists())

    def test_config_change_and_timeout_discard_the_result(self):
        def replaced(*_args, **_kwargs):
            self.config.write_text("changed")
            return START + BOUND + OBSERVED + FAILURE + END
        with patch.object(panel, "invoke", side_effect=replaced):
            self.assertEqual(panel.execute("watch", self.fields), panel.UNKNOWN)
        with patch.object(panel, "invoke", side_effect=panel.wizard.Rejected(PRIVATE)):
            self.assertEqual(panel.execute("watch", self.fields), panel.ACCESS)

    def test_hidden_window_blocks_reentry_and_resets_stale_report(self):
        window = panel.SessionWatchPanel(self.window(), panel.CONTEXT, str(self.config))
        for key in ("session", "organization", "project", "seconds"):
            window.values[key].set(self.fields[key])
        with patch.object(panel, "execute", return_value=panel.NO_WORKER) as execute:
            window.actions["watch"].invoke()
            self.assertTrue(window.actions["watch"].instate(("disabled",)))
            window.actions["watch"].invoke()
            self.idle(window)
            execute.assert_called_once_with("watch", self.fields)
        self.assertEqual(window.status.get(), panel.NO_WORKER)
        window.values["session"].set("ses_changed")
        self.assertNotEqual(window.status.get(), panel.NO_WORKER)

    def synthetic_watcher(self):
        # У тестового экземпляра CLI меняется только фиксированный путь к kubeconfig.
        # PATH содержит ровно Node и синтетический kubectl. Реальный клиент недоступен.
        node = shutil.which("node")
        self.assertIsNotNone(node)
        (self.root / "node").symlink_to(node)
        script = self.root / "watch.mjs"
        script.write_text(panel.WATCHER.read_text().replace("/home/s/.kube/config", str(self.config)))
        fake = self.root / "kubectl"
        fake.write_text(self.client_script())
        fake.chmod(stat.S_IRWXU)
        self.enterContext(patch.dict(os.environ, PATH=str(self.root), WATCH_PRIVATE_FIXTURE=PRIVATE))
        self.enterContext(patch.object(panel, "WATCHER", script))

    @staticmethod
    def client_script():
        """Один клиент для отдельного наблюдателя и штатных путей внутри Bubblewrap."""
        return """#!/usr/bin/python3 -I
import hashlib, json, os, sys
from pathlib import Path
root = Path(__file__).parent
config = Path(os.environ["KUBECONFIG"])
args = sys.argv[1:]
assert 'WATCH_PRIVATE_FIXTURE' not in os.environ
assert '--context=k3d-kodex' in args and args[args.index('-n')+1]=='kodex-runtime'
def digest(value):
    return hashlib.sha256(value.encode()).hexdigest()[:16]
session, org, project = 'ses_fixture01', 'org_fixture01', 'prj_fixture01'
volume = 'runtime-session-' + digest(session)
mode = (root / 'mode').read_text()
if 'config' in args:
    assert config == root / 'fixture' or (config == Path('/home/s/.kube/config') and config.samefile(root / 'fixture'))
    assert all(value in args for value in ('--minify','--flatten','--raw'))
    print(config.read_text())
    if mode=='changed-before-access':
        config.write_text('changed')
    raise SystemExit(0)
assert config.name=='connection.json' and config.stat().st_mode & 0o777==0o600
assert config.parent.stat().st_mode & 0o777==0o700
assert json.loads(config.read_text())['users'][0]['user']['token']=='private-fixture-content'
(root / 'snapshot').write_text(str(config))
if 'auth' in args:
    assert 'can-i' in args and '--quiet' in args
    if mode=='changed-running':
        (root/'fixture').write_text('changed')
    with (root / 'access').open('a') as calls:
        calls.write(' '.join(args[args.index('can-i')+1:-1])+'\\n')
    if mode=='denied' and '--subresource=log' in args:
        print('private-fixture-content', file=sys.stderr)
        raise SystemExit(1)
elif 'pvc' in args:
    assert volume in args
    (root/'network-read').touch()
    print(json.dumps(dict(uid='pvc',phase='Bound',deleting=False,managed='true',session=digest(session),
                          organization=digest(org),project=digest(project))))
elif 'pods' in args:
    print(json.dumps([dict(uid='pod',name='pod-one',managed='true',phase='Running',worker=True,pvcs=[volume],
                           owners=[dict(uid='job',kind='Job',name='job-one',controller=True)])]))
elif 'job' in args:
    print(json.dumps(dict(uid='job',managed='true',pvcUID='pvc')))
elif 'logs' in args:
    assert 'worker' in args and '--tail=20' in args and 'pod-one' in args
    (root/'follow').touch()
    print('private-fixture-content')
    print('session archive worker failed: read session archive task')
else:
    raise SystemExit(1)
"""

    def observe_fixture(self, mode, **changes):
        self.config.write_text(json.dumps(self.view))
        (self.root / "mode").write_text(mode)
        for key in ("snapshot", "access", "network-read", "follow"):
            (self.root / key).unlink(missing_ok=True)
        result = panel.execute("watch", self.fields | changes)
        self.assertNotIn(PRIVATE, result)
        snapshot = self.root / "snapshot"
        if snapshot.exists():
            self.assertFalse(Path(snapshot.read_text()).exists())
        return result

    def test_target_and_grants_are_checked_before_watching(self):
        self.synthetic_watcher()
        for section, key, value in (("users", "exec", {}), ("users", "auth-provider", {}),
                                    ("users", "as", "other"), ("users", "tokenFile", "foreign"),
                                    ("clusters", "insecure-skip-tls-verify", True),
                                    ("clusters", "server", "http://127.0.0.1")):
            self.view = json.loads(json.dumps(CONNECTION))
            self.view[section][0][section[:-1]][key] = value
            self.assertEqual(self.observe_fixture("wrong"), panel.ACCESS)
            self.assertFalse((self.root / "access").exists())
        self.view = CONNECTION
        self.assertEqual(self.observe_fixture("denied"), panel.ACCESS)
        self.assertFalse((self.root / "network-read").exists())
        self.assertEqual((self.root / "access").read_text().splitlines(), [
            "get persistentvolumeclaims/runtime-session-" + hashlib.sha256(SESSION.encode()).hexdigest()[:16],
            "list pods", "get jobs.batch", "get pods", "get pods --subresource=log"])

    def test_switch_before_or_during_observation_never_retargets_reads(self):
        self.synthetic_watcher()
        self.assertEqual(self.observe_fixture("changed-before-access"), panel.ACCESS)
        self.assertFalse((self.root / "access").exists())
        self.assertEqual(self.observe_fixture("changed-running"), panel.ACCESS)
        self.assertTrue((self.root / "follow").exists())

    def test_interrupted_cli_removes_private_snapshot(self):
        self.synthetic_watcher()
        self.config.write_text(json.dumps(self.view))
        (self.root / "mode").write_text("normal")
        command = ["node", str(panel.WATCHER), "--session-ref", SESSION, "--organization-ref", ORG,
                   "--project-ref", PROJECT, "--timeout-seconds", "30"]
        with subprocess.Popen(command, env={"PATH": str(self.root), "KUBECONFIG": str(self.config)},
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
            try:
                deadline = time.monotonic() + 10
                while not (self.root / "follow").exists():
                    self.assertIsNone(child.poll())
                    self.assertLess(time.monotonic(), deadline)
                    time.sleep(0.02)
                child.terminate()
                stdout, stderr = child.communicate(timeout=6)
                self.assertNotEqual(child.returncode, 0)
                self.assertIn(b"WATCH_FAILED", stderr)
                self.assertNotIn(PRIVATE.encode(), stdout + stderr)
                self.assertFalse(Path((self.root / "snapshot").read_text()).exists())
            finally:
                if child.poll() is None:
                    child.kill()

    def test_real_watcher_on_synthetic_pvc_and_worker(self):
        self.synthetic_watcher()
        self.assertIn("TASK_READ_FAILED", self.observe_fixture("normal"))
        self.assertTrue((self.root / "follow").exists())
        self.assertEqual(self.observe_fixture("normal", project="prj_foreign"), panel.UNBOUND)
        self.assertFalse((self.root / "follow").exists())
