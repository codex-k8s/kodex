"""Точная связь каталожного выпуска с заявкой владельца в PostgreSQL."""

import hashlib
import json
import re
import subprocess

from bootstrap_completion import uuid_value, unique_object
from deployment_profile import Rejected, require
from provider_sandbox_transition import postgres_binding, postgres_command

REQUEST_REF = re.compile(r'preg_[A-Za-z0-9_-]{24}')
HEX_SHA = re.compile(r'[a-f0-9]{64}')
REQUEST_STATES = ('SUBMITTED', 'CANCELLED', 'APPROVED', 'APPLYING', 'RECONCILIATION_REQUIRED', 'PUBLISHED', 'DECLINED')
PIN_FIELDS = ('planSha256', 'catalogSha256', 'clusterUID', 'namespaceUID')
TRANSITIONS = {'invalidate': (('APPROVED',), 'SUBMITTED'), 'approve': (('SUBMITTED',), 'APPROVED'), 'begin': (('APPROVED',), 'APPLYING'),
               'reconcile': (('APPLYING',), 'RECONCILIATION_REQUIRED'),
               'resume': (('RECONCILIATION_REQUIRED',), 'APPLYING'),
               'publish': (('APPLYING', 'RECONCILIATION_REQUIRED'), 'PUBLISHED')}


def sql_text(value):
    """Кодирует значение как данные SQL, без интерполяции синтаксиса из запроса."""
    return f"convert_from(decode('{value.encode().hex()}', 'hex'), 'UTF8')"


def postgres_guard(binding):
    """Проверяет owner role и backend в том же SQL-сеансе, который выполняет переход."""
    backend = binding['backend']
    system, database = backend['system'], backend['database']
    require(isinstance(system, str) and re.fullmatch(r'[1-9][0-9]{0,19}', system) and type(database) is int and database > 0,
            'PROVIDER_PUBLICATION_POSTGRES_BINDING_INVALID')
    return ("session_user = 'postgres' AND "
            f"(SELECT system_identifier::text FROM pg_catalog.pg_control_system()) = '{system}' AND "
            f"(SELECT oid::bigint FROM pg_catalog.pg_database WHERE datname = pg_catalog.current_database()) = {database}")


def execute(state, binding, statement, bound=4096):
    """Использует штатный локальный owner transport и допускает только один ограниченный ответ."""
    require(postgres_binding(state) == binding, 'PROVIDER_PUBLICATION_POSTGRES_DRIFT')
    result = subprocess.run(postgres_command(state), input=statement.encode(), timeout=20, capture_output=True, check=True)
    require(0 < len(result.stdout) <= bound, 'PROVIDER_PUBLICATION_OWNER_RESPONSE_INVALID')
    value = json.loads(result.stdout, object_pairs_hook=unique_object)
    require(isinstance(value, dict) and postgres_binding(state) == binding, 'PROVIDER_PUBLICATION_POSTGRES_DRIFT')
    return value


def read_request(state, binding, ref, with_document=False):
    """Читает только точную заявку, опционально возвращая документ для приватного экспорта."""
    require(isinstance(ref, str) and REQUEST_REF.fullmatch(ref), 'PROVIDER_PUBLICATION_REQUEST_REF_INVALID')
    payload = ", 'registrationHex', pg_catalog.encode(request.registration, 'hex')" if with_document else ''
    statement = (
        "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL statement_timeout = '5s'; "
        "SELECT pg_catalog.jsonb_build_object('ref',request.ref,'version',request.version,'state',request.state,"
        "'registrationSha256',request.registration_sha256,'planSha256',request.plan_sha256,'catalogSha256',request.catalog_sha256,"
        f"'clusterUID',request.cluster_uid,'namespaceUID',request.namespace_uid{payload}) "
        "FROM control_plane.model_provider_route_registrations request "
        "JOIN control_plane.owner_claim_contracts claim ON claim.organization_id = request.organization_id "
        "AND claim.stable_key = 'installation-owner' AND claim.state = 'CLAIMED' "
        f"WHERE request.ref = {sql_text(ref)} AND {postgres_guard(binding)}; ROLLBACK;\n"
    )
    value = execute(state, binding, statement, (2 * 65536 + 4096) if with_document else 4096)
    raw = None
    if with_document:
        encoded = value.pop('registrationHex', None)
        require(isinstance(encoded, str) and 2 <= len(encoded) <= 2 * 65536 and len(encoded) % 2 == 0 and
                re.fullmatch(r'[0-9a-f]+', encoded), 'PROVIDER_PUBLICATION_REQUEST_DOCUMENT_INVALID')
        raw = bytes.fromhex(encoded)
    require(set(value) == {'ref', 'version', 'state', 'registrationSha256', *PIN_FIELDS} and value['ref'] == ref and
            type(value['version']) is int and 0 < value['version'] < 2**63 and value['state'] in REQUEST_STATES and
            isinstance(value['registrationSha256'], str) and HEX_SHA.fullmatch(value['registrationSha256']) and
            (not with_document or hashlib.sha256(raw).hexdigest() == value['registrationSha256']),
            'PROVIDER_PUBLICATION_REQUEST_READBACK_INVALID')
    if value['state'] in ('APPROVED', 'APPLYING', 'RECONCILIATION_REQUIRED', 'PUBLISHED'):
        require(all(isinstance(value[key], str) and HEX_SHA.fullmatch(value[key]) for key in PIN_FIELDS[:2]) and
                all(uuid_value(value[key]) for key in PIN_FIELDS[2:]), 'PROVIDER_PUBLICATION_REQUEST_READBACK_INVALID')
    else:
        require(all(value[key] is None for key in PIN_FIELDS), 'PROVIDER_PUBLICATION_REQUEST_READBACK_INVALID')
    return value, raw


def pins(plan, plan_sha):
    return {'planSha256': plan_sha,
            'catalogSha256': hashlib.sha256(plan['catalog']['data']['provider.json'].encode()).hexdigest(),
            'clusterUID': plan['clusterUID'], 'namespaceUID': plan['namespaceUID']}


def request_for_plan(state, plan, plan_sha, *, invalidation_binding=None):
    """Сверяет application request и неизменяемые installation pins."""
    binding = plan['postgres']
    if invalidation_binding is not None:
        # После замены Pod той же базы можно только отозвать неиспользованное
        # решение. Исходный план остаётся неизменным, в том числе для аудита.
        require('reviewAttemptSha256' in plan and isinstance(binding, dict)
                and set(binding) == {'podUID', 'statefulSetUID', 'backend'}
                and uuid_value(binding['podUID']) and uuid_value(binding['statefulSetUID'])
                and isinstance(invalidation_binding, dict) and uuid_value(invalidation_binding.get('podUID'))
                and (binding | {'podUID': invalidation_binding['podUID']}) == invalidation_binding,
                'PROVIDER_PUBLICATION_POSTGRES_DRIFT')
        binding = invalidation_binding
    value, _ = read_request(state, binding, plan['requestRef'])
    if invalidation_binding is not None:
        require(value['state'] == 'APPROVED' and value['version'] == plan['requestVersion'] + 1,
                'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    require(value['registrationSha256'] == plan['registrationSha256'] and
            value['version'] >= plan['requestVersion'] and value['state'] not in ('CANCELLED', 'DECLINED'),
            'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    if value['state'] == 'SUBMITTED':
        require(value['version'] == plan['requestVersion'], 'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    else:
        require(all(value[key] == expected for key, expected in pins(plan, plan_sha).items()),
                'PROVIDER_PUBLICATION_REQUEST_PLAN_DRIFT')
    return value


def transition(state, plan, plan_sha, before, action, descriptor=None, *, invalidation_binding=None):
    """Выполняет один owner CAS. Потерянный ответ разрешается только точным readback."""
    predecessors, successor = TRANSITIONS[action]
    require(before['state'] in predecessors and (descriptor is not None) == (action == 'publish'),
            'PROVIDER_PUBLICATION_TRANSITION_INVALID')
    require(invalidation_binding is None or action == 'invalidate', 'PROVIDER_PUBLICATION_TRANSITION_INVALID')
    binding = plan['postgres'] if invalidation_binding is None else invalidation_binding
    require(request_for_plan(state, plan, plan_sha, invalidation_binding=invalidation_binding) == before,
            'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    pin = pins(plan, plan_sha)
    descriptor_sql = 'NULL::jsonb' if descriptor is None else (
        sql_text(json.dumps(descriptor, ensure_ascii=False, separators=(',', ':'), allow_nan=False)) + '::jsonb')
    args = [sql_text(before['ref']), str(before['version']) + '::bigint', sql_text(before['registrationSha256']), sql_text(action),
            sql_text(pin['planSha256']), sql_text(pin['catalogSha256']), sql_text(pin['clusterUID']) + '::uuid',
            sql_text(pin['namespaceUID']) + '::uuid', descriptor_sql]
    statement = ("BEGIN; SET LOCAL statement_timeout = '10s'; SET LOCAL lock_timeout = '5s'; "
                 f"SELECT control_plane.transition_model_provider_route_registration({', '.join(args)}) "
                 f"WHERE {postgres_guard(plan['postgres'])}; COMMIT;\n")
    if action == 'invalidate':
        pin = {key: None for key in PIN_FIELDS}
    expected = {**before, **pin, 'state': successor, 'version': before['version'] + 1}
    ack = None
    try:
        ack = execute(state, binding, statement)
    except (Rejected, OSError, subprocess.SubprocessError, ValueError):
        pass
    if action == 'invalidate':
        after, _ = read_request(state, binding, plan['requestRef'])
    else:
        after = request_for_plan(state, plan, plan_sha)
    require(after == expected, 'PROVIDER_PUBLICATION_TRANSITION_UNCONFIRMED')
    require(ack is None or ack == {key: expected[key] for key in ('ref', 'version', 'state', 'registrationSha256')},
            'PROVIDER_PUBLICATION_TRANSITION_RECEIPT_INVALID')
    return after
