-- name: mattermost_subscription_lock :exec
SELECT pg_advisory_xact_lock(hashtextextended($1, 2513));
