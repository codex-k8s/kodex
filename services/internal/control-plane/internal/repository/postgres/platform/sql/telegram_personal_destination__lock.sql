-- name: telegram_personal_destination__lock :exec
SELECT pg_advisory_xact_lock(hashtextextended(
 'telegram-personal-destination/' || @organization_id::text || '/' || @project_id::text || '/' || @subject_id::text,0));
