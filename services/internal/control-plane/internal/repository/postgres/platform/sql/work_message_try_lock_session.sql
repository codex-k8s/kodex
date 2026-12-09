-- name: work_message_try_lock_session :one
SELECT pg_try_advisory_xact_lock(hashtextextended('platform.work.session:' || $1::text, 0));
