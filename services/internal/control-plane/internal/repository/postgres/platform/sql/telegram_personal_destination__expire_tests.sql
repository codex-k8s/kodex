-- name: telegram_personal_destination__expire_tests :exec
WITH stale AS (
 SELECT test.id,connection.id AS connection_id,connection.version
 FROM control_plane.integration_connection_tests test
 JOIN control_plane.integration_connections connection ON connection.id=test.connection_id
  AND connection.organization_id=test.organization_id AND connection.personal_telegram
 WHERE test.organization_id=@organization_id::uuid AND test.state IN ('DUE','CLAIMED')
  AND (test.created_at<=clock_timestamp()-INTERVAL '2 minutes'
   OR NOT control_plane.telegram_personal_destination_current(connection.id))
 ORDER BY test.created_at
 LIMIT 16
 FOR UPDATE OF test,connection SKIP LOCKED
), cancelled AS (
 UPDATE control_plane.integration_connection_tests test
 SET state='CANCELLED',lease_ref=NULL,fence_digest=NULL,lease_expires_at=NULL,workload_instance=NULL,
  completed_at=clock_timestamp(),updated_at=clock_timestamp(),version=test.version+1
 FROM stale WHERE test.id=stale.id
 RETURNING stale.connection_id,stale.version,test.input_snapshot
)
UPDATE control_plane.integration_connections connection
SET state='DEGRADED',last_test_summary='i18n:INTEGRATION_UNAVAILABLE',last_tested_at=clock_timestamp(),
 version=connection.version+1,updated_at=clock_timestamp()
FROM cancelled WHERE connection.id=cancelled.connection_id AND connection.version=cancelled.version
 AND connection.version::text=cancelled.input_snapshot->>'connectionVersion' AND connection.state='TESTING';
