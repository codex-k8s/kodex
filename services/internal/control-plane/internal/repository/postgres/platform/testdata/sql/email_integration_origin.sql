UPDATE control_plane.runs SET source = 'INTEGRATION'
WHERE ref = $1 AND source = 'CONTROL_CENTER' AND root_run_id = id;
