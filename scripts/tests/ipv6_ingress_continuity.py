"""Проверка непрерывности TLS при частичном отказе IPv6-моста на соседнем порту."""

import asyncio
from collections import Counter
import json
import os
from pathlib import Path
import socket
import ssl
import subprocess
import time
import uuid

ADDRESS = "2600:abcd:abcd::1"
PREFIX = "kodex-ipv6-ingress-bridge"
UNITS = Path("/tmp/units/etc/systemd/system")
PROXY = "/usr/lib/systemd/systemd-socket-proxyd"
PORTS = (80, 443)
HOST = "fixture.invalid"
STAGES = ("before", "repeat", "failure", "recovery", "after")


class Bridge:
    """Модель systemctl с реальными процессами и фиксированным набором команд."""

    def __init__(self):
        self.processes = {}
        self.invocations = {}
        self.enabled = set()
        self.starts = Counter()
        self.inject = False
        self.error = None

    async def stop(self, port):
        proc = self.processes.pop(port, None)
        if proc and proc.returncode is None:
            proc.kill()
            await proc.wait()

    async def start(self, port):
        # Команду из файла не исполняем. Проверяем точное соответствие
        # шаблону и подставляем непривилегированные порты только на lo.
        assert port not in self.processes
        name = f"{PREFIX}-{port}"
        options = ["--connections-max=256", "--exit-idle-time=5min"]
        service = (UNITS / f"{name}.service").read_text().splitlines()
        listener = (UNITS / f"{name}.socket").read_text().splitlines()
        assert f"ExecStart={PROXY} {' '.join(options)} 127.0.0.1:{port}" in service
        assert f"ListenStream=[{ADDRESS}]:{port}" in listener and "BindIPv6Only=ipv6-only" in listener
        target = 10000 + port
        proc = await asyncio.create_subprocess_exec(
            "/usr/bin/systemd-socket-activate", f"--listen=[::1]:{target}",
            PROXY, *options, f"127.0.0.1:{target}", stderr=asyncio.subprocess.DEVNULL,
        )
        self.processes[port] = proc
        self.starts[port] += 1
        self.invocations[port] = uuid.uuid4().hex
        # Первое соединение активирует прокси. До внедрения отказа
        # убеждаемся, что ответ прошёл через запущенный процесс.
        async with asyncio.timeout(2):
            while proc.returncode is None:
                try:
                    reader, writer = await connect(port)
                    break
                except ConnectionRefusedError:
                    await asyncio.sleep(.01)
            else:
                raise RuntimeError("Proxy did not start")
            await request(reader, writer, b"/")
            writer.close()
            await writer.wait_closed()
            assert os.readlink(f"/proc/{proc.pid}/exe") == PROXY
        if port == 80 and self.inject:
            self.inject = False
            proc.kill()
            await proc.wait()

    def show(self, unit, port):
        path = UNITS / unit
        if not path.is_file():
            return 4, "LoadState=not-found\nActiveState=inactive\nFragmentPath=\nDropInPaths=\n"
        active = "inactive"
        if port in self.processes:
            active = "active" if self.processes[port].returncode is None else "failed"
        details = f"LoadState=loaded\nFragmentPath={path}\nDropInPaths=\nNeedDaemonReload=no\n"
        if unit.endswith(".service"):
            return 0, details + f"ActiveState={active}\nUnitFileState=static\n"
        enabled = "enabled" if port in self.enabled else "disabled"
        invocation = self.invocations[port]
        return 0, (details + f"ActiveState=active\nUnitFileState={enabled}\nSubState=running\n"
                   f"InvocationID={invocation}\nListen=[{ADDRESS}]:{port} (Stream)\n")

    async def command(self, args):
        if args == ["daemon-reload"]:
            return 0, ""
        for port in PORTS:
            service = f"{PREFIX}-{port}.service"
            listener = f"{PREFIX}-{port}.socket"
            if args[0] == "show" and args[-1] in (service, listener):
                return self.show(args[-1], port)
            if args == ["enable", listener]:
                self.enabled.add(port)
            elif args == ["stop", service]:
                await self.stop(port)
            elif args == ["restart", listener]:
                await self.start(port)
            elif args != ["reset-failed", service, listener]:
                continue
            return 0, ""
        raise RuntimeError("Unsupported systemctl operation")

    async def handle(self, reader, writer):
        try:
            result = await self.command(json.loads(await reader.readline()))
        except Exception as error:
            self.error = error
            result = 1, ""
        writer.write(json.dumps(result).encode() + b"\n")
        await writer.drain()
        writer.close()

    async def run(self, mode="apply", expected_error=""):
        proc = await asyncio.create_subprocess_exec(
            "/bin/bash", "/bridge.sh", "--mode", mode, "--server-public-ipv6-address", ADDRESS,
            stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.PIPE,
        )
        _, error = await asyncio.wait_for(proc.communicate(), timeout=8)
        if self.error:
            raise self.error
        if expected_error:
            assert proc.returncode == 1 and error.decode().strip().endswith(expected_error), error
        else:
            assert proc.returncode == 0, error


async def connect(port):
    options = {"ssl": ssl.create_default_context(cafile="cert"), "server_hostname": HOST} if port == 443 else {}
    return await asyncio.open_connection("::1", 10000 + port, **options)


async def request(reader, writer, target):
    writer.write(b"GET " + target + b" HTTP/1.1\r\nHost: fixture.invalid\r\n\r\n")
    await writer.drain()
    headers = await reader.readuntil(b"\r\n\r\n")
    assert headers.startswith(b"HTTP/1.1 200 ")
    assert await reader.readexactly(len(target)) == target


class Traffic:
    """Сверяем каждую доставку с уникальной меткой запроса, включая неверные повторы."""

    def __init__(self):
        self.stage = STAGES[0]
        self.sent = set()
        self.seen = Counter()
        self.completed = Counter()
        self.finished = False

    async def respond(self, reader, writer):
        try:
            while True:
                data = await reader.readuntil(b"\r\n\r\n")
                target = data.split()[1]
                if target != b"/":
                    self.seen[target] += 1
                length = str(len(target)).encode()
                writer.write(b"HTTP/1.1 200 OK\r\nContent-Length: " + length + b"\r\n\r\n" + target)
                await writer.drain()
        except asyncio.IncompleteReadError:
            pass
        finally:
            writer.close()

    async def client(self, number):
        # Первые восемь соединений нельзя переоткрывать даже однократно.
        # Два остальных клиента устанавливают TLS заново на каждый запрос.
        conn = None
        index = 0
        while not self.finished:
            async with asyncio.timeout(2):
                stage = self.stage
                if conn is None:
                    conn = await connect(443)
                index += 1
                target = f"/{number}-{index}".encode()
                self.sent.add(target)
                await request(*conn, target)
                self.completed[stage, number] += 1
                if number >= 8:
                    conn[1].close()
                    await conn[1].wait_closed()
                    conn = None
            await asyncio.sleep(.02)
        if conn:
            conn[1].close()

    def verify(self):
        assert self.seen == Counter(self.sent)
        assert sum(self.completed.values()) == len(self.sent)
        assert all(self.completed[stage, n] > 0 for stage in STAGES for n in range(10))
        fresh = sum(count for (_, n), count in self.completed.items() if n >= 8)
        totals = {stage: sum(self.completed[stage, n] for n in range(10)) for stage in STAGES}
        print(f"PASS persistent=8 fresh={fresh} requests={len(self.sent)} stages={totals}")


async def scenario(bridge, traffic):
    await bridge.run()
    original = bridge.processes[443]
    async with asyncio.TaskGroup() as group:
        for i in range(10):
            group.create_task(traffic.client(i))
        await asyncio.sleep(.5)
        traffic.stage = "repeat"
        await bridge.run()
        assert bridge.starts == {80: 1, 443: 1}
        traffic.stage = "failure"
        # Теряем только квитанцию HTTP. Убиваем новый процесс до того,
        # как установщик успевает подтвердить успешную замену.
        receipt = Path("/tmp/units/run") / PREFIX / "80"
        receipt.unlink()
        bridge.inject = True
        await bridge.run(expected_error="bridge activation failed: 80")
        assert not bridge.inject and not receipt.exists()
        try:
            await connect(80)
        except ConnectionRefusedError:
            started = time.monotonic()
        else:
            raise AssertionError("HTTP connection unexpectedly succeeded")
        await bridge.run("readback", "unverified bridge activation: 80")
        await asyncio.sleep(.3)
        traffic.stage = "recovery"
        await bridge.run()
        print(f"HTTP recovery after confirmed refusal: {time.monotonic() - started:.3f}s")
        await bridge.run("readback")
        traffic.stage = "after"
        await asyncio.sleep(.5)
        traffic.finished = True
    assert bridge.starts == {80: 3, 443: 1}
    assert bridge.processes[443] is original and original.returncode is None
    traffic.verify()


async def main():
    if (not __debug__ or Path(__file__) != Path("/fixture/check.py") or os.geteuid() == 0
            or socket.if_nameindex() != [(1, "lo")] or Path.cwd() != Path("/tmp")):
        raise SystemExit("Use the isolated IPv6 bridge test launcher")
    os.environ["KODEX_TEST_HOST_IPV6"] = ADDRESS
    Path("/tmp/units").mkdir()
    subprocess.run(["/usr/bin/openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt",
                    "ec_paramgen_curve:prime256v1", "-noenc", "-subj", f"/CN={HOST}", "-addext",
                    f"subjectAltName=DNS:{HOST}", "-keyout", "key", "-out", "cert"],
                   check=True, stderr=subprocess.DEVNULL)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain("cert", "key")
    bridge, traffic = Bridge(), Traffic()
    async with (
        await asyncio.start_server(traffic.respond, "127.0.0.1", 10080),
        await asyncio.start_server(traffic.respond, "127.0.0.1", 10443, ssl=tls),
        await asyncio.start_unix_server(bridge.handle, "/tmp/manager"),
    ):
        try:
            await scenario(bridge, traffic)
        finally:
            for port in PORTS:
                await bridge.stop(port)


if __name__ == "__main__":
    asyncio.run(main())
