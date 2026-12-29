"""Проверка одной заявки в процессе установщика без передачи полномочий установки браузеру."""

from pathlib import Path
import subprocess
import tempfile

import jsonschema
import yaml

from deployment_profile import Rejected, require
import model_provider_tls_proof as tls
import provider_catalog_request as requests
import provider_catalog_rollout as rollout
from portable_wizard import private_directory, read_file, Rejected as FileRejected


def claim(state, binding):
    """Фиксирует проверяемую версию. Просроченная попытка теряет право записать результат."""
    sql = f"""
BEGIN;
SET LOCAL statement_timeout = '5s';
WITH pending AS (
  SELECT r.id, r.ref, r.version, r.registration_sha256, v.plan_sha256 AS previous
    FROM control_plane.model_provider_route_registrations r
    JOIN control_plane.owner_claim_contracts c ON c.organization_id=r.organization_id
         AND c.stable_key='installation-owner' AND c.state='CLAIMED'
    LEFT JOIN control_plane.provider_route_reviews v ON v.request_id=r.id
   WHERE {requests.postgres_guard(binding)} AND r.state='SUBMITTED'
     AND (v.request_id IS NULL OR v.expires_at <= clock_timestamp())
   ORDER BY v.expires_at NULLS FIRST, r.submitted_at, r.ref
   LIMIT 1 FOR UPDATE OF r SKIP LOCKED
), acquired AS (
  INSERT INTO control_plane.provider_route_reviews AS lease
    (request_id,request_version,registration_sha256,step,expires_at)
  SELECT id, version, registration_sha256, 'CHECKING',clock_timestamp()+interval '10 minutes' FROM pending
  ON CONFLICT(request_id) DO UPDATE SET step='CHECKING', expires_at=excluded.expires_at,
    addresses='{{}}', problem='', replay=false, plan_sha256=NULL, catalog_sha256=NULL, cluster_uid=NULL, namespace_uid=NULL
    WHERE lease.expires_at<=clock_timestamp() AND lease.request_version=excluded.request_version
          AND lease.registration_sha256=excluded.registration_sha256
  RETURNING request_id,expires_at
)
SELECT COALESCE((SELECT jsonb_build_object('ref',p.ref,'version',p.version,
    'registrationSha256',p.registration_sha256,'lease',a.expires_at,'previous',p.previous)
    FROM pending p JOIN acquired a ON a.request_id=p.id),'{{}}'::jsonb);
COMMIT;
"""
    value = requests.execute(state, binding, sql)
    if value:
        require(set(value) == {'ref', 'version', 'registrationSha256', 'lease', 'previous'}
                and (value['previous'] is None or requests.HEX_SHA.fullmatch(value['previous']))
                and requests.REQUEST_REF.fullmatch(value['ref']) and requests.HEX_SHA.fullmatch(value['registrationSha256'])
                and type(value['version']) is int and value['version'] > 0 and isinstance(value['lease'], str),
                'PROVIDER_REVIEW_CLAIM_INVALID')
    return value


def finish(state, binding, item, *, plan=None, sha=None, addresses=None, problem=None):
    """Пишет свидетельство только пока действуют захват и полномочия установки, не изменяя решение."""
    text = requests.sql_text
    if problem:
        require(problem in PROBLEMS, 'PROVIDER_REVIEW_UNKNOWN_FAILURE')
        fields = f"step='CHECK_FAILED',problem={text(problem)},expires_at=clock_timestamp()+interval '5 minutes'"
    else:
        require(plan['requestRef'] == item['ref'] and plan['requestVersion'] == item['version']
                and plan['registrationSha256'] == item['registrationSha256'] and plan['postgres'] == binding
                and 0 < len(addresses) <= tls.MAXIMUM_PINS and rollout.digest(rollout.compact(plan)) == sha,
                'PROVIDER_REVIEW_BINDING_MISMATCH')
        pins = requests.pins(plan, sha)
        fields = f"""step='VERIFIED',problem='',expires_at=clock_timestamp()+interval '15 minutes',
          replay={'true' if plan.get('replay') else 'false'},
          addresses=ARRAY[{','.join(map(text, addresses))}],plan_sha256={text(sha)},
          catalog_sha256={text(pins['catalogSha256'])},cluster_uid={text(pins['clusterUID'])}::uuid,
          namespace_uid={text(pins['namespaceUID'])}::uuid"""
    sql = f"""
BEGIN;
SET LOCAL statement_timeout = '5s';
WITH pending AS (
  SELECT r.id FROM control_plane.model_provider_route_registrations r
  JOIN control_plane.owner_claim_contracts c ON c.organization_id=r.organization_id
       AND c.stable_key='installation-owner' AND c.state='CLAIMED'
  WHERE {requests.postgres_guard(binding)} AND r.state='SUBMITTED' AND r.ref={text(item['ref'])}
    AND r.version={item['version']} AND r.registration_sha256={text(item['registrationSha256'])}
  FOR UPDATE OF r
), changed AS (
  UPDATE control_plane.provider_route_reviews v SET {fields} FROM pending
   WHERE v.request_id=pending.id AND v.request_version={item['version']} AND v.step='CHECKING'
     AND v.registration_sha256={text(item['registrationSha256'])}
     AND v.expires_at={text(item['lease'])}::timestamptz AND v.expires_at>clock_timestamp()
  RETURNING step
)
SELECT jsonb_build_object('step',coalesce((SELECT step FROM changed),'SUPERSEDED'));
COMMIT;
"""
    return requests.execute(state, binding, sql)


PROBLEMS = ('DNS_FAILED', 'ADDRESS_DENIED', 'TLS_FAILED', 'CATALOG_CONFLICT', 'TARGET_CHANGED', 'COMPONENT_UNAVAILABLE')


def failure(error):
    """Разрешает только известные причины без текста исключения, имён хостов и внутренней диагностики."""
    if not isinstance(error, Rejected):
        return 'COMPONENT_UNAVAILABLE'
    code = str(error)
    if code == 'PROVIDER_DNS_NON_PUBLIC':
        return 'ADDRESS_DENIED'
    if code == 'PROVIDER_DNS_FAILED':
        return 'DNS_FAILED'
    if code in ('PROVIDER_TLS_PROOF_HANDSHAKE_FAILED', 'PROVIDER_TLS_PROOF_CERTIFICATE_REQUIRED',
                'PROVIDER_TLS_PROOF_DEADLINE_EXCEEDED'):
        return 'TLS_FAILED'
    if code == 'PROVIDER_TLS_PROOF_CANDIDATE_REJECTED':
        return 'CATALOG_CONFLICT'
    if code.endswith(('_DRIFT', '_CHANGED')):
        return 'TARGET_CHANGED'
    return 'COMPONENT_UNAVAILABLE'


def prepare(state, source, directory, binding, item):
    """Сохраняет неизменяемый план по его отпечатку до выдачи разрешения на подтверждение."""
    with tempfile.TemporaryDirectory(dir=directory) as work:
        request, proof, output = (Path(work) / name for name in ('request.json', 'tls.json', 'plan.json'))
        ref = item['ref']
        stored = rollout.export_request(state, ref, request)
        require(stored == {key: item[key] for key in ('ref', 'version', 'registrationSha256')} | {'state': 'SUBMITTED'},
                'PROVIDER_REVIEW_REQUEST_DRIFT')
        tls.create_proof(state, source, ref, request, None, proof)
        attempt = rollout.digest(item['lease'].encode())
        receipt = rollout.create_plan(state, source, request, proof, output, ref, review_attempt=attempt)
        sha = receipt['planSha256']
        plan = rollout.load_plan(output, sha, state)
        require(plan['postgres'] == binding and plan['reviewAttemptSha256'] == attempt, 'PROVIDER_REVIEW_DATABASE_DRIFT')
        pins, proof_sha = rollout.operator_proof(proof, rollout.target(state), source,
                                                plan['priorCatalog']['sha256'], item['registrationSha256'],
                                                local=rollout.exact_json(request.read_bytes())['base_url'].startswith('http://'))
        require(proof_sha == plan['operatorTLSProofSha256'], 'PROVIDER_REVIEW_PROOF_DRIFT')
        saved = directory / (sha + '.json')
        raw = rollout.compact(plan)
        if not saved.exists():
            rollout.write_durable(saved, raw)
        require(read_file(saved, len(raw), private=True) == raw, 'PROVIDER_REVIEW_PLAN_DRIFT')
        return dict(plan=plan, sha=sha, addresses=pins)


def check_next(state, source, directory):
    """Безопасный одинарный цикл. После неопределённой записи ответ восстанавливается чтением базы."""
    rollout.source_identity(source)
    require(directory.is_absolute() and directory.resolve() == directory and tls.CONTEXT_NAME.fullmatch(state.context),
            'PROVIDER_REVIEW_TARGET_REQUIRED')
    try:
        private_directory(directory)
    except FileRejected:
        raise Rejected('PRIVATE_STATE_DIRECTORY_REQUIRED') from None
    with rollout.state_lock(directory):
        binding = rollout.postgres_binding(state)
        item = claim(state, binding)
        if not item:
            return {'step': 'IDLE'}
        # Забрать можно только SUBMITTED. Сохранённый старый план к этому моменту уже истёк.
        previous = item.get('previous')
        if previous:
            old = directory / (previous + '.json')
            if old.exists() and rollout.digest(read_file(old, 1 << 20, private=True)) == previous:
                old.unlink()
        try:
            result = prepare(state, source, directory, binding, item)
        except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.SubprocessError,
                FileRejected, jsonschema.ValidationError, yaml.YAMLError) as exc:
            result = {'problem': failure(exc)}
        return finish(state, binding, item, **result)
