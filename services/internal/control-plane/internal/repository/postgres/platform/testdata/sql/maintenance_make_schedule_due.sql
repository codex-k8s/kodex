UPDATE control_plane.schedules
SET next_run_at=clock_timestamp()-interval '1 minute'
WHERE ref=$1;
