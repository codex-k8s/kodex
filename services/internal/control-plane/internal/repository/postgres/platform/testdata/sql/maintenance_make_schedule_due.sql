UPDATE control_plane.schedules
SET next_run_at=next_run_at-interval '7 days'
WHERE ref=$1;
