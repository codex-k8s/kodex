"""Проверки public plan/render без SSH, subprocess либо изменений целевого host."""

import base64
import hashlib
import json
import os
from pathlib import Path
import stat
import struct
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from target import bootstrap_plan, canonical, network_policy, read_public, target_from_configuration, unique_object
from bootstrap import load_plan, preflight, read_helper


class PublicTargetTest(unittest.TestCase):
    """Проверяет exact destination, trust pins и immutable пути bootstrap."""

    def configuration(self):
        """Создаёт синтетический public target; никакого сетевого соединения нет."""
        key = struct.pack(">I", 11) + b"ssh-ed25519" + struct.pack(">I", 32) + bytes([1] * 32)
        return {"project_ref": "prj_fixture_1838", "owner": "example", "repository": "project", "address": "8.8.8.8", "user": "kdx_fixture",
                "host_key": "ssh-ed25519 " + base64.b64encode(key).decode(), "published_port": "8080", "runtime_image": "docker.io/library/python@sha256:" + "a" * 64,
                "ssh_secret_ref": "sec_fixture_1838"}

    def test_local_target_and_guest_binding(self):
        """Для одной локальной цели нужны полный документ, назначенный IP и доверенный план."""
        cfg = self.configuration()
        cfg["address"] = "172.23.1.40"
        with self.assertRaises(ValueError):
            target_from_configuration(cfg)
        doc = dict(cfg, port="22")
        del doc["ssh_secret_ref"]
        raw = canonical(doc)
        digest = hashlib.sha256(raw).hexdigest()
        from target import local_target
        from bootstrap import check_guest_address
        target = local_target(raw, digest)
        self.assertEqual(target["port"], 22)
        public = bytes([2] * 32)
        plan = bootstrap_plan(target, {hashlib.sha256(public).hexdigest(): base64.b64encode(public).decode()},
                              cfg["host_key"], "b" * 64, local_digest=digest)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "plan.json"
            path.write_bytes(canonical(plan))
            self.assertEqual(load_plan(path, plan["digest"]), plan)
            changed = dict(plan, target=dict(plan["target"], address="172.23.1.41"))
            path.write_bytes(canonical(changed))
            with self.assertRaises(ValueError):
                load_plan(path, plan["digest"])
        interface = {"flags": ["UP"], "addr_info": [{"local": cfg["address"], "family": "inet", "scope": "global"}]}
        check_guest_address(plan, [interface])
        for bad in ([], [dict(interface, flags=["UP", "LOOPBACK"])], [dict(interface, flags=[])],
                    [interface, interface], [dict(interface, addr_info=[{"local": "172.23.1.41"}])]):
            with self.assertRaises(ValueError):
                check_guest_address(plan, bad)
        for key, value in (("address", "8.8.8.8"), ("address", "169.254.169.254"), ("address", "::ffff:172.23.1.40"),
                           ("address", "host.test"), ("port", "2222"), ("port", 22), ("ssh_secret_ref", "sec_fixture_1838")):
            invalid = canonical(dict(doc, **{key: value}))
            with self.subTest(key=key), self.assertRaises(ValueError):
                local_target(invalid, hashlib.sha256(invalid).hexdigest())
        with self.assertRaises(ValueError):
            local_target(raw, "0" * 64)
        for reformatted in (raw + b"\n", raw.replace(b":", b": ", 1)):
            with self.assertRaises(ValueError):
                local_target(reformatted, hashlib.sha256(reformatted).hexdigest())

    def test_local_render_pins_workers_and_address(self):
        """Сверяет итоговые привязки и отклоняет расширение сети либо замену проекции."""
        from copy import deepcopy
        from local_profile import SERVICES, apply_profile
        doc = dict(self.configuration(), address="172.23.1.40", port="22")
        del doc["ssh_secret_ref"]
        raw = canonical(doc)
        digest = hashlib.sha256(raw).hexdigest()
        def metadata(name):
            return {"name": name, "namespace": "kodex-system"}
        resources = [{"kind": "NetworkPolicy", "metadata": metadata("integration-gateway-default-deny"),
                      "spec": {"policyTypes": ["Egress"], "podSelector": {"matchLabels": {"app.kubernetes.io/name": "integration-gateway"}}}}]
        for name in sorted(SERVICES):
            labels = {"app.kubernetes.io/name": name, "app.kubernetes.io/component": "integration-worker" if name == "integration-gateway" else name}
            resources.append({"kind": "Deployment", "metadata": metadata(name),
                              "spec": {"template": {"metadata": {"labels": labels}, "spec": {"containers": [{"name": name}]}}}})
        apply_profile(resources, raw, digest)
        apply_profile(resources, raw, digest, check=True)
        self.assertEqual(resources[-2]["data"]["target.json"].encode(), raw)
        self.assertEqual(resources[1]["spec"]["template"]["spec"]["containers"][0]["env"][1]["value"], digest)
        for modify in (
                lambda items: items[-1]["spec"]["egress"][0]["ports"][0].update(port=2222),
                lambda items: items[-1]["spec"]["egress"][0]["to"][0]["ipBlock"].update(cidr="172.23.1.0/24"),
                lambda items: items[-2].update(immutable=False),
                lambda items: items[1]["spec"]["template"]["spec"]["containers"][0]["env"].pop(),
                lambda items: items[0]["spec"].update(egress=[{"to": [{"ipBlock": {"cidr": "172.16.0.0/12"}}]}]),
                lambda items: items.append(deepcopy(items[-2]))):
            other = deepcopy(resources)
            modify(other)
            with self.assertRaises(ValueError):
                apply_profile(other, raw, digest, check=True)

    def test_application_target_is_independent_of_a_release(self):
        """Стабильный профиль v2 отделён от v1 и сохраняет цель при смене секрета."""
        configuration = self.configuration()
        original = target_from_configuration(configuration)
        configuration["runtime_image"] = "APPLICATION"
        application = target_from_configuration(configuration)
        self.assertNotEqual(original["ref"], application["ref"])
        configuration["ssh_secret_ref"] = "sec_fixture_1942"
        self.assertEqual(application, target_from_configuration(configuration))
        configuration["runtime_image"] = "APPLICATION:latest"
        with self.assertRaises(ValueError):
            target_from_configuration(configuration)

    def test_fifo_rejected_before_blocking_read(self):
        """Любое открытие канала без писателя должно быть неблокирующим, в том числе при повторной сверке."""
        original = os.open

        def guard(path, flags):
            self.assertTrue(flags & os.O_NONBLOCK)
            self.assertTrue(flags & os.O_NOFOLLOW)
            return original(path, flags)

        with tempfile.TemporaryDirectory() as directory:
            fifo = Path(directory, "pipe")
            os.mkfifo(fifo)
            with patch.object(os, "open", side_effect=guard) as opened:
                with self.assertRaises(ValueError):
                    read_public(fifo)
                with self.assertRaises(ValueError):
                    read_helper(fifo, "1" * 64)
                self.assertEqual(opened.call_count, 2)

    def test_helper_identity_mode_and_digest(self):
        """Общая проверка отклоняет подмену содержимого и доступные для записи программы."""
        content = b"fixture"
        expected = hashlib.sha256(content).hexdigest()
        with tempfile.TemporaryDirectory() as directory:
            helper = Path(directory, "helper")
            helper.write_bytes(content)
            helper.chmod(0o555)
            original = os.fstat

            def root_owned(fd):
                fields = list(original(fd))
                fields[stat.ST_UID] = 0
                return os.stat_result(fields)

            with patch.object(os, "fstat", side_effect=root_owned):
                self.assertEqual(read_helper(helper, expected), content)
                with self.assertRaisesRegex(ValueError, "digest rejected"):
                    read_helper(helper, "1" * 64)
                helper.chmod(0o775)
                with self.assertRaisesRegex(ValueError, "root-owned"):
                    read_helper(helper, expected)

    def test_exact_ipv4_and_ipv6_policy(self):
        """Каждый render содержит единственный exact destination TCP22 без wildcard."""
        for address, suffix in (("8.8.8.8", "/32"), ("2606:4700:4700::1111", "/128")):
            configuration = self.configuration()
            configuration["address"] = address
            policy = network_policy(target_from_configuration(configuration))
            self.assertEqual(policy["spec"]["egress"], [{"to": [{"ipBlock": {"cidr": address + suffix}}], "ports": [{"protocol": "TCP", "port": 22}]}])

    def test_rejects_nonliteral_private_and_option_injection(self):
        """Отклоняет private/CIDR/DNS, root, mutable image и подмену public pin."""
        for key, value in (("address", "127.0.0.1"), ("address", "100.64.0.1"), ("address", "8.8.8.8/32"), ("address", "example.com"),
                           ("user", "root"), ("host_key", "ssh-ed25519 AAAA"), ("runtime_image", "python:latest"), ("published_port", "8080;id")):
            configuration = self.configuration()
            configuration[key] = value
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                target_from_configuration(configuration)

    def test_plan_rejects_path_and_digest_substitution(self):
        """Проверяет public keys и все производные пути без операторских effects."""
        configuration = self.configuration()
        target = target_from_configuration(configuration)
        public = bytes([2] * 32)
        plan = bootstrap_plan(target, {hashlib.sha256(public).hexdigest(): base64.b64encode(public).decode()}, configuration["host_key"], "b" * 64)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "plan.json"
            path.write_bytes(canonical(plan))
            self.assertEqual(load_plan(path, plan["digest"]), plan)
            plan["helperPath"] = "/etc/passwd"
            path.write_bytes(canonical(plan))
            with self.assertRaises(ValueError):
                load_plan(path, plan["digest"])
        with self.assertRaises(ValueError):
            json.loads('{"target":1,"target":2}', object_pairs_hook=unique_object)

    def test_ubuntu26_still_requires_exact_host_identity(self):
        """Поддержка новой LTS не пропускает чужой host key к командам либо записи."""
        configuration = self.configuration()
        key = struct.pack(">I", 11) + b"ssh-ed25519" + struct.pack(">I", 32) + bytes([3] * 32)
        other_key = b"ssh-ed25519 " + base64.b64encode(key)
        plan = {"target": {"hostKey": configuration["host_key"]}}
        with patch("bootstrap.os.geteuid", return_value=0), \
                patch("bootstrap.Path.read_text", return_value='ID=ubuntu\nVERSION_ID="26.04"\n'), \
                patch("bootstrap.read_public", return_value=other_key), \
                patch("bootstrap.command") as command:
            with self.assertRaisesRegex(ValueError, "exact SSH host identity rejected"):
                preflight(plan, "/unused-helper")
            command.assert_not_called()

    def test_ubuntu26_rejects_writable_rootless_package(self):
        """Новая LTS проходит OS/pin/cgroup проверки, но не ослабляет проверку бинарей."""
        configuration = self.configuration()
        plan = {"target": {"hostKey": configuration["host_key"], "address": configuration["address"]}}

        def system_text(path, *args, **kwargs):
            """Подменяет только два неизменных системных источника preflight."""
            if str(path) == "/etc/os-release":
                return 'ID=ubuntu\nVERSION_ID="26.04"\n'
            if str(path) == "/sys/fs/cgroup/cgroup.controllers":
                return "cpu memory pids"
            self.fail("preflight read an unexpected system file")

        with patch("bootstrap.os.geteuid", return_value=0), \
                patch("bootstrap.Path.read_text", autospec=True, side_effect=system_text), \
                patch("bootstrap.read_public", return_value=configuration["host_key"].encode()), \
                patch("bootstrap.command", return_value=json.dumps([{"addr_info": [{"local": configuration["address"]}]}]).encode()) as command, \
                patch("bootstrap.os.stat", return_value=SimpleNamespace(st_mode=stat.S_IFREG | 0o777, st_uid=0)):
            with self.assertRaisesRegex(ValueError, "root-owned rootless Docker packages required"):
                preflight(plan, "/unused-helper")
            command.assert_called_once_with(["/usr/sbin/ip", "-json", "address", "show"])

    def test_unqualified_ubuntu_release_is_rejected_before_host_access(self):
        """Неизвестная для bootstrap версия закрыта до host key, subprocess и записи."""
        with patch("bootstrap.os.geteuid", return_value=0), \
                patch("bootstrap.Path.read_text", return_value='ID=ubuntu\nVERSION_ID="26.10"\n'), \
                patch("bootstrap.read_public") as read_public, patch("bootstrap.command") as command:
            with self.assertRaisesRegex(ValueError, "supported Ubuntu host required"):
                preflight({}, "/unused-helper")
            read_public.assert_not_called()
            command.assert_not_called()


class RevocationTest(unittest.TestCase):
    def test_only_exact_authorized_key_and_confirmed_closure_are_accepted(self):
        """Отзыв из мастера запрещён при постороннем ключе, подмене файла или владельца."""
        import os
        from bootstrap import authorized_line, verify_authorized

        with tempfile.TemporaryDirectory() as home:
            plan = dict(home=home, helperPath="/fixture", configurationPath="/fixture.json", authorizedKey="synthetic")
            folder = Path(home) / ".ssh"
            folder.mkdir(mode=0o700)
            path = folder / "authorized_keys"
            path.write_bytes(authorized_line(plan))
            path.chmod(0o600)
            verify_authorized(plan, os.getuid())
            with self.assertRaises(ValueError):
                verify_authorized(plan, os.getuid() + 1)
            with self.assertRaises(ValueError):
                verify_authorized(plan, os.getuid(), closed=True)
            path.write_bytes(authorized_line(plan) + b"other\n")
            with self.assertRaises(ValueError):
                verify_authorized(plan, os.getuid())
            path.write_bytes(b"")
            verify_authorized(plan, os.getuid(), closed=True)
            path.rename(folder / "other")
            path.symlink_to(folder / "other")
            with self.assertRaises(ValueError):
                verify_authorized(plan, os.getuid(), closed=True)

    def test_uid_change_blocks_revocation_before_writes(self):
        from types import SimpleNamespace
        from unittest.mock import patch
        import bootstrap

        plan = {"digest": "spec", "home": "/home/fixture", "target": {"ref": "target", "user": "fixture"}}
        with patch.object(bootstrap, "paths", return_value=("marker", "unit")), \
                patch.object(bootstrap, "read_public", return_value=b'{"planDigest":"spec","targetRef":"target","uid":5432}'), \
                patch.object(bootstrap.pwd, "getpwnam", return_value=SimpleNamespace(pw_dir=plan["home"], pw_uid=5432)), \
                patch.object(bootstrap, "review_rollback", return_value={"uid": 7777}), \
                patch.object(bootstrap, "atomic_file") as write, patch.object(bootstrap, "command") as run:
            for uid in (5432, 5433):
                with self.assertRaises(ValueError):
                    bootstrap.rollback(plan, uid)
            write.assert_not_called()
            run.assert_not_called()


if __name__ == "__main__":
    unittest.main()
