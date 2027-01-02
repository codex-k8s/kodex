#!/usr/bin/env bash
# Проверяем сам запрос перед обновлением на двух поколениях схемы в изолированной базе.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
image='docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7'
container=$(docker run --network none --rm -d --memory 256m --cpus=1 --tmpfs /var/lib/postgresql:rw,size=128m \
    -e POSTGRES_HOST_AUTH_METHOD=trust "$image")
trap 'docker stop --time 2 "$container" >/dev/null' EXIT
for _ in {1..30}; do
    if docker exec "$container" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then break; fi
    sleep 1
done
{
cat <<'SQL'
CREATE SCHEMA control_plane;
CREATE TABLE control_plane.runs(id int, organization_id int, parent_run_id int, state text);
CREATE TABLE control_plane.run_nodes(id int, organization_id int, run_id int, state text);
CREATE TABLE control_plane.integration_invocations(
 state text, generation int, operation text, capability_key text, claimed_recovery_read_only boolean,
 run_id int, organization_id int, node_id int, claimed_workload text, effect_receipt_id int,
 lease_ref text,effect_fence_digest text,lease_expires_at timestamptz,workload_instance text);
ALTER TABLE control_plane.runs ADD COLUMN root_run_id int;
ALTER TABLE control_plane.run_nodes ADD COLUMN root_run_id int;
CREATE TABLE control_plane.integration_connections(id int, organization_id int, definition_key text);
INSERT INTO control_plane.integration_connections VALUES(13,1,'ssh-managed');
ALTER TABLE control_plane.integration_invocations
 ADD COLUMN connection_id int, ADD COLUMN risk text, ADD COLUMN approval_policy text,
 ADD COLUMN resource_kind text, ADD COLUMN safe_error_code text, ADD COLUMN updated_at timestamptz,
 ADD COLUMN claimed_lease_ref text, ADD COLUMN claimed_fence_digest text;
INSERT INTO control_plane.runs VALUES (7,1,NULL,'CANCELLED',7);
INSERT INTO control_plane.run_nodes VALUES (9,1,7,'SUCCEEDED',7);
INSERT INTO control_plane.integration_invocations VALUES
 ('UNKNOWN_OUTCOME',4,'jira.issue.description.update','jira.issue.description.update',
  true,7,1,9,'integration-gateway',NULL,NULL,NULL,NULL,NULL);
SQL
# Удалять запятую-разделитель нужно только после последней скобки.
query=$(sed -n "/^ 'activeIntegrationInvocations',/,/^ 'activeIntegrationConnectionTests',/p" tools/release/portable-component-migration-drain.sql | sed '$d' | sed '$s/,$//')
test -n "$query"
for profile in prior current; do
    if [[ $profile == current ]]; then
        echo 'ALTER TABLE control_plane.integration_invocations ADD COLUMN application_state text;'
    fi
    printf "CREATE VIEW check_drain AS SELECT (jsonb_build_object(%s)->>'activeIntegrationInvocations')::int AS active;\n" "$query"
    cat <<'SQL'
DO $$
BEGIN
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 0 THEN RAISE EXCEPTION 'exhausted reconciliation'; END IF;
 UPDATE control_plane.integration_invocations SET generation=3;
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'recoverable'; END IF;
 UPDATE control_plane.integration_invocations SET generation=4,lease_ref='held';
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'lease'; END IF;
 UPDATE control_plane.integration_invocations SET lease_ref=NULL, claimed_recovery_read_only=false;
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'writer'; END IF;
 UPDATE control_plane.integration_invocations SET claimed_recovery_read_only=true;
 UPDATE control_plane.runs SET state='WAITING_HUMAN';
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'open'; END IF;
 UPDATE control_plane.runs SET state='CANCELLED';
 UPDATE control_plane.run_nodes SET organization_id=2;
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'other tenant'; END IF;
 UPDATE control_plane.run_nodes SET organization_id=1;
 UPDATE control_plane.integration_invocations SET operation='ssh.compose.deploy',capability_key='ssh.compose.deploy';
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'other effect'; END IF;
 UPDATE control_plane.integration_invocations SET operation='jira.issue.description.update',capability_key='jira.issue.description.update';
END $$;
-- Проверяем все операции чтения. Каждое отклонение проверяем с исходного снимка.
DO $$
DECLARE op text; change_sql text;
BEGIN
 UPDATE control_plane.integration_invocations SET generation=1, claimed_recovery_read_only=false,
   connection_id=13, risk='READ', approval_policy='NONE', resource_kind='SSH_TARGET',
   safe_error_code='INTEGRATION_OUTCOME_UNKNOWN', updated_at=now()-interval '31 seconds',
   claimed_lease_ref='prior', claimed_fence_digest=repeat('a',64);
 FOREACH op IN ARRAY ARRAY['ssh.target.inspect','ssh.system.read','ssh.process.list',
   'ssh.file.list','ssh.file.stat','ssh.file.read','ssh.service.read','ssh.receipt.read','ssh.journal.read'] LOOP
   UPDATE control_plane.integration_invocations SET operation=op,capability_key=op;
   IF (SELECT active FROM check_drain) IS DISTINCT FROM 0 THEN RAISE EXCEPTION 'inactive read %',op; END IF;
 END LOOP;
 FOREACH change_sql IN ARRAY ARRAY[
   'integration_invocations SET state=''RUNNING''',
   'integration_invocations SET operation=''ssh.file.delete'',capability_key=''ssh.file.delete''',
   'integration_invocations SET operation=''ssh.execute'',capability_key=''ssh.execute''',
   'integration_invocations SET capability_key=''ssh.file.list''',
   'integration_invocations SET risk=''WRITE''',
   'integration_invocations SET resource_kind=''OTHER''',
   'integration_invocations SET approval_policy=''HUMAN_EACH_EFFECT''',
   'integration_invocations SET updated_at=now()',
   'integration_invocations SET generation=2',
   'integration_invocations SET claimed_recovery_read_only=true',
   'integration_invocations SET claimed_workload=''other''',
   'integration_invocations SET claimed_lease_ref=NULL',
   'integration_invocations SET claimed_fence_digest=''invalid''',
   'integration_invocations SET safe_error_code=NULL',
   'integration_invocations SET lease_ref=''active''',
   'integration_invocations SET lease_expires_at=now()',
   'integration_invocations SET effect_fence_digest=''active''',
   'integration_invocations SET effect_receipt_id=8',
   'integration_invocations SET workload_instance=''active''',
   'integration_connections SET organization_id=2',
   'integration_connections SET definition_key=''ssh-execute''',
   'runs SET root_run_id=3','runs SET state=''RUNNING''',
   'run_nodes SET state=''WAITING_HUMAN''','run_nodes SET root_run_id=3'
 ] LOOP
   BEGIN
     EXECUTE 'UPDATE control_plane.' || change_sql;
     IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'missed %',change_sql; END IF;
     RAISE EXCEPTION SQLSTATE 'Z0001';
   EXCEPTION WHEN SQLSTATE 'Z0001' THEN NULL;
   END;
 END LOOP;
 UPDATE control_plane.integration_invocations SET generation=4,claimed_recovery_read_only=true,
   operation='jira.issue.description.update',capability_key='jira.issue.description.update';
END $$;
SQL
    if [[ $profile == current ]]; then
        cat <<'SQL'
UPDATE control_plane.integration_invocations SET state='SUCCEEDED',operation='application.build';
DO $$
DECLARE stage text;
BEGIN
 FOREACH stage IN ARRAY ARRAY['BUILD_PENDING','BUILDING','ADMISSION_PENDING','ADMITTING','PROMOTION_PENDING','PROMOTING','AUTHORIZED'] LOOP
    UPDATE control_plane.integration_invocations SET application_state=stage;
    IF (SELECT active FROM check_drain) IS DISTINCT FROM 1 THEN RAISE EXCEPTION 'release %',stage; END IF;
 END LOOP;
 UPDATE control_plane.integration_invocations SET application_state='READY';
 IF (SELECT active FROM check_drain) IS DISTINCT FROM 0 THEN RAISE EXCEPTION 'completed'; END IF;
END $$;
SQL
    fi
    echo 'DROP VIEW check_drain;'
done
} | timeout 30 docker exec -i "$container" psql -X -U postgres -q -v ON_ERROR_STOP=1
# Читаем блок в той же транзакции только для чтения, что используется при обновлении.
read_drain() {
    timeout 15 docker exec -i "$container" psql -X -U postgres -q -v ON_ERROR_STOP=1
}
check_delivery() {
    {
        sed -n '1,/^\$delivery\$;$/p' tools/release/portable-component-migration-drain.sql
        echo 'ROLLBACK;'
    } | read_drain
}
echo 'CREATE TABLE public.goose_db_version(version_id bigint,is_applied boolean);
      INSERT INTO public.goose_db_version VALUES (20261230000900,true);' | read_drain
check_delivery
echo 'INSERT INTO public.goose_db_version VALUES (20261230001000,true);' | read_drain
if check_delivery 2>/dev/null; then exit 1; fi
echo "CREATE TABLE control_plane.automation_actions(state text);
      INSERT INTO control_plane.automation_actions VALUES ('QUEUED'),('UNKNOWN'),('RETRY_WAIT');" | read_drain
check_delivery
for state in CLAIMED SENDING; do
    echo "INSERT INTO control_plane.automation_actions VALUES ('$state');" | read_drain
    if output=$(check_delivery 2>&1) || [[ $output != *'Automation delivery in progress'* ]]; then exit 1; fi
    echo "UPDATE control_plane.automation_actions SET state='SUCCEEDED' WHERE state='$state';" | read_drain
    check_delivery
done
echo 'PostgreSQL drain checks passed'
