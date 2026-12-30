#!/usr/bin/env python3
"""Проверка различий CHECK после pg_restore и перехода к 1200 на одноразовых схемах."""

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'tools/install'))
import portable_rehearsal as rehearsal

CP = ROOT / 'services/internal/control-plane'
MIGRATIONS = CP / 'cmd/cli/migrations'
SOURCES = (20261230000600, 20261230001000, 20261230001100, 20261230001200)
VERSION = SOURCES[-1]
ACL = b"""
GRANT CONNECT ON DATABASE control_plane TO kodex_backup_reader;
GRANT USAGE ON SCHEMA public, control_plane TO kodex_backup_reader;
GRANT SELECT ON ALL TABLES IN SCHEMA public, control_plane TO kodex_backup_reader;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public, control_plane TO kodex_backup_reader;
ALTER DEFAULT PRIVILEGES FOR ROLE control_plane_owner IN SCHEMA control_plane
  GRANT SELECT ON TABLES TO kodex_backup_reader;
ALTER DEFAULT PRIVILEGES FOR ROLE control_plane_owner IN SCHEMA control_plane
  GRANT USAGE, SELECT ON SEQUENCES TO kodex_backup_reader;
"""
CHECKS = b"""SELECT jsonb_object_agg(conrelid::regclass::text||'.'||conname,pg_get_constraintdef(oid))
FROM pg_catalog.pg_constraint WHERE connamespace='control_plane'::regnamespace AND contype='c';"""


def require(condition, reason):
    if not condition:
        raise RuntimeError(reason)


def predecessor(directory):
    """Исключить из go:embed только более поздние версии. Исходные файлы не меняются."""
    overlay = directory / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {
        str(path): '' for path in MIGRATIONS.glob('*.sql') if int(path.name.split('_')[0]) > SOURCES[0]
    }}))
    binary = directory / 'cli'
    subprocess.run(['go', 'build', '-p', '2', '-overlay', str(overlay), '-o', str(binary), './cmd/cli'],
                   env={**os.environ, 'CGO_ENABLED': '0', 'GOWORK': 'off', 'GOFLAGS': ''}, cwd=CP,
                   check=True, timeout=240)
    binary.chmod(0o555)
    return binary


def docker(*args, data=b'', timeout=90):
    """Запуск без печати параметров подключения и текста входного SQL."""
    result = subprocess.run(['docker', *args], input=data, capture_output=True, timeout=timeout)
    require(result.returncode == 0, 'disposable Docker operation failed: ' + args[0])
    return result.stdout


def disposable(binary):
    """При недоступности процесса-родителя контейнер автоматически завершится по таймеру."""
    require(os.getenv('DOCKER_HOST', 'unix://').startswith('unix://') and
            docker('context', 'inspect', '--format', '{{.Endpoints.docker.Host}}').startswith(b'unix://'),
            'local Docker required')
    cid = docker(
        'run', '-d', '--rm', '--network=none', '--pull=never', '--read-only', '--memory=1g', '--memory-swap=1g',
        '--user=70:70', '--cpus=1', '--pids-limit=128', '--security-opt=no-new-privileges', '--cap-drop=ALL',
        '--log-driver=none', '--tmpfs', '/var/lib/postgresql:rw,noexec,nosuid,nodev,size=512m,mode=0700,uid=70,gid=70',
        '--tmpfs', '/var/run/postgresql:rw,noexec,nosuid,nodev,size=16m,mode=0775,uid=70,gid=70',
        '--tmpfs', '/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777',
        '--mount', f'type=bind,src={binary},dst=/fixture,readonly',
        '--entrypoint=timeout', rehearsal.IMAGE, '-s', 'KILL', '760', 'sh', '-ec',
        'initdb -U postgres --auth-host=trust --auth-local=trust >/dev/null && '
        'exec postgres -c listen_addresses=127.0.0.1 -c shared_buffers=32MB -c max_wal_size=64MB '
        '-c min_wal_size=32MB -c checkpoint_timeout=30s -c log_statement=none -c log_min_error_statement=panic'
    ).decode().strip()
    require(re.fullmatch('[a-f0-9]{64}', cid), 'fixture identity unavailable')
    return cid


def run(cid):
    """Идентификатор контейнера получен только от собственного docker run."""
    def call(*args, data=b''):
        return docker('exec', '-i', cid, *args, data=data)

    def query(sql, database='control_plane'):
        return call('psql', '-XqAt', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', database, data=sql)

    for _ in range(60):
        if call('sh', '-ec', 'pg_isready -q -h 127.0.0.1 -U postgres && echo ready || true') == b'ready\n':
            break
        time.sleep(0.5)
    else:
        raise RuntimeError('database unavailable')
    query((ROOT / 'deploy/k8s/base/platform-state/postgresql/10-bootstrap.sql').read_bytes(), 'postgres')
    call('sh', '-ec', 'umask 077; printf %s "postgresql://control_plane_migrator@127.0.0.1/control_plane?sslmode=disable" '
         '>/tmp/fixture; CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE=/tmp/fixture /fixture up')
    query(ACL)
    catalog = rehearsal.upgrade.current_image_catalog_query(ROOT / 'tools/release')
    require(json.loads(query(catalog))['gooseVersion'] == SOURCES[0], 'unexpected predecessor')

    def dump(version):
        call('pg_dump', '-U', 'postgres', '-Fc', '-d', 'control_plane', '-f', '/tmp/' + str(version))

    dump(SOURCES[0])
    for version, name, checksum in rehearsal.MIGRATIONS:
        if not SOURCES[0] < version <= VERSION:
            continue
        sql = (MIGRATIONS / f'{version}_{name}.sql').read_bytes()
        require(hashlib.sha256(sql).hexdigest() == checksum, 'unexpected SQL')
        query(b'BEGIN;SET SESSION AUTHORIZATION control_plane_migrator;\n' + sql.split(b'-- +goose Down')[0] +
              f'\nINSERT INTO public.goose_db_version(version_id,is_applied) VALUES({version},true);COMMIT;'.encode())
        if version in SOURCES:
            dump(version)

    comparisons = {}
    for source in SOURCES:
        call('dropdb', '-U', 'postgres', 'control_plane')
        call('createdb', '-U', 'postgres', '-O', 'control_plane_owner', 'control_plane')
        call('pg_restore', '-U', 'postgres', '--exit-on-error', '-d', 'control_plane', '/tmp/' + str(source))
        observed = {}

        def trace(sql):
            answer = query(sql)
            if sql == catalog:
                row = json.loads(answer)
                version = row['gooseVersion']
                observed[version] = row['catalogSHA256']
                print('CATALOG', source, version, observed[version], flush=True)
                if version == VERSION:
                    comparisons[source] = json.loads(query(CHECKS))
            return answer

        path = rehearsal.trial(trace)
        require(next(iter(observed)) == source and VERSION in observed, 'unexpected migration range')
        expected = ('34ab6178022f81510a743ac1dc390ec041a696bc7a00169d85b8f44b55f7ee4c'
                    if source < 20261230001100 else '1e89dbe5462d8aca1e35db699635aa644d2001dea1bfe2f2559e231c84819dc8')
        require(observed[VERSION] == expected, 'wrong final digest')
        print('TRIAL', path, flush=True)

    early, late = comparisons[SOURCES[0]], comparisons[SOURCES[2]]
    require(early == comparisons[SOURCES[1]] and late == comparisons[VERSION], 'CHECK differs within a cohort')
    require(early.keys() == late.keys(), 'different CHECK set')
    changed = {key for key, value in early.items() if value != late[key]}
    require(changed == {
        'control_plane.workspace_git_parts.workspace_git_parts_part_offset_check',
        'control_plane.workspace_git_transfers.workspace_git_transfers_check',
    }, 'unexpected CHECK difference')
    for key in sorted(changed):
        require(early[key].replace('CHECK ((((', 'CHECK (((', 1).replace(')) AND ((', ') AND ((', 1)
                == late[key], 'unexpected CHECK grouping')
        print('CHECK', key, early[key], late[key])
    print('PASS')


def main():
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix='kodex-rehearsal-catalog.') as directory:
        cid = disposable(predecessor(Path(directory)))
        try:
            run(cid)
        finally:
            docker('rm', '-f', '-v', cid)


if __name__ == '__main__':
    main()
