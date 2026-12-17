#!/usr/bin/env python3
"""Проверка UID, команд и пакетов только в локальном образе без сети и подключений узла."""
import argparse
import http.client
import json
from pathlib import Path
import re
import socket
import subprocess
import sys
import time


def require(condition, reason):
    if not condition:
        raise RuntimeError(reason)


def request(action, expected, **payload):
    path = "/run/kodex/workspace/authority/executor.sock"
    connection = http.client.HTTPConnection("localhost", timeout=60)
    with socket.socket(socket.AF_UNIX) as channel:
        channel.settimeout(60)
        channel.connect(path)
        connection.sock = channel
        body = json.dumps({"action": action, "binding": "a" * 64, **payload})
        connection.request("POST", "/execute", body=body, headers={"Content-Type": "application/json"})
        response = connection.getresponse()
        data = response.read(1 << 17)
        if expected == "REJECTED":
            require(response.status == 409, "expected executor refusal")
            return ""
        require(response.status == 200, "executor rejected " + action)
        result = json.loads(data)
        require(result["status"] == expected and not result["truncated"],
                "unexpected " + payload.get("command", action) + " outcome: " + result["status"])
        return result["output"]


def run(program, *arguments, directory="work/task folder", expected="SUCCEEDED", timeout=40):
    return request("RUN", expected, command=program, arguments=arguments,
                   directory=directory, timeout_seconds=timeout)


def check_workspace():
    run("mkdir", "-p", "task folder", directory="work")
    require(run("pwd").strip() == "/workspace/work/task folder", "wrong command directory")
    argument = "input 2519 $(false) *.txt"
    require(run("printf", "%s", argument) == argument, "argument was reinterpreted")
    run("pwd", directory="work/..", expected="REJECTED")
    run("/bin/bash", expected="REJECTED")
    run("touch", "/usr/local/forbidden", expected="FAILED")
    run("touch", "/run/kodex/workspace/authority/forbidden", expected="FAILED")
    run("sh", "-c", "printf 'print(2519)\\n' > helper.py")
    require(run("python3", "helper.py").strip() == "2519", "workspace script did not run")
    require(run("rg", "-l", "2519", ".").strip().endswith("helper.py"), "search failed")
    run("bash", "-c", "(sleep 2; touch survived) & wait", timeout=1, expected="TIMED_OUT")
    run("sleep", "2")
    run("test", "!", "-e", "survived")


def check_packages():
    run("python3", "-m", "venv", "--symlinks", "/tmp/env")
    run("bash", "-ec", """
      mkdir -p /tmp/wheels
      cp /usr/share/python-wheels/setuptools-*.whl /tmp/wheels/
      wheel=(/tmp/wheels/setuptools-*.whl)
      version=$(basename "$wheel" | cut -d- -f2)
      printf 'setuptools==%s --hash=sha256:%s\\n' "$version" "$(sha256sum "$wheel" | cut -d' ' -f1)" > requirements.txt
      /tmp/env/bin/python -m pip install --no-index --find-links=/tmp/wheels --no-deps --force-reinstall --require-hashes -r requirements.txt
      /tmp/env/bin/python -c 'import setuptools'
    """)
    run("sed", "-i", "s/sha256:.*/sha256:" + "0" * 64 + "/", "requirements.txt")
    rejected = run("bash", "-ec", "/tmp/env/bin/python -m pip install --no-index --find-links=/tmp/wheels "
                   "--no-deps --force-reinstall --require-hashes -r requirements.txt", expected="FAILED")
    require("DO NOT MATCH THE HASHES" in rejected.upper(), "pip did not reject incorrect integrity")
    run("python3", "-c", "import docx, openpyxl, PIL, odf, reportlab, PyPDF2")
    run("sh", "-ec", """
      mkdir package
      printf '%s\\n' '{"name":"offline-fixture","version":"1.0.0","scripts":{"postinstall":"exit 9"}}' > package/package.json
      printf '%s\\n' 'module.exports = 2519' > package/index.js
      tar -czf fixture.tgz package
      printf '%s\\n' '{"name":"probe","version":"1.0.0","private":true}' > package.json
    """)
    run("npm", "install", "./fixture.tgz")
    run("jq", "-e", '.packages["node_modules/offline-fixture"].integrity | startswith("sha512-")', "package-lock.json")
    run("cp", "fixture.tgz", "/tmp/fixture.tgz")
    run("rm", "-rf", "node_modules", "fixture.tgz")
    run("npm", "ci", "--offline")
    require(run("node", "-p", "require('offline-fixture')").strip() == "2519", "Node package unavailable")
    run("node", "-e", """const fs=require('node:fs'), lock=require('./package-lock.json');
        lock.packages['node_modules/offline-fixture'].integrity='sha512-'+Buffer.alloc(64).toString('base64');
        fs.writeFileSync('package-lock.json',JSON.stringify(lock))""")
    run("cp", "/tmp/fixture.tgz", "fixture.tgz")
    rejected = run("npm", "ci", "--offline", expected="FAILED")
    require("EINTEGRITY" in rejected, "npm did not reject incorrect integrity")
    run("rm", "-rf", "node_modules", "/tmp/env", "/tmp/wheels")
    run("test", "!", "-d", "node_modules")


def client(mode):
    for _ in range(100):
        if Path("/run/kodex/workspace/authority/executor.sock").is_socket():
            break
        time.sleep(0.1)
    if mode == "YOLO":
        request("INITIALIZE", "READY", policy={"mode": mode})
        check_workspace()
        check_packages()
    elif mode == "DENYLIST":
        request("INITIALIZE", "READY", policy={"mode": mode, "denied_commands": ["python3"]})
        run("python3", "--version", directory="work", expected="REJECTED")
        run("pwd", directory="work")
    elif mode == "CORPORATE":
        request("INITIALIZE", "READY", policy={"mode": mode}, commands=["python3"])
        run("pwd", directory="work", expected="REJECTED")
        run("python3", "--version", directory="work")
    else:
        raise RuntimeError("unsupported mode")
    request("QUIESCE", "QUIESCENT")


def docker(*args, stdin=None, timeout=30):
    return subprocess.run(["docker", "--context", "default", *args], input=stdin, text=True,
                          check=True, stdout=subprocess.PIPE, timeout=timeout).stdout.strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--image-id", required=True)
    image = parser.parse_args().image_id
    require(re.fullmatch("sha256:[a-f0-9]{64}", image), "exact local image ID required")
    restrictions = ["--pull=never", "--network=none", "--read-only",
                    "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=256",
                    "--memory=1g", "--cpus=2"]
    for mode in ("YOLO", "DENYLIST", "CORPORATE"):
        # Отдельные PID namespaces необходимы для наблюдения подтверждения
        # QUIESCE после выхода PID 1. Контейнеры разделяют только Unix-сокет.
        volume = docker("volume", "create", "--driver=local", "--opt=type=tmpfs", "--opt=device=tmpfs",
                        "--opt=o=uid=10002,gid=29000,mode=0770,size=8m,nosuid,nodev,noexec")
        require(re.fullmatch("[a-f0-9]{64}", volume), "volume ID missing")
        try:
            channel = "--mount=type=volume,source=" + volume + ",target=/run/kodex/workspace,volume-nocopy"
            container = docker("create", *restrictions, "--user=10002:29000", channel,
                               "--tmpfs=/tmp:rw,nosuid,nodev,noexec,mode=1777,size=512m",
                               "--tmpfs=/workspace/work:rw,nosuid,nodev,noexec,uid=10002,gid=29000,mode=0770,size=256m",
                               "--entrypoint=/usr/local/bin/kodex-agent-runner", image, "runtime-workspace-executor")
            require(re.fullmatch("[a-f0-9]{64}", container), "container ID missing")
            try:
                docker("start", container)
                peer = docker("create", "-i", *restrictions, "--user=10001:29000", channel,
                              "--entrypoint=/usr/bin/python3", image, "-B", "-", mode)
                require(re.fullmatch("[a-f0-9]{64}", peer), "client ID missing")
                try:
                    docker("start", "-ai", peer, stdin=Path(__file__).read_text(), timeout=180)
                    require(docker("wait", peer) == "0", "client did not complete")
                finally:
                    docker("rm", "-f", peer)
                require(docker("wait", container) == "0", "executor did not quiesce")
                print(mode, "PASS")
            finally:
                docker("rm", "-f", container)
        finally:
            docker("volume", "rm", volume)


if __name__ == "__main__":
    try:
        if sys.argv[0] == "-":
            client(sys.argv[1])
        else:
            main()
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        raise SystemExit("Workspace image check failed: " + str(error)) from None
