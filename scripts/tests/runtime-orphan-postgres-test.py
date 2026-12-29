#!/usr/bin/env python3
"""Фактическая мигрированная CP schema и изолированная SQL reference matrix."""
import json
import re
import secrets
from pathlib import Path
import subprocess
import tempfile
import time

root = Path(__file__).resolve().parents[2]
label = "kodex.dev/orphan-postgres-fixture"
image = "docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7"
sql = (root / "services/internal/control-plane/internal/maintenance/runtimeorphan/orphan_references.sql").read_text()
uid = "11111111-1111-4111-8111-111111111111"
pins = ["-v", "secret_ref=sec_orphanfixture", "-v", "secret_name=runtime-secret-fixture-r1",
        "-v", "secret_uid=" + uid, "-v", "operation_ref=secop_fixture"]


def run(args, data=None, timeout=30, cwd=None):
    return subprocess.run(args, input=data, text=True, capture_output=True, timeout=timeout, cwd=cwd)


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def identify(cidfile, owner, image_id):
    """Сверяем полный ID, локальный образ, метку запуска и отключённую сеть."""
    container = cidfile.read_text(encoding="ascii").strip()
    require(re.fullmatch("[0-9a-f]{64}", container), "invalid fixture container ID")
    result = run(["docker", "container", "inspect", container])
    require(result.returncode == 0, "fixture container inspection failed")
    record, = json.loads(result.stdout)
    require(record["Id"] == container and record["Image"] == image_id and
            record["Config"]["Labels"].get(label) == owner and
            record["HostConfig"]["NetworkMode"] == "none", "fixture ownership mismatch")
    return container, [v["Name"] for v in record["Mounts"] if v["Type"] == "volume"]


columns = {
    "runtime_secrets": ["ref"],
    "runtime_secret_revisions": ["secret_uid", "secret_name"],
    "runtime_secret_operations": ["ref", "terminal_secret_snapshot"],
    "runtime_secret_drafts": ["encrypted_descriptor"],
    "runtime_secret_draft_operations": ["ref", "terminal_snapshot", "encrypted_cleanup_descriptor", "materialization_cleanup_descriptor"],
    "provider_credential_revisions": ["secret_uid"],
    "provider_credential_cleanup_tasks": ["secret_uid"],
    "integration_credential_revisions": ["secret_uid"],
    "email_credential_descriptors": ["secret_uid"],
    "runtime_revisions": ["provider_secret_uid", "safe_snapshot"],
    "runtime_environment_versions": ["secret_descriptors"],
    "runtime_environment_drafts": ["specification"],
    "runtime_secret_draft_impact_items": ["snapshot"],
}


def exercise(binary, dsn):
    def psql(database, text, user="postgres", variables=()):
        return run(["docker", "exec", "-i", container, "psql", "-X", "-qAt", "-U", user,
                    "-d", database, "-v", "ON_ERROR_STOP=1", *variables], text)

    local = run(["docker", "image", "inspect", "--format", "{{.Id}}", image])
    image_id = local.stdout.strip()
    require(local.returncode == 0 and re.fullmatch("sha256:[0-9a-f]{64}", image_id),
            "pinned PostgreSQL image unavailable")
    cidfile = binary.parent / "container.id"
    owner = secrets.token_hex(16)
    try:
        started = run(["docker", "run", "-d", "--pull=never", "--network=none",
                       "--cidfile", str(cidfile), "--label", f"{label}={owner}",
                       "-e", "POSTGRES_HOST_AUTH_METHOD=trust", "--mount", f"type=bind,src={binary},dst=/fixture-cli,readonly",
                       "--mount", f"type=bind,src={dsn},dst=/fixture-dsn,readonly", image])
        require(started.returncode == 0, "fixture container did not start")
        container, _ = identify(cidfile, owner, image_id)
        require(started.stdout.strip() == container, "fixture container ID mismatch")
        deadline = time.monotonic() + 30
        # Временный initdb server слушает только Unix socket; ждём финальный TCP listener.
        while run(["docker", "exec", container, "pg_isready", "-h", "127.0.0.1", "-U", "postgres"]).returncode:
            assert time.monotonic() < deadline
            time.sleep(1)
        bootstrap = (root / "deploy/k8s/base/platform-state/postgresql/10-bootstrap.sql").read_text()
        assert psql("postgres", bootstrap).returncode == 0
        assert run(["docker", "exec", "-e", "CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE=/fixture-dsn", container,
                    "/fixture-cli", "up"], timeout=90).returncode == 0, "canonical migration failed"
        actual = psql("control_plane", sql, variables=pins)
        assert actual.returncode == 0 and actual.stdout.strip() == "f", "actual owner schema query failed"
        assert psql("postgres", "CREATE DATABASE orphan_reference_fixture;").returncode == 0
        definitions = ["CREATE SCHEMA control_plane;"]
        types = {}
        for table, fields in columns.items():
            definitions.append(f"CREATE TABLE control_plane.{table} (")
            fields_sql = []
            for field in fields:
                result = psql("control_plane", f"SELECT format_type(a.atttypid,a.atttypmod) FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='control_plane' AND c.relname='{table}' AND a.attname='{field}' AND NOT a.attisdropped;")
                value = result.stdout.strip()
                assert result.returncode == 0 and value in ("text", "uuid", "jsonb"), "unexpected canonical column type"
                types[table, field] = value
                fields_sql.append(field + " " + value)
            definitions.append(",".join(fields_sql) + ");")
        assert psql("orphan_reference_fixture", "\n".join(definitions)).returncode == 0
        for (table, field), kind in types.items():
            values = [json.dumps({"nested": [{"PascalCase": target}]}) for target in (uid, "sec_orphanfixture", "runtime-secret-fixture-r1")] if kind == "jsonb" else [uid if "uid" in field else "runtime-secret-fixture-r1" if field == "secret_name" else "sec_orphanfixture" if table == "runtime_secrets" else "secop_fixture"]
            for value in values:
                assert psql("orphan_reference_fixture", f"INSERT INTO control_plane.{table}({field}) VALUES ('{value}');").returncode == 0
                result = psql("orphan_reference_fixture", sql, variables=pins)
                assert result.returncode == 0 and result.stdout.strip() == "t", f"missing reference group {table}.{field}"
                assert psql("orphan_reference_fixture", f"TRUNCATE control_plane.{table};").returncode == 0
        assert psql("orphan_reference_fixture", "CREATE ROLE orphan_narrow LOGIN; GRANT USAGE ON SCHEMA control_plane TO orphan_narrow; GRANT SELECT ON ALL TABLES IN SCHEMA control_plane TO orphan_narrow;").returncode == 0
        assert psql("orphan_reference_fixture", sql, user="orphan_narrow", variables=pins).returncode != 0
        print("Runtime orphan PostgreSQL passed: canonical migrated schema, every historical/direct/cross-purpose group, global-reader refusal")
    finally:
        # После отказа запуска или потери ответа допустима только проверенная принадлежность по ID.
        if cidfile.exists():
            container, volumes = identify(cidfile, owner, image_id)
            require(run(["docker", "rm", "-fv", container]).returncode == 0, "fixture removal failed")
            for volume in volumes:
                result = run(["docker", "volume", "inspect", volume])
                require(result.returncode != 0 and "no such volume" in result.stderr.lower(), "volume removal unconfirmed")


if __name__ == "__main__":
    require(__debug__, "fixture requires Python assertions")
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "cli"
        assert run(["go", "build", "-o", str(binary), "./cmd/cli"], timeout=120,
                   cwd=root / "services/internal/control-plane").returncode == 0
        binary.chmod(0o555)
        dsn = Path(tmp) / "fixture-dsn"
        dsn.write_text("postgresql://control_plane_migrator@127.0.0.1/control_plane?sslmode=disable")
        exercise(binary, dsn)
