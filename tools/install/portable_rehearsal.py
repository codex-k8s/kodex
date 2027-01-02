"""Проверка доверенной копии в одноразовой локальной базе без подключения к сети."""

import json
import re
import subprocess
import time

import bootstrap_upgrade as upgrade
import portable_wizard as wizard

IMAGE = 'postgres@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7'
# Эталоны получены через pg_dump и pg_restore на чистых миграциях с правами backup.
# После разбора CHECK меняется группировка скобок. Для рабочей БД действуют только исходные хеши.
RESTORED = {
    20261218000200: 'eb34ed0df4af2a291ee25ae82f35da5cc69dc1b0d2669fa848e52c2dc8bcca98',
    20261222000100: 'b8082f09b256bbde5f17ed22c5d4ce613b13de12e147944e71b4b4d5d554cb44',
    20261222000200: '4ab6891a3d2ffdb0e97836b9e7e09d05c8b970826fe8bdbfe22a32ea58ec0446',
    20261222000300: '9d98e1f599138aba9f330517aabd5a43db75c2ace4605842f1f5a0422eeddbbf',
    20261222000400: 'becfea883bb605eb055b6af1764ccb45fcac8634aa033382c19c1c143f696680',
    20261222000500: '2e4d20a0f170a7024dc1538b90cec939526c82c0a6154af5c516240bb1348a5a',
    20261222000600: '80ad0c0a7455a7a6266f8e66c7029dd50c2cdfa63f9925b1333ad5dd06ed1c73',
    20261222000700: '0cb488c421b72fddba363b6c9a2b49a76e5d7ca07c94794aa8b0c3a44ee60442',
    20261223000100: '1eae94e2f6bc11a73fc12ad4150c8acb7b965a396e4fce9c3f3376021e5dd0ba',
    20261224000100: 'e992f2226a2077fe0386ffa2cdb7fad8ec8b97754bd5164adcd748744bff400a',
    20261224000200: '93c397494ddd59273a2d7d5fe7d562f6eb847326616a0c3f90a0a69255a9d99d',
    20261228000100: '93c397494ddd59273a2d7d5fe7d562f6eb847326616a0c3f90a0a69255a9d99d',
    20261228000200: 'e679735d2a26e19283adc6993971a438e91b5de0bee47c76e27db4a19b2ef554',
    20261228000250: '28c44356de68ce8bbebeb28fd1d3070e4acf06782379cd13b8c92a7a2baceb21',
    20261228000300: '8be31b4ebef76e69990807241a16141bdbccd6102c1e2e0b6a441f6afcc2ff5a',
    20261228000400: '942caa2b6d28b87140ea8ef50b28450a5e8e968d39a430c6298a09c5f6abdd3d',
    20261229000100: 'c6ba2d3f69a67ed037276821c37a99f635e25658aeeda56a08b73c9cfda0da8a',
    20261229000200: '30e302169fabc98d95593425140997aa8b9190084350bce05ecba85e4e48dc72',
    20261230000100: 'dd3e98b620bfb309d38e48f9a4517770582750d0da8c893126e04e941d7940e9',
    20261230000200: '0e0fa44fdd93d88e57a04250a0c613cdcf58eab0e158c721e9a102d35b461d7b',
    20261230000300: '2c1cacb230c37384e29c29e9d79eca950899118f99d73c27ab0592fde4a82b52',
    20261230000400: 'c1fa65e26efd691eb4d0905dba651dc63238543d9a65df70dbb126613a4fb01b',
    20261230000500: 'e97757a4f24789e10bc9ba964e07b9d85a5de123f8db8fe00fed5873d192a8fb',
    20261230000600: 'cb5536fc11b4764cf49880749a7e4060d01064689634e6087e6849bb0f4e7288',
    20261230000700: '7e7b48a8c56ca94575b1660f7210cea13bc4f17113da194b570c83eaafed0267',
    20261230000800: '4cf2e352ddc10c7b70b85862c0295b11c1160a7d69ed6bc0e3cf04b1122dc76a',
    20261230000900: '48292639e2d52fedfb1ec559f81339284798269486a3e74b9e1b22272096331f',
    20261230001000: '50048ce3c84013bc9f166549f42d3a9f3791cd3bc7265f197eac015c7d1d04b1',
    20261230001100: 'a7f50edb3080c5da6c1867cf06a1a1d3dc96fd540b460a3267eb6a37597927c1',
    20261230001200: 'd4a8efe4ecbcdfa66fd9c5430e4e61e11f3dc2e06ea6a24e4f1f34f837061533',
}
INVALID = 'REHEARSAL_CATALOG_INVALID'
FAILED = 'REHEARSAL_FAILED'
MIGRATIONS = (
    (20261222000100, 'private_agent_chats', '1468a6df7cf3961e4d2bcde70166243214bdba5f3dec3a1617f303d8af72094c'),
    (20261222000200, 'provider_route_decisions', '2113a545f4c34463e18f807a14fc5925e8609ccc4a6e6ff0aaf4e0a79b46d7ed'),
    (20261222000300, 'installation_backup', '498479bf423793647fb8b00d4bf9e34e8b564b03e45e41466d979b340e9971b0'),
    (20261222000400, 'skill_file_visibility', '916c17484c6a3d9aca32ee673f6aad6307a748c658e05029fb832d2fcfb67450'),
    (20261222000500, 'backup_rehearsal', '4e28b72245b1ae4d6949b5f73de6811246aa4e86b4281fdf7b43dfea2b8ffe51'),
    (20261222000600, 'installation_availability', '8231a59964baac314127e65f96ce6315a9f323cbfcfb682477a5ce514c21456e'),
    (20261222000700, 'runtime_file_run_target', '92be6c70c91fea291afe8bd0489ed216d06017e0070f1e7b20a92bd41876ca7f'),
    (20261223000100, 'project_file_folders', '91c6aa0b9649a446316485fb80d314590409327d22a981c5add9dfb424f8523f'),
    (20261224000100, 'probe_diagnostics', '4fd3f6cdab18c31d61ff22ac7ffeef5a96a02540d386dccb698e19d7d4660f2a'),
    (20261224000200, 'chat_shares', '68ccd9d865f8a0b6677be4047b4d19ddfc0467ab9164773a90aeecafbe77050c'),
    (20261228000100, 'chat_overview', '9ce55ad074aeadb10bbdc8e51422a07745ea5a11f32db50c1c21357a0e35020f'),
    (20261228000200, 'private_files', '5df0ae828b5127b8a8575658e5ffc7a92e447abd9abdd961f1a4665fee5ec0c6'),
    (20261228000250, 'chat_rooms', '09eeb9a75e80079e63999d9ed0d42259deab4b239f3336b77054dcad53c8eeee'),
    (20261228000300, 'support_views', '976a0951b202cbad5d240b68024288f8ac72d892989258ded110e98607cf5b68'),
    (20261228000400, 'chat_room_outputs', '816710f40c0989b2f8dbad0b2a4a8d7f23559481211ddd7025ee895ce30fa541'),
    (20261229000100, 'local_model_providers', '4eab322a006f2ac07871ce33793218cef5634b436733fae00c07819fd5d67078'),
    (20261229000200, 'wait_for_human', '0984eab712f95fbfe7f8adbb469c5a8825f0e8c37ebf3f44d3b90ac60dbacce3'),
    (20261230000100, 'chat_text_review', 'ccd9ae36f073f2e68f85bcb44e7d8adc630efc7c5233d1c8caeebb5bb49cb9ed'),
    (20261230000200, 'jira_description', 'c7f152eb72ad3895d5e3c9d12abbc40ad4b1393a4c8de9ac92f5a41b167470e7'),
    (20261230000300, 'continuation_revision', '503a469dacf7d92257a1fd342e0712e25b3c224dc9a12d5383b8fdb0d34d5755'),
    (20261230000400, 'workflow_journal_effect', 'e6975bd367eb5bf22ee05461ae6a1fddf099766b848b68328223c9e9ce0df363'),
    (20261230000500, 'model_choice', 'e96090bd677785060c6318979ec271c478f69c999bb9fb0e918c60f47f57987c'),
    (20261230000600, 'github_review_url', 'f0b61f64d5161bb6cde898c839fdfb60d2502c0d680877e85263cfdc9801a48a'),
    (20261230000700, 'git_workspace', '472ae161280e2f5e3f4665403d4b8ad3839212ea3316445713e0713ee36fcf88'),
    (20261230000800, 'application_release', '1cfa45bc8f0c2816465bfa80ba96b9ff9dfe937a54aeb031e3105e1116ede9dc'),
    (20261230000900, 'git_workflow', '93e9b2917e8aef1643a073e02333fdb4176411c7fa7fee45f94eb44fc92623da'),
    (20261230001000, 'automations', '14e0abfcdb905377690f7f092c79cc9a33ce4ef1f0a2b52b615b39b684707eda'),
    (20261230001100, 'git_transfer', 'a661d74d2b07d82a1c003a97349148dbffc3fa8edf2a42869921a547661697ca'),
    (20261230001200, 'coordinator_retry', 'bc1605720c7b1e290845dc9a4ba43d6e61c52811258bfdfed24166cdc500708f'),
)
COUNTS = b"""SELECT (SELECT count(*) FROM control_plane.runs),
 (SELECT count(*) FROM control_plane.artifacts),
 (SELECT count(*) FROM control_plane.model_provider_route_registrations);"""


# PostgreSQL разворачивает BETWEEN в CHECK имени папки при pg_dump.
# После исполнения исходной миграции вложенность AND отличается до следующего
# восстановления. На каждом этапе допускается только его точный каталог.
MIGRATED = RESTORED | {
    20261230001100: 'fe45506a911dab2631323a2d5ab0ec096e1b1aa8382a5ecba436c1f3110058bb',
    20261223000100: '85d00bb413ce10d486209f08eb45060533f4e364f74e1cc8f8e2cb500e0d30ef',
    20261224000100: 'e992f2226a2077fe0386ffa2cdb7fad8ec8b97754bd5164adcd748744bff400a',
    20261224000200: '93c397494ddd59273a2d7d5fe7d562f6eb847326616a0c3f90a0a69255a9d99d',
    20261228000100: '93c397494ddd59273a2d7d5fe7d562f6eb847326616a0c3f90a0a69255a9d99d',
    20261228000200: 'e679735d2a26e19283adc6993971a438e91b5de0bee47c76e27db4a19b2ef554',
    20261228000250: '28c44356de68ce8bbebeb28fd1d3070e4acf06782379cd13b8c92a7a2baceb21',
    20261228000300: '8be31b4ebef76e69990807241a16141bdbccd6102c1e2e0b6a441f6afcc2ff5a',
    20261228000400: '942caa2b6d28b87140ea8ef50b28450a5e8e968d39a430c6298a09c5f6abdd3d',
    20261229000100: 'c6ba2d3f69a67ed037276821c37a99f635e25658aeeda56a08b73c9cfda0da8a',
}


# В 1100 появляется CHECK с BETWEEN. При переходе через эту миграцию
# без промежуточного pg_restore его исходная группировка сохраняется в 1200.
# Для копии самой 1100 нужен уже нормализованный CHECK из дампа.
AFTER_GIT_TRANSFER = {
    20261230001200: '62534e14f75c003c6ab79ea330d6b8b3b5963a71d4490937724f155f842ba637',
}


def check(raw, *, restored_from=None):
    value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    version = value.get('gooseVersion')
    wizard.require(type(version) is int and version in RESTORED and version in upgrade.EXACT_CATALOG_PROOFS, INVALID)
    catalog = RESTORED[version]
    if restored_from is not None:
        wizard.require(type(restored_from) is int and restored_from in RESTORED and restored_from < version, INVALID)
        catalog = MIGRATED[version]
        if restored_from < upgrade.GIT_TRANSFER_SCHEMA and version in AFTER_GIT_TRANSFER:
            catalog = AFTER_GIT_TRANSFER[version]
    expected = dict(
        database='control_plane',
        readOnly='on',
        serverVersionNum=180003,
        gooseVersion=version,
        historySHA256=upgrade.EXACT_CATALOG_PROOFS[version][0],
        catalogSHA256=catalog,
        publicSequenceSafe=True,
    )
    wizard.require(json.dumps(value, sort_keys=True) == json.dumps(expected, sort_keys=True), INVALID)
    return version


def trial(query):
    catalog = upgrade.current_image_catalog_query(wizard.ROOT / 'tools/release')
    version = check(query(catalog))
    if version == upgrade.CURRENT_IMAGE_SCHEMA:
        return str(version)
    before = query(COUNTS)
    wizard.require(re.fullmatch(rb'[0-9]+\|[0-9]+\|[0-9]+\n', before), INVALID)
    versions = [version]
    for target, name, checksum in MIGRATIONS:
        if target <= version:
            continue
        wizard.require(target in upgrade.EXACT_CATALOG_PROOFS and
                       versions[-1] in upgrade.EXACT_CATALOG_FORWARD.get(target, ()), INVALID)
        path = wizard.ROOT / 'services/internal/control-plane/cmd/cli/migrations' / f'{target}_{name}.sql'
        sql = path.read_bytes()
        wizard.require(wizard.checksum(sql) == checksum, INVALID)
        query(
            b'BEGIN;SET SESSION AUTHORIZATION control_plane_migrator;\n'
            + sql.split(b'-- +goose Down')[0]
            + f'\nINSERT INTO public.goose_db_version(version_id,is_applied) VALUES({target},true);COMMIT;'.encode()
        )
        wizard.require(check(query(catalog), restored_from=version) == target and query(COUNTS) == before, INVALID)
        versions.append(target)
    wizard.require(versions[-1] == upgrade.CURRENT_IMAGE_SCHEMA, INVALID)
    return ' → '.join(map(str, versions))


def docker(args, timeout=60, **kwargs):
    try:
        return subprocess.run(
            ['docker', '--host=unix:///var/run/docker.sock', *args],
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=True,
            timeout=timeout,
            **kwargs,
        ).stdout
    except (OSError, subprocess.SubprocessError):
        raise wizard.Rejected(FAILED) from None


def restore(stream):
    # При потере окна процесс завершится по таймеру внутри контейнера. Нет томов с хоста.
    cid = (
        docker(
            [
                'run',
                '--rm',
                '--detach',
                '--pull=never',
                '--network=none',
                '--log-driver=none',
                '--cap-drop=ALL',
                '--user=70:70',
                '--read-only',
                '--security-opt=no-new-privileges',
                '--pids-limit=120',
                '--memory=5g',
                '--memory-swap=5g',
                '--cpus=2',
                '--tmpfs',
                '/var/lib/postgresql:rw,noexec,nosuid,nodev,size=4g,uid=70,gid=70,mode=0700',
                '--tmpfs',
                '/var/run/postgresql:rw,noexec,nosuid,nodev,uid=70,gid=70,mode=0700',
                '--tmpfs',
                '/tmp:rw,noexec,nosuid,nodev,size=48m',
                '--entrypoint=timeout',
                IMAGE,
                '-s',
                'KILL',
                '840',
                'sh',
                '-ec',
                'initdb -U postgres --auth-host=reject --auth-local=trust >/dev/null && '
                'exec postgres -c listen_addresses= -c log_statement=none -c log_min_error_statement=panic -c max_wal_size=256MB',
            ],
            stdin=subprocess.DEVNULL,
        )
        .decode()
        .strip()
    )
    wizard.require(re.fullmatch('[a-f0-9]{64}', cid), FAILED)
    try:
        cmd = ['exec', '-i', cid]

        def query(sql, database='control_plane'):
            return docker(
                cmd + ['psql', '-XqAt', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', database], input=sql
            )

        for _ in range(60):
            if (
                docker(cmd + ['sh', '-c', 'pg_isready -q -U postgres && echo ready || true'], input=b'').strip()
                == b'ready'
            ):
                break
            time.sleep(0.5)
        else:
            raise wizard.Rejected(FAILED)
        bootstrap = (wizard.ROOT / 'deploy/k8s/base/platform-state/postgresql/10-bootstrap.sql').read_bytes()
        query(bootstrap.split(b'\\connect control_plane')[0], 'postgres')
        docker(
            cmd + ['pg_restore', '-U', 'postgres', '--exit-on-error', '-d', 'control_plane'],
            stdin=stream,
            timeout=500,
        )
        return trial(query)
    finally:
        docker(['rm', '-f', '-v', cid], stdin=subprocess.DEVNULL)
