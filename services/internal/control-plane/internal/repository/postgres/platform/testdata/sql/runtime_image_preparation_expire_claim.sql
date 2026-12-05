UPDATE control_plane.runtime_image_preparations
SET claim_expires_at = clock_timestamp() - interval '1 second'
WHERE ref = $1 AND state = 'OPEN';
