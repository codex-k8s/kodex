-- name: work_message_lock_session :exec
SELECT pg_advisory_xact_lock(hashtextextended('platform.work.session:' || $1::text, 0));
