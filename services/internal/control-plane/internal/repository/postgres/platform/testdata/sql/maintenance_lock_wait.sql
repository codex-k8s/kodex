SELECT EXISTS (
    SELECT 1
    FROM pg_stat_activity
    WHERE datname=current_database() AND wait_event_type='Lock' AND query=$1
);
