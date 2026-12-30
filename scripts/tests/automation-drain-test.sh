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
INSERT INTO control_plane.runs VALUES (7,1,NULL,'CANCELLED');
INSERT INTO control_plane.run_nodes VALUES (9,1,7,'SUCCEEDED');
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
