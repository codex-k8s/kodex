"""Реестр в готовом кластере с локальным HTTPS, реальными Kustomize, yq и bcrypt."""

import base64
import json
import os
from pathlib import Path
import socket
import subprocess
import sys

HOST = "fixture.invalid"
NS = "kodex-infra"
NAME = "kodex-registry"
AUTH = "kodex-release-registry-auth"
MATERIAL = Path("material/registry/release-source")
CONFIG = Path("material/github/release-registry-dockerconfig.json")
STORE = Path("cluster")


def probe(args):
    """Подменяем транспорт только в отдельной сети. Сам curl проверяет имя и цепочку TLS."""
    import bcrypt
    import http.server
    import ssl
    import threading

    assert args[:1]==["--config"] and args[2:]==["--max-time","15","https://"+HOST+"/v2/"]
    config = Path(args[1])
    assert config.resolve().is_relative_to("/tmp") and config.stat().st_mode & 0o777==0o600
    user, digest = (STORE / "users").read_bytes().strip().split(b":")
    assert digest.startswith((b"$2b$12$", b"$2y$12$"))
    mode = Path("mode").read_text()
    events = []

    class Registry(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_GET(self):
            if self.path!="/v2/" or self.headers.get("Host")!=HOST:
                self.send_error(404)
                return
            auth = self.headers.get("Authorization", "")
            if not auth.startswith("Basic "):
                self.send_error(401)
                return
            login, password = base64.b64decode(auth[6:], validate=True).split(b":",1)
            if user!=login or not bcrypt.checkpw(password, digest):
                self.send_error(403)
                return
            events.append("authenticated")
            body = b'{"wrong":true}' if mode=="wrong-content" else b'{}'
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    with http.server.HTTPServer(("127.0.0.1",0),Registry) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain("server.crt","server.key")
        tls.set_servername_callback(lambda _, name, __: events.append(name))
        server.socket = tls.wrap_socket(server.socket,server_side=True)
        worker = threading.Thread(target=server.serve_forever,args=(0.02,),daemon=True)
        worker.start()
        try:
            ca = "other.crt" if mode=="wrong-ca" else "server.crt"
            result = subprocess.run(["/usr/bin/curl","-q","--cacert",ca,"--connect-to",
                                     f"{HOST}:443:127.0.0.1:{server.server_port}",*args],
                                    stdin=subprocess.DEVNULL, capture_output=True, timeout=18)
        finally:
            server.shutdown()
            worker.join(timeout=3)
    assert not worker.is_alive()
    assert result.returncode==(60 if mode=="wrong-ca" else 0), (result.returncode, events)
    assert events==([HOST] if mode=="wrong-ca" else [HOST,"authenticated"])
    (STORE/"probe").write_text(json.dumps(events))
    sys.stdout.buffer.write(result.stdout)
    sys.exit(result.returncode)


def client():
    root = Path.cwd()
    assert socket.if_nameindex()==[(1,"lo")] and (root/"release/install.sh").is_file()
    args = sys.argv[1:]
    if Path(sys.argv[0]).name=="curl":
        probe(args)
    assert args[0]=="--kubeconfig" and args[2:4]==["--context","fixture"]
    config=Path(args[1])
    assert config.resolve().is_relative_to(root) and config.stat().st_mode & 0o777==0o600
    if config!=root/"connection":
        assert config.name=="kubeconfig.json" and json.loads(config.read_bytes())["current-context"]=="fixture"
    args=args[4:]
    if args==["config","view","--minify","-o","jsonpath={.contexts[0].name}"]:
        print("fixture")
    elif args==["get","--raw=/readyz"]:
        print("ok")
    elif args==["create","namespace",NS,"--dry-run=client","-o","yaml"]:
        print(json.dumps(dict(kind="Namespace",metadata=dict(name=NS))))
    elif args==["apply","--server-side","--field-manager=kodex-install","-f","-"]:
        assert json.load(sys.stdin)==dict(kind="Namespace",metadata=dict(name=NS))
        (STORE/"namespace").touch()
    elif args==["get","namespace",NS]:
        assert (STORE/"namespace").exists()
    elif args[:6]==["-n",NS,"create","secret","generic",AUTH]:
        assert args[7:]==["--dry-run=client","-o","yaml"] and args[6].startswith("--from-file=users=")
        path=Path(args[6].split("=",2)[2])
        assert path.resolve().is_relative_to("/tmp") and path.stat().st_mode & 0o777==0o600
        print(json.dumps(dict(kind="Secret",metadata=dict(namespace=NS,name=AUTH),
                              data=dict(users=base64.b64encode(path.read_bytes()).decode()))))
    elif args==["apply","-f","-"]:
        secret=json.load(sys.stdin)
        assert secret["kind"]=="Secret" and secret["metadata"]==dict(namespace=NS,name=AUTH)
        (STORE/"users").write_bytes(base64.b64decode(secret["data"]["users"]))
    elif args==["kustomize",str(root/"release/infra/bootstrap-registry")]:
        binary=str(root/"bin/render")
        os.execve(binary,[binary,*args],dict(HOME=str(root),GOMAXPROCS="1"))
    elif args[:2]==["apply","-f"]:
        import yaml
        path = Path(args[2])
        assert path.resolve().is_relative_to("/tmp")
        manifest = list(yaml.safe_load_all(path.read_bytes()))
        assert len(manifest)==5 and all(item["metadata"]["namespace"]==NS for item in manifest)
        (STORE/"objects").write_text(json.dumps({entry["kind"]:entry for entry in manifest}))
    else:
        with (STORE/"checks").open("a") as out:
            print(" ".join(args),file=out)
        assert args[:2]==["-n",NS]
        if args[2]=="get":
            assert args[4]==NAME
            kind={"deployment":"Deployment","service":"Service","persistentvolumeclaim":"PersistentVolumeClaim"}[args[3]]
            assert json.loads((STORE/"objects").read_bytes())[kind]["metadata"]["name"]==NAME
        else:
            assert args[2:] in (["rollout","status","deployment/"+NAME,"--timeout=300s"],
                                ["wait","--for=condition=Ready","certificate/kodex-release-registry-tls","--timeout=5m"])


def snapshot(case, mode):
    store = case.root / STORE
    installed = json.loads((store/"objects").read_bytes())
    case.assertEqual(set(installed), {"PersistentVolumeClaim","Deployment","Service","Middleware","Ingress"})
    case.assertEqual(installed["Middleware"]["spec"]["basicAuth"],dict(secret=AUTH,removeHeader=True))
    ingress=installed["Ingress"]
    case.assertEqual(ingress["metadata"]["annotations"]["cert-manager.io/cluster-issuer"],"fixture")
    case.assertEqual(ingress["spec"]["ingressClassName"],"traefik")
    case.assertEqual(ingress["spec"]["rules"][0]["host"],HOST)
    case.assertEqual(ingress["spec"]["tls"],[dict(hosts=[HOST],secretName="kodex-release-registry-tls")])
    checks=(store/"checks").read_text().splitlines()
    case.assertEqual(checks,["-n kodex-infra rollout status deployment/kodex-registry --timeout=300s",
                             "-n kodex-infra wait --for=condition=Ready certificate/kodex-release-registry-tls --timeout=5m",
                             *["-n kodex-infra get "+kind+" "+NAME for kind in ("deployment","service","persistentvolumeclaim")]])
    events=json.loads((store/"probe").read_bytes())
    case.assertEqual(events,[HOST] if mode=="wrong-ca" else [HOST,"authenticated"])
    output=case.root / CONFIG
    case.assertEqual(output.stat().st_mode & 0o777, 0o600)
    user,password=[(case.root / MATERIAL / name).read_bytes() for name in ("username","password")]
    encoded=base64.b64encode(user+b":"+password).decode()
    case.assertTrue(json.loads(output.read_bytes())=={"auths":{HOST:{"auth":encoded}}})
    return installed,checks,events


def verify(case):
    import shutil
    import tempfile
    from unittest.mock import patch
    import portable_components as panel
    import portable_operation
    from test_portable_component_identity import LAUNCHER, seed

    source = panel.INSTALL.parent
    release = case.root / "release"
    scripts = release / "tools/install"
    scripts.mkdir(parents=True)
    for name in ("target_kubectl.py","load-env.sh","reconcile-pull-docker-config.sh"):
        shutil.copy(source / "tools/install" / name, scripts)
    shutil.copy(panel.INSTALL, release)
    registry = source / "infra/bootstrap-registry"
    (release / "infra/bootstrap-registry").mkdir(parents=True)
    for path in (registry / "bootstrap.sh", *registry.glob("*.yaml")):
        case.assertFalse(path.is_symlink())
        shutil.copy(path, release / "infra/bootstrap-registry")
    for command in "jq sha256sum install tr base64".split():
        (case.tools / command).symlink_to(shutil.which(command, path=os.defpath))
    (case.tools / "awk").symlink_to(Path("/usr/bin/awk").resolve())
    shutil.copy(source / "tools/dev/htpasswd.py", case.tools / "htpasswd")
    for name, executable in (("yq", case.yq), ("render", case.kubectl)):
        target = case.tools / name
        if Path(executable).resolve().is_relative_to("/usr"):
            target.symlink_to(Path(executable).resolve())
        else:
            shutil.copy(executable, target)
    launcher = case.root / "launcher"
    launcher.write_text(LAUNCHER)
    launcher.chmod(0o700)
    stub = case.root / "client"
    stub.write_text("#!/usr/bin/python3 -IB\n" + Path(__file__).read_text())
    stub.chmod(0o700)
    (case.tools/"curl").symlink_to(stub)
    for name in ("server","other"):
        subprocess.run(["/usr/bin/openssl","req","-config","/dev/null","-x509","-newkey","ec",
                        "-pkeyopt","ec_paramgen_curve:prime256v1","-nodes","-days","1","-subj","/CN="+HOST,
                        "-addext","subjectAltName=DNS:"+HOST,"-keyout",name+".key","-out",name+".crt"],
                       cwd=case.root,env={},timeout=10,stdin=subprocess.DEVNULL,capture_output=True,check=True)
    case.values.update(INGRESS_CLASS="traefik",CLUSTER_ISSUER="fixture")
    valid=case.file("registry","")
    secret = os.urandom(24).hex()
    auth = base64.b64encode(("writer:"+secret).encode()).decode()
    with patch.object(panel,"INSTALL",launcher),patch.object(tempfile,"tempdir",str(case.root)):
        case.fill("Файл .kodex-env (0600)",valid)
        for mode in ("ready", "wrong-ca", "wrong-content"):
            (case.root / "mode").write_text(mode)
            history = case.root / ("history-"+mode)
            history.mkdir(mode=0o700)
            case.fill("Личный каталог журнала (0700)",history)
            for channel in ("cli","gui"):
                store=case.root/STORE
                store.mkdir(mode=0o700)
                material = case.root / "material"
                seed(material)
                credentials=case.root/MATERIAL
                (credentials/"username").write_text("writer")
                (credentials/"password").write_text(secret)
                (credentials/"dockerconfig.json").write_text(json.dumps({"auths":{HOST:dict(auth=auth)}}))
                if channel=="cli":
                    result=case.console("registry",valid,apply=True)
                    message=(result.stdout+result.stderr).decode()
                    case.assertFalse(secret in message or auth in message)
                    case.assertEqual(result.returncode,{"ready":0,"wrong-ca":60,"wrong-content":1}[mode],message[-340:])
                    if mode=="wrong-content":
                        case.assertIn("registry HTTPS readback failed",message)
                    observed=snapshot(case,mode)
                else:
                    review=case.operation("plan")
                    case.assertIn("Компоненты",review)
                    message=case.operation("apply","ok")
                    case.assertFalse(any(value in review+message for value in (secret,auth,"synthetic-private")))
                    if mode=="ready":
                        case.assertIn("Установщик завершил", message)
                        done, = history.glob("*.done.json")
                        case.assertEqual(json.loads(done.read_bytes())["state"],"VERIFIED")
                    else:
                        case.assertEqual(message,portable_operation.UNKNOWN)
                        case.assertFalse(list(history.glob("*.done.json")))
                    case.assertEqual(snapshot(case,mode),observed)
                    for path in history.glob("*.json"):
                        case.assertFalse(any(value in path.read_text() for value in (secret,auth,"synthetic-private")))
                suffix="-"+mode+"-"+channel
                store.rename(case.root / ("cluster"+suffix))
                material.rename(case.root / ("material"+suffix))


if __name__=="__main__":
    client()
