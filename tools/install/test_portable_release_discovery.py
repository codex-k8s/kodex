"""Штатное обнаружение релизов с локальными подписями и имитацией GitHub."""

import json
import shlex
from unittest.mock import patch

import portable_release_discovery as panel
import test_portable_release_acquisition as fixture
from test_portable_kubernetes import DesktopFixture


class Discovery(DesktopFixture):
    def setUp(self):
        super().setUp()
        self.signed = fixture.SignedFixture(self)
        self.snapshot = self.signed.root / "installation-release.json"
        self.snapshot.write_text(json.dumps(dict(profile="web-only", tag="v0.1.0-prealpha.6",
                                                 schemaHeads=fixture.publisher.HEADS)))
        self.snapshot.chmod(0o600)
        # Discover не получает ключа, status использует только digest тестового издателя.
        original = self.signed.node.read_text()
        engine = original.split(' "$@"', 1)[0].split("exec ", 1)[1]
        self.signed.node.write_text('#!/bin/sh\ncase "$2" in\n'
            f'  discover) exec {engine} "$@" ;;\n'
            f'  status) exec {engine} "$@" --signer-sha256 {shlex.quote(self.signed.example.signer)} ;;\n'
            'esac\n' + original)
        self.fields = dict(channel="rc", tag=fixture.TAG, snapshot=str(self.snapshot), directory=str(self.root))

    def test_select_latest_by_channel_and_reject_duplicate_source(self):
        self.signed.git.write_text("#!/bin/sh\nprintf '%s\\trefs/tags/%s\\n' " +
                " ".join(f"{fixture.publisher.SOURCE} {tag}" for tag in ("v1.0.0", "v2.0.0-rc.2", "v2.0.0-rc.10")) + "\n")
        for channel, tag in (("stable", "v1.0.0"), ("rc", "v2.0.0-rc.10")):
            result = panel.check("discover", dict(self.fields, channel=channel, tag=""))
            self.assertEqual(result.selection, (tag, fixture.publisher.SOURCE, None))
        self.signed.git.write_text(self.signed.git.read_text()*2)
        with self.assertRaises(panel.wizard.Rejected):
            panel.check("discover", dict(self.fields, tag=""))

    def test_retired_snapshot_never_creates_a_report(self):
        snapshot = json.loads(self.snapshot.read_text())
        self.snapshot.write_text(json.dumps(snapshot | {"profile": "web-with-mattermost"}))
        for mode in ("status", "poll", "record"):
            with self.subTest(mode=mode), self.assertRaisesRegex(panel.wizard.Rejected, "^STAGE_INSTALLATION$"):
                panel.check(mode, self.fields)
        self.assertFalse((self.root / "desktop-release-check").exists())

    def test_exact_record_readback_and_reject_changed_source(self):
        self.assertIsNone(panel.check("status", self.fields).selection)
        poll = panel.check("poll", self.fields)
        report = panel.check("record", self.fields)
        self.assertEqual(report, poll)
        self.assertEqual(panel.check("status", self.fields), report)
        tag, source, digest = report.selection
        self.assertEqual((tag, source, digest), (fixture.TAG, fixture.publisher.SOURCE, self.signed.example.lock_sha))
        fields = dict(self.signed.fields, release_candidate=report.selection)
        review = panel.release.execute("release-review", fields)
        self.assertEqual((review.tag, review.revision, review.lock), report.selection)
        for binding in ((tag, "1"*40, digest), (tag, source, "2"*64)):
            with self.assertRaises(panel.wizard.Rejected):
                panel.release.execute("release-review", dict(fields, release_candidate=binding))
        self.snapshot.write_text(self.snapshot.read_text()+"\n")
        changed = panel.check("status", self.fields)
        self.assertIsNone(changed.selection)
        self.assertEqual(changed.summary, panel.MESSAGES["CONFIGURATION_CHANGED"])

    def test_failed_check_cannot_select_candidate_or_expose_diagnostics(self):
        self.signed.git.write_text("#!/bin/sh\necho 'sensitive-failure' >&2\nexit 1\n")
        with self.assertRaises(panel.wizard.Rejected) as error:
            panel.check("record", self.fields)
        self.assertNotIn("sensitive-failure", str(error.exception))
        self.assertEqual(panel.check("status", self.fields), panel.Result(panel.MESSAGES["CHECK_FAILED"]))
        self.snapshot.chmod(0o644)
        with self.assertRaises(panel.wizard.Rejected):
            panel.check("record", self.fields)

    def test_cancel_does_not_replace_record_or_accept_stale_selection(self):
        received = []
        window = panel.DiscoveryPanel(self.window(), received.append)
        with patch("tkinter.messagebox.askokcancel", return_value=False) as confirm, patch.object(panel, "check") as check:
            window.actions["record"].invoke()
            self.assertEqual(confirm.call_args.kwargs["default"], "cancel")
            check.assert_not_called()
        window.values["tag"].set(fixture.TAG)
        window.values["channel"].set(panel.CHANNELS["rc"])
        window.actions["discover"].invoke()
        self.idle(window)
        self.assertIsNotNone(window.selection)
        window.values["channel"].set(panel.CHANNELS["stable"])
        self.assertTrue(window.use.instate(("disabled",)))
        window.use.invoke()
        self.assertFalse(received)
