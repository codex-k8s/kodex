"""Наблюдение ожидающих запусков во время обслуживания без изменения очереди."""
import argparse
import json
from pathlib import Path
import re
import subprocess

import bootstrap_completion as completion
from deployment_profile import Rejected, require
from portable_state import State
from portable_wizard import Rejected as WizardRejected, lock_directory, private_directory, read_file, write_json

SCHEMA = 'kodex.installation-parked-queue/v1'
QUERY = Path(__file__).resolve().parent.parent / 'release' / 'installation-parked-queue-readback.sql'
COUNTS = {'parkedRoots', 'unfinishedRoots', 'parkedQueuedNodes', 'parkedQueuedTurns', 'activeLeases', 'openOwnerGates'}
KEYS = COUNTS | {'profile', 'database', 'readOnly', 'schemaHead', 'maintenanceVersion', 'maintenanceEnabled', 'queueSHA256'}


def read_pinned_receipt(path, expected):
    """Возвращает только точные байты приватной квитанции, указанной оператором."""
    require(completion.hex_value(expected), 'PARKED_QUEUE_RECEIPT_DIGEST_REQUIRED')
    raw = read_file(path, 8192, private=True)
    require(completion.digest(raw) == expected, 'PARKED_QUEUE_RECEIPT_DIGEST_MISMATCH')
    return raw


def observe(state, identity, version, schema_head):
    """Сверяет namespace до и после чтения очереди и материализует только краткое свидетельство."""
    require(completion.identity(state) == identity, 'PARKED_QUEUE_TARGET_MISMATCH')
    query = QUERY.read_bytes()
    scoped = (b"BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\n"
              b"SET LOCAL search_path=pg_catalog;\nSET LOCAL statement_timeout='5s';\n"
              + query + b"\nROLLBACK;\n")
    result = subprocess.run([
        'kubectl', '--kubeconfig', str(state.kubeconfig), '--context', state.context,
        '--request-timeout=12s', '-n', 'kodex-system', 'exec', '-i', 'kodex-postgresql-0',
        '-c', 'postgresql', '--', 'psql', '-XqAt', '-U', 'postgres', '-d', 'control_plane',
        '-v', 'ON_ERROR_STOP=1',
    ], input=scoped, capture_output=True, timeout=16)
    require(result.returncode == 0 and 0 < len(result.stdout) <= 8192, 'PARKED_QUEUE_READ_FAILED')
    row = json.loads(result.stdout, object_pairs_hook=completion.unique_object)
    require(isinstance(row, dict) and set(row) == KEYS and row['profile'] == 'INSTALLATION_PARKED_QUEUE_V1'
            and row['database'] == 'control_plane' and row['readOnly'] == 'on'
            and type(row['schemaHead']) is int and row['schemaHead'] == schema_head
            and type(row['maintenanceVersion']) is int and type(row['maintenanceEnabled']) is bool
            and all(type(row[key]) is int and row[key] >= 0 for key in COUNTS)
            and completion.hex_value(row['queueSHA256']), 'PARKED_QUEUE_READBACK_REJECTED')
    require(row['maintenanceEnabled'] and row['maintenanceVersion'] == version, 'PARKED_QUEUE_MAINTENANCE_CHANGED')
    require(not any(row[key] for key in ('unfinishedRoots', 'activeLeases', 'openOwnerGates')), 'PARKED_QUEUE_WORK_REMAINS')
    require(completion.identity(state) == identity, 'PARKED_QUEUE_TARGET_MISMATCH')
    return {'schema': SCHEMA, 'context': state.context, **identity, 'queueSQLSHA256': completion.digest(query), 'observation': row}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('capture', 'verify'))
    parser.add_argument('--context', required=True)
    parser.add_argument('--kubeconfig', type=Path, required=True)
    parser.add_argument('--cluster-uid', required=True)
    parser.add_argument('--namespace-uid', required=True)
    parser.add_argument('--schema-head', type=int)
    parser.add_argument('--maintenance-version', type=int)
    parser.add_argument('--render-sha256', required=True)
    parser.add_argument('--receipt', type=Path, required=True)
    parser.add_argument('--receipt-sha256')
    args = parser.parse_args()
    try:
        verify = args.action == 'verify'
        require(re.fullmatch(r'[A-Za-z0-9_.:@/-]{1,160}', args.context) and
                completion.uuid_value(args.cluster_uid) and completion.uuid_value(args.namespace_uid) and
                completion.hex_value(args.render_sha256), 'PARKED_QUEUE_SCOPE_REQUIRED')
        require(args.receipt.is_absolute() and args.receipt.parent.resolve() == args.receipt.parent and
                verify == (args.receipt_sha256 is not None) and
                verify == (args.schema_head is None) and verify == (args.maintenance_version is None),
                'PARKED_QUEUE_INPUT_REQUIRED')
        private_directory(args.receipt.parent)
        with lock_directory(args.receipt.parent):
            identity = {'cluster_uid': args.cluster_uid, 'namespace_uid': args.namespace_uid}
            receipt_scope = {'schema': SCHEMA, 'context': args.context, **identity, 'renderSHA256': args.render_sha256}
            version, schema_head = args.maintenance_version, args.schema_head
            if verify:
                before = json.loads(read_pinned_receipt(args.receipt, args.receipt_sha256),
                                    object_pairs_hook=completion.unique_object)
                require(isinstance(before, dict) and all(before.get(key) == value for key, value in receipt_scope.items())
                        and isinstance(before.get('observation'), dict), 'PARKED_QUEUE_RECEIPT_SCOPE_MISMATCH')
                version = before['observation'].get('maintenanceVersion')
                schema_head = before['observation'].get('schemaHead')
            require(type(version) is int and 0 < version < (1 << 53) and
                    type(schema_head) is int and 0 < schema_head < (1 << 53), 'PARKED_QUEUE_SCOPE_REQUIRED')
            state = State(args.context, args.kubeconfig)
            current = observe(state, identity, version, schema_head)
            current['renderSHA256'] = args.render_sha256
            if not verify:
                write_json(args.receipt, current)
                raw = read_file(args.receipt, 8192, private=True)
                require(json.loads(raw, object_pairs_hook=completion.unique_object) == current, 'PARKED_QUEUE_RECEIPT_REJECTED')
                print(json.dumps({'status': 'PARKED_QUEUE_CAPTURED', 'receiptSHA256': completion.digest(raw),
                                  'parkedRoots': current['observation']['parkedRoots']}))
            else:
                require(json.dumps(before, sort_keys=True) == json.dumps(current, sort_keys=True), 'PARKED_QUEUE_CHANGED')
                print(json.dumps({'status': 'PARKED_QUEUE_VERIFIED', 'parkedRoots': current['observation']['parkedRoots']}))
    except (Rejected, WizardRejected) as error:
        raise SystemExit(str(error)) from None
    except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError):
        raise SystemExit('PARKED_QUEUE_INPUT_REJECTED') from None


if __name__ == '__main__':
    main()
