"""Материалы заранее подготовлены. Сравниваем штатные проекции в двух изолированных моделях Kubernetes."""

from base64 import b64encode
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
from unittest.mock import patch

import portable_components as panel
import portable_operation

# У установщика нет сетевого интерфейса хоста, домашнего каталога или kubeconfig оператора.
LAUNCHER = r'''#!/usr/bin/python3 -IS
from pathlib import Path
import os, sys
root = Path(__file__).parent
assert Path(sys.argv[2]).resolve().is_relative_to(root)
binary="/usr/bin/bwrap"
os.execv(binary, [binary,"--unshare-all","--die-with-parent","--ro-bind","/usr","/usr",
    "--symlink","usr/bin","/bin","--symlink","usr/lib","/lib","--symlink","usr/lib64","/lib64",
    "--proc","/proc","--dev","/dev","--tmpfs","/tmp","--bind",str(root),str(root),
    "--ro-bind",str(root/"client"),str(root/"bin/kubectl"),
    "--ro-bind",str(root/"material/authorities/pki/ca.crt"),"/etc/ssl/certs/ca-certificates.crt",
    "--chdir",str(root),"--clearenv","--setenv","HOME",str(root),"--setenv","PATH",str(root/"bin"),
    str(root/"release/install.sh"),*sys.argv[1:]])
'''

CLIENT = r'''#!/usr/bin/python3 -IS
import base64, json, os, socket, sys
from pathlib import Path
root = Path.cwd()
assert socket.if_nameindex()==[(1,"lo")]
a = sys.argv[1:]
assert a[:1]==["--kubeconfig"] and a[2:4]==["--context","fixture"]
config = Path(a[1])
assert config.resolve().is_relative_to(root) and config.stat().st_mode & 0o777==0o600
if config!=root/"connection":
    assert config.name=="kubeconfig.json" and json.loads(config.read_bytes())["current-context"]=="fixture"
a = a[4:]
def emit(value):
    print(value if isinstance(value,str) else json.dumps(value))
    sys.exit(0)
if a==["config","view","--minify","-o","jsonpath={.contexts[0].name}"]:
    emit("fixture")
if a==["get","--raw=/readyz"]:
    emit("ok")
if a[:3]==["--request-timeout=15s","get","namespace"]:
    index=["kodex-system","kodex-runtime","kodex-trust","kodex-secret-drafts","kodex-ssh-identities"].index(a[3])+2
    emit(dict(metadata=dict(name=a[3],uid="10000000-0000-4000-8000-%012d"%index,labels={"app.kubernetes.io/part-of":"kodex"})))
store = root/"objects"
if a[0]=="-n":
    ns=a[1]
    assert ns in ("kodex-system","kodex-runtime","kodex-trust")
    if a[2:4]==["get","secret"]:
        path=store/(ns+"."+a[4])
        denied=root/"deny-read"
        if denied.exists() and denied.read_text()==a[4] and a[5:] in ([], ["--ignore-not-found","-o","name"]):
            (root/"denied").touch()
            print("synthetic-private-diagnostic", file=sys.stderr)
            sys.exit(1)
        if a[5:]==["--ignore-not-found","-o","name"]:
            if path.exists():
                emit("secret/"+a[4])
            sys.exit(0)
        if not path.exists():
            sys.exit(1)
        if a[4]=="internal-rpc-authority-bootstrap-roots" and a[6].startswith("jsonpath="):
            emit(json.loads(path.read_bytes())["metadata"]["annotations"]["kodex.dev/authority-bootstrap-roots-sha256"])
        if a[5:]==["-o","json"]:
            obj=json.loads(path.read_bytes())
            if a[4]=="runtime-execution-client-tls" and (root/"reject").exists():
                obj.pop("data")
                (root/"incomplete").touch()
            emit(obj)
        raise AssertionError("Unexpected Secret read")
    assert a[2]=="create" and a[-3:-1]==["--dry-run=client","-o"] and a[-1] in ("yaml","json")
    secret = a[3:5]==["secret","generic"]
    assert secret or a[3]=="configmap"
    name, *fields = a[5 if secret else 4:-3]
    data={}
    for field in fields:
        source, key, value=field.split("=",2)
        assert key not in data
        if source=="--from-literal":
            assert not value
            raw=b""
        else:
            assert source=="--from-file"
            p=Path(value)
            assert not p.is_symlink() and (p.resolve().is_relative_to(Path("/tmp")) or value=="/etc/ssl/certs/ca-certificates.crt")
            if secret:
                assert p.stat().st_mode & 0o077==0
            raw=p.read_bytes()
        data[key]=base64.b64encode(raw).decode() if secret else raw.decode()
    emit(dict(apiVersion="v1",kind="Secret" if secret else "ConfigMap",metadata=dict(namespace=ns,name=name),data=data))
assert a[:2] in (["apply","--server-side"],["create","--field-manager=kodex-install"])
assert a[-3:-1]==["--field-manager=kodex-install","-f"]
obj=json.load(sys.stdin) if a[-1]=="-" else json.loads(Path(a[-1]).read_bytes())
meta=obj["metadata"]
path=store/(meta["namespace"]+"."+meta["name"])
assert path.parent==store and not path.exists()
path.write_text(json.dumps(obj))
'''

PULL = ("registry/pull/dockerconfig.json", "material/kodex/image-registry/pull/dockerconfigjson",
        "projections/kodex-image-registry-pull/pull-dockerconfigjson",
        "projections/kodex-image-registry-pull/probe-dockerconfig.json")
INTERNAL = "kodex-image-registry.kodex-system.svc.cluster.local:5000"


def seed(root):
    def put(name, value="synthetic-private"):
        path = root / name
        path.parent.mkdir(parents=True, mode=0o700, exist_ok=True)
        path.write_text(value)
        path.chmod(0o600)

    put("registry/release-source/dockerconfig.json", json.dumps({"auths":{"fixture.invalid":{"auth":"synthetic-private"}}}))
    for name in PULL:
        put(name, json.dumps({"auths":{INTERNAL:{"auth":"synthetic-pull"}}}))
    for name in ("postgresql/bootstrap-password", "postgresql/roles/kodex", "nats/operator.jwt", "nats/system-account.jwt",
                 "nats/system-account.public", "nats/account.jwt", "nats/account.public"):
        put(name)
    for name in ("manifest-root","readback-root"):
        for field in ("bootstrap-public.jwk","bootstrap-metadata.json"):
            put("crypto/authority-bootstrap/public/" + name + "/" + field, "{}")

    def certificate(directory, subject, *extensions):
        folder = root / directory
        folder.mkdir(parents=True, mode=0o700)
        key = folder / "tls.key"
        subprocess.run(["/usr/bin/openssl","req","-config","/dev/null","-newkey","ec","-pkeyopt","ec_paramgen_curve:prime256v1",
                        "-nodes","-days","1","-subj","/CN="+subject,"-keyout",key,"-out",folder/"tls.crt","-x509",*extensions],
                       check=True,timeout=10,stdin=subprocess.DEVNULL,capture_output=True,env={})
        return folder

    ca = certificate("authorities/pki","fixture","-addext","basicConstraints=critical,CA:TRUE")
    (ca/"tls.key").rename(ca/"ca.key")
    (ca/"tls.crt").rename(ca/"ca.crt")
    client = certificate("material/kodex/runtime-execution-client/tls","runtime","-CA",ca/"ca.crt","-CAkey",ca/"ca.key",
                         "-addext","subjectAltName=URI:spiffe://kodex.local/ns/kodex-runtime/sa/agent-runner")
    shutil.copy(ca/"ca.crt",client/"ca.crt")
    put("authorities/pki-runtime-web-proxy/ca.crt",(ca/"ca.crt").read_text())


def verify(self, valid):
    # Статическая и динамическая проекции из штатного реестра. Доступ к NATS проверяется отдельно.
    release = self.root / "release"
    scripts = release / "tools/install"
    scripts.mkdir(parents=True)
    source = panel.INSTALL.parent / "tools/install"
    shutil.copy(panel.INSTALL, release)
    for name in ("target_kubectl.py","load-env.sh","ensure_namespace.py","materialize-secrets.sh","reconcile-pull-docker-config.sh"):
        shutil.copy(source / name, scripts)
    registry = json.loads((source / "secret-projections.json").read_bytes())
    dynamic = "internal-rpc-authority-stt-tts-service-issuer-key"
    roots = "internal-rpc-authority-bootstrap-roots"
    registry["secrets"] = [s for s in registry["secrets"] if s["name"] in ("kodex-image-registry-pull", dynamic)]
    self.assertEqual(len(registry["secrets"]),2)
    self.assertEqual([s["name"] for s in registry["secrets"] if s.get("dynamic")], [dynamic])
    (scripts / "secret-projections.json").write_text(json.dumps(registry))
    for name, body in (("reconcile-nats-runtime-users.sh",'[[ "$*" == "--material-directory $HOME/material" ]] && echo unchanged'),
                       ("materialize-nats-runtime-users.sh",
                        '[[ "$*" == "--context fixture --material-directory $HOME/material --security-profile protected" ]]')):
        script = scripts / name
        script.write_text("#!/bin/bash\nset -eu\n"+body+"\n")
        script.chmod(0o700)
    for command in "jq openssl sha256sum sort wc basename find install cat".split():
        (self.tools / command).symlink_to(shutil.which(command, path=os.defpath))
    (self.tools / "awk").symlink_to(Path("/usr/bin/awk").resolve())
    launcher = self.root / "launcher"
    for path, content in ((launcher,LAUNCHER),(self.root/"client",CLIENT)):
        path.write_text(content)
        path.chmod(0o700)
    material = self.root / "material"
    seed(material)
    # Разные значения позволяют заметить перестановку полей между двумя областями.
    for field in ("ENDPOINT","BUCKET","REGION","ACCESS_KEY","SECRET_KEY"):
        valid.write_bytes(valid.read_bytes().replace(("KODEX_S3_"+field+"=synthetic-private\n").encode(),
                          ("KODEX_S3_"+field+"=synthetic-private-"+field+"\n").encode()))
    folder = self.root / "completed"
    folder.mkdir(mode=0o700)
    self.fill("Личный каталог журнала (0700)", folder)
    objects = self.root / "objects"

    def snapshot():
        return {p.name:json.loads(p.read_bytes()) for p in objects.iterdir()}

    def console():
        # Реальная материализация делает десятки обращений к модели API.
        out = subprocess.run([launcher, "--env-file", valid, "--non-interactive", "--components", "secrets"],
                             env=self.env, stdin=subprocess.DEVNULL, capture_output=True, timeout=35)
        self.assertTrue(b"synthetic-private" not in out.stdout + out.stderr)
        return out

    with patch.object(panel,"INSTALL",launcher),patch.object(tempfile,"tempdir",str(self.root)):
        objects.mkdir(mode=0o700)
        # Отказ в чтении не разрешает создание даже при наличии отдельного права create.
        for denied in (dynamic, roots, "foreign"):
            with self.subTest(denied=denied):
                guard = self.root / "deny-read"
                guard.write_text(denied)
                private = self.root / ("blocked-" + denied)
                private.mkdir(mode=0o700)
                self.fill("Личный каталог журнала (0700)", private)
                for channel in ("cli", "gui"):
                    if denied == "foreign":
                        # Подходящие тип и поколение не подтверждают владельца.
                        target = objects / ("kodex-system." + dynamic)
                        metadata = {"name":dynamic, "namespace":"kodex-system",
                                    "annotations":{"kodex.dev/secret-generation":"0"},
                                    "labels":{"app.kubernetes.io/part-of":"kodex",
                                              "app.kubernetes.io/managed-by":"foreign"}}
                        foreign = json.dumps(dict(kind="Secret", type="Opaque", data={}, metadata=metadata))
                        target.write_text(foreign)
                    if channel == "cli":
                        failed = console()
                        self.assertNotEqual(failed.returncode, 0)
                        self.assertIn(b"dynamic authority Secret readback failed" if denied == "foreign"
                                      else b"cannot verify presence of Secret", failed.stderr)
                        partial = snapshot()
                    else:
                        self.assertIn("проекции закрытых данных", self.operation("plan"))
                        self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
                        self.assertFalse(list(private.glob("*.done.json")))
                        self.assertTrue(snapshot() == partial, "Resources before denied read differ")
                    if denied == "foreign":
                        self.assertTrue(target.read_text() == foreign)
                    else:
                        (self.root / "denied").unlink()
                        self.assertFalse((objects / ("kodex-system." + denied)).exists(),
                                         "Creation attempted after denied Secret read")
                    objects.rename(self.root / (channel + "-" + denied))
                    objects.mkdir(mode=0o700)
                guard.unlink()
        self.fill("Личный каталог журнала (0700)", folder)
        initial = [(material / name).read_bytes() for name in PULL]
        direct = console()
        self.assertEqual(direct.returncode,0,direct.stderr[-350:])
        expected = snapshot()
        objects.rename(self.root / "cli")
        objects.mkdir(mode=0o700)
        for name, raw in zip(PULL, initial):
            (material / name).write_bytes(raw)
        self.assertIn("проекции закрытых данных",self.operation("plan"))
        result = self.operation("apply","ok")
        self.assertIn("Установщик завершил",result)
        self.assertTrue(snapshot()==expected,"Secret projection differs")
        self.assertIn("Исполнитель подтвердил завершение",self.operation("status"))
        self.assertTrue(expected["kodex-system." + roots]["immutable"])
        issued = expected["kodex-system." + dynamic]
        self.assertEqual(issued["data"], {})
        self.assertEqual(issued["metadata"]["annotations"]["kodex.dev/secret-generation"], "0")
        self.assertEqual(set(expected["kodex-system.kodex-installation-ca"]["data"]),{"tls.crt","tls.key"})
        self.assertEqual(set(expected["kodex-trust.kodex-installation-ca"]["data"]),{"tls.crt"})
        self.assertEqual(set(expected["kodex-runtime.runtime-execution-client-tls"]["data"]),{"tls.crt","tls.key","ca.crt"})
        for name in PULL:
            self.assertEqual(set(json.loads((material / name).read_bytes())["auths"]),{INTERNAL,"fixture.invalid"})
        for namespace, keys in (("kodex-system","endpoint region bucket access-key secret-key"),("kodex-runtime","access-key secret-key")):
            data = expected[namespace+".kodex-external-s3"]["data"]
            self.assertTrue(data=={key:b64encode(("synthetic-private-"+key.upper().replace("-","_")).encode()).decode()
                                   for key in keys.split()})
        self.assertFalse(any("synthetic-private" in p.read_text() for p in folder.glob("*.json")))

        # Объект записан, но обязательная проверка не видит data.
        # Мастер не должен подтвердить операцию или продолжить до S3.
        (self.root / "reject").touch()
        folder = self.root / "unconfirmed"
        folder.mkdir(mode=0o700)
        self.fill("Личный каталог журнала (0700)", folder)
        for previous in ("gui", "rejected-cli"):
            objects.rename(self.root / previous)
            objects.mkdir(mode=0o700)
            # Перезапуск сохраняет активное поколение издателя и существующие корни.
            issued["metadata"]["annotations"]["kodex.dev/secret-generation"] = "5"
            issued["data"] = {"_generation": "NQ==", "proof": "cHJvb2Y="}
            for name in (roots, dynamic):
                key = "kodex-system." + name
                (objects / key).write_text(json.dumps(expected[key]))
            if previous == "gui":
                failed = console()
                self.assertNotEqual(failed.returncode, 0)
                self.assertIn(b"runtime Secret readback failed", failed.stderr)
                incomplete = snapshot()
            else:
                self.assertIn("проекции закрытых данных", self.operation("plan"))
                self.assertEqual(self.operation("apply", "ok"), portable_operation.UNKNOWN)
                self.assertFalse(list(folder.glob("*.done.json")))
                self.assertTrue(snapshot() == incomplete, "Partial projection differs")
            self.assertTrue("kodex-system.kodex-external-s3" not in snapshot())
            self.assertTrue(snapshot()["kodex-system." + dynamic] == issued)
            (self.root / "incomplete").unlink()
