"""Два независимых PostgreSQL 18 и модель трёх Secret в закрытом контуре сравнения."""

import base64
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import unittest

from test_portable_archive_equivalence import LocalDatabase
from test_portable_trust_fixture import BASE
from test_portable_trust_equivalence import uid, write

SERVICE = Path("services/internal/internal-rpc-authority/cmd/cli")
ROLE_SQL = SERVICE / "sql/artifact_retention_issuer_readback.sql"
MIGRATION = SERVICE / "migrations/20261115000200_artifact_retention_issuer.sql"
LOGIN = "ira_artifact_retention_issuer_g1"
CAPABILITY = "internal_rpc_authority_issuer"
DB = "internal_rpc_authority"
STATE = Path("/tmp/issuer.json")
TRUST = "control-plane-application-grants"
SIGNER = "artifact-retention-platform-worker-grant-signer"
DATABASE = "internal-rpc-authority-artifact-retention-issuer-postgresql"
TRUST_KEY = "artifact-retention.platform-worker.public.jwk"


def sandbox(case, script, source, client):
    with tempfile.TemporaryDirectory() as work:
        passwd = Path(work, "passwd")
        passwd.write_text(f"fixture:x:{os.getuid()}:{os.getgid()}::/tmp:/bin/sh\n")
        mounts = ["--ro-bind", passwd, "/etc/passwd", "--tmpfs", "/var", "--ro-bind", source / MIGRATION, BASE / "migration.sql",
                  "--ro-bind", source / ROLE_SQL, BASE / "role.sql"]
        root = Path(shutil.which("initdb") or "/usr/lib/postgresql/18/bin/initdb").resolve().parents[4]
        case.assertTrue((root / "lib/postgresql/18/bin/initdb").is_file(), "PostgreSQL 18 required")
        if root != Path("/usr"):
            for item in ("lib/postgresql/18", "share/postgresql"):
                mounts.extend(("--ro-bind", root / item, "/pg/usr/" + item))
            if (root.parent / "libs").is_dir():
                for lib in ("libicudata.so.76", "libicui18n.so.76", "libicuuc.so.76", "libxml2.so.2"):
                    mounts.extend(("--ro-bind", root.parent / "libs" / lib, "/pg/libs/" + lib))
        case.sandbox(script, "material", client, mounts, timeout=110,
                     release_files=("artifact-retention-issuer-login-precondition.sql", "artifact-retention-issuer-login-readback.sql"))


# Через kubectl допускаются только зафиксированный локальный psql и точные пути
# трёх ресурсов. Ключи и пароль остаются внутри изоляции и не попадают в журнал.
CLIENT = r'''
if Path("/tmp/issuer.json").exists() and a[:2]==["-n",ns]:
    import base64, subprocess
    path = Path("/tmp/issuer.json")
    state = json.loads(path.read_bytes())
    secrets = state["secrets"]
    owner = "app.kubernetes.io/part-of"
    marker = "kodex.dev/artifact-retention-issuer-material-plan"
    pg = Path("/pg/usr/lib/postgresql/18/bin")
    if not pg.is_dir():
        pg = Path("/usr/lib/postgresql/18/bin")
    def check(ok):
        if not ok:
            fail()
    def commit(effect):
        state["actions"].append(effect)
        path.write_text(json.dumps(state))
        if mode=="lost":
            sys.exit(7)
        emit("ok")
    if a[2:]==["get","pod","kodex-postgresql-0","-o","json"]:
        ref = dict(controller=True,kind="StatefulSet",name="kodex-postgresql",uid=state["owner"])
        emit(dict(metadata=dict(uid=state["pod"],ownerReferences=[ref]),status=dict(phase="Running")))
    if a[2]=="exec":
        base=["exec","-i","kodex-postgresql-0","-c","postgresql","--","env","-i","PATH=/usr/local/bin:/usr/bin:/bin",
              "psql","-XqAt","--host=/var/run/postgresql","--port=5432","--username=postgres",
              "--dbname=internal_rpc_authority","--no-password","-v","ON_ERROR_STOP=1"]
        check(a[2:2+len(base)]==base)
        args=a[2+len(base):]
        payload=sys.stdin.buffer.read()
        if args:
            guard=Path("tools/release/artifact-retention-issuer-login-precondition.sql").read_text()
            guard=guard.replace("@SYSTEM_IDENTIFIER@",state["system"]).replace("@DATABASE_OID@",state["oid"])
            check(args==["-c",guard,"-c",r"\password ira_artifact_retention_issuer_g1","-c","COMMIT; SELECT 'ISSUER_LOGIN_INITIALIZED';"])
            check(payload==((root/"material/postgresql-password").read_bytes()+b"\n")*2)
            state["actions"].append("login")
            path.write_text(json.dumps(state))
        else:
            owner_sql=Path("tools/release/migration-owner-database.mjs").read_text().splitlines()
            identity,=[json.loads(line.removeprefix("const identitySQL=").removesuffix(";"))
                       for line in owner_sql if line.startswith("const identitySQL=")]
            preflight=("BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;SET LOCAL statement_timeout='5s';"
                "SELECT jsonb_build_object('schema',(SELECT max(version_id) FROM public.goose_db_version WHERE is_applied), 'validRole',("
                +(root/"role.sql").read_text().strip().removesuffix(";")+"));ROLLBACK;")
            login=Path("tools/release/artifact-retention-issuer-login-readback.sql").read_text()
            check(payload.decode() in (identity, preflight, login))
        db=subprocess.run([pg/"psql",*base[10:],*args],input=payload,capture_output=True,timeout=10,
                          env={"LD_LIBRARY_PATH":"/pg/libs","HOME":"/tmp"},start_new_session=True)
        if db.returncode:
            fail()
        emit(db.stdout.decode())
    if a[2:4]==["get","secret"]:
        name=a[4]
        check(name in state["uids"])
        item=secrets.get(name)
        if a[5:7]==["--ignore-not-found=true","-o"] and a[7].startswith("go-template={{.metadata.uid}}"):
            if not item:
                emit("")
            uid=state["uids"][name]
            if mode=="replaced" and name==state["trust"]:
                uid=state["owner"]
            rows=[uid,item["version"],"kodex",str(item["immutable"]).lower(),item["marker"],
                  "yes" if item["marker"] else "no",*sorted(item["data"])]
            emit("\n".join(rows)+"\n")
        check(item and a[5]=="-o" and len(a)==7)
        for key,value in item["data"].items():
            if a[6]=='go-template={{.metadata.uid}}{{"\\n"}}{{index .data '+json.dumps(key)+'}}':
                emit(state["uids"][name]+"\n"+value)
        fail()
    if a[2:]==["create","--validate=strict","--field-manager=kodex-artifact-retention-issuer","-f","-","-o","name"]:
        doc=json.load(sys.stdin)
        name=doc["metadata"]["name"]
        check(name in state["uids"] and name not in secrets and doc["kind"]=="Secret" and doc["type"]=="Opaque"
              and doc["immutable"] is True and doc["metadata"]==dict(name=name,namespace=ns,
              annotations={marker:state["plan"]},labels={owner:"kodex"}))
        secrets[name]=dict(version="1",immutable=True,marker=state["plan"],data=doc["data"])
        commit(name)
    if a[2:7]==["patch","secret",state["trust"],"--type=json","--patch-file"] and a[8:]==["-o","name"]:
        patch=Path(a[7])
        check(patch.stat().st_mode & 0o777==0o600 and patch.parent.stat().st_mode & 0o777==0o700)
        name=state["trust"]
        item=secrets[name]
        key=state["key"]
        check(not item["marker"] and key not in item["data"])
        public=base64.b64encode((root/"material/public.jwk").read_bytes()).decode()
        check(json.loads(patch.read_bytes())==[
            dict(op="test",path="/metadata/uid",value=state["uids"][name]),
            dict(op="test",path="/metadata/resourceVersion",value=item["version"]),
            dict(op="add",path="/data/"+key,value=public),
            dict(op="add",path="/metadata/annotations",value={marker:state["plan"]})])
        item.update(version="8",marker=state["plan"])
        item["data"][key]=public
        commit(name)
'''


class Database(LocalDatabase, unittest.TestCase):
    def start(self, side, plan):
        self.assertEqual(socket.if_nameindex(), [(1, "lo")])
        self.assertEqual(Path.cwd(), Path("/src"))
        self.assertNotEqual(os.stat("/var").st_dev, os.stat("/").st_dev)
        self.root = Path("/tmp") / side
        self.root.mkdir(mode=0o700)
        self.sock = Path("/var/run/postgresql")
        self.sock.mkdir(parents=True, mode=0o700, exist_ok=True)
        self.pg = Path("/pg/usr/lib/postgresql/18/bin")
        if not self.pg.is_dir():
            self.pg = Path("/usr/lib/postgresql/18/bin")
        self.env = {"HOME": str(self.root), "LD_LIBRARY_PATH": "/pg/libs", "PATH": "/usr/bin:/bin"}
        self.start_db()
        self.sql("postgres", f"CREATE DATABASE {DB}")
        self.sql(DB, f"""CREATE ROLE {CAPABILITY};
            CREATE ROLE internal_rpc_authority_owner;
            CREATE ROLE internal_rpc_authority_readback_owner;
            ALTER DATABASE {DB} OWNER TO internal_rpc_authority_owner;
            CREATE SCHEMA internal_rpc_authority AUTHORIZATION internal_rpc_authority_readback_owner;
            GRANT USAGE ON SCHEMA internal_rpc_authority TO {CAPABILITY};
            CREATE TABLE public.goose_db_version(version_id bigint PRIMARY KEY, is_applied boolean);
            INSERT INTO public.goose_db_version VALUES (20261115000100, true);
            SET ROLE internal_rpc_authority_readback_owner;
            CREATE TABLE internal_rpc_authority.authority_workload_database_identities(
                principal text PRIMARY KEY, workload_id text, capability text, generation int, lifecycle_status text);""")
        # По локальному сокету доверяем только администраторам этой пробы.
        # Для роли издателя обязательно проверяем пароль через SCRAM.
        hba = self.root / "pgdata/pg_hba.conf"
        hba.write_text(f"local {DB} {LOGIN} scram-sha-256\nlocal all postgres trust\n")
        self.assertEqual(self.sql(DB, "SELECT pg_reload_conf()"), "t")
        system, oid = self.sql(DB, "SELECT system_identifier, oid FROM pg_control_system(), pg_database "
                              "WHERE datname=current_database()").split("|")
        write(STATE, dict(system=system, oid=oid, owner=uid(10), pod=uid(11),
                          plan=plan, actions=[], key=TRUST_KEY, trust=TRUST,
                          uids={TRUST:uid(6), SIGNER:uid(8), DATABASE:uid(9)},
                          secrets={TRUST:dict(version="7", immutable=False, marker="", data={"existing.public.jwk":"e30="})}))

    def migrate(self):
        self.pg_tool("psql", *self.connection, "-XAt", "-d", DB, "-v", "ON_ERROR_STOP=1",
                     "-1", "-f", BASE / "migration.sql", "-c",
                     "INSERT INTO public.goose_db_version VALUES (20261115000200, true)")
        self.login(False)

    def login(self, ready, *, wrong=False):
        password = (BASE / "material/postgresql-password").read_text()
        pgpass = self.root / "pgpass"
        pgpass.write_text("*:5432:" + DB + ":" + LOGIN + ":" + ("wrong" if wrong else password) + "\n")
        pgpass.chmod(0o600)
        result = subprocess.run([self.pg / "psql", "-h", self.sock, "-p", "5432", "-U", LOGIN, "-d", DB,
                                 "-XqAtw", "-v", "ON_ERROR_STOP=1", "-c",
                                 f"SET ROLE {CAPABILITY}; SELECT session_user, current_user"],
                                stdin=subprocess.DEVNULL, capture_output=True, timeout=5,
                                env=dict(self.env, PGPASSFILE=str(pgpass)))
        if ready and not wrong:
            self.assertEqual(result.returncode, 0)
            self.assertEqual(result.stdout.strip().decode(), LOGIN + "|" + CAPABILITY)
        else:
            self.assertNotEqual(result.returncode, 0)

    def result(self):
        state = json.loads(STATE.read_bytes())
        self.assertEqual(state["actions"], [SIGNER, DATABASE, TRUST, "login"])
        data = {key:value["data"] for key,value in state["secrets"].items()}
        def encoded(name):
            return base64.b64encode((BASE / "material" / name).read_bytes()).decode()
        self.assertTrue(data == {SIGNER:{"private.jwk":encoded("private.jwk")},
                                 DATABASE:{"username":encoded("postgresql-username"),"dsn":encoded("postgresql-dsn")},
                                 TRUST:{"existing.public.jwk":"e30=", TRUST_KEY:encoded("public.jwk")}})
        self.login(True)
        self.login(True, wrong=True)
        return state["actions"]

    def revoke(self):
        self.sql(DB, f"ALTER ROLE {LOGIN} NOLOGIN")
        self.login(False)
