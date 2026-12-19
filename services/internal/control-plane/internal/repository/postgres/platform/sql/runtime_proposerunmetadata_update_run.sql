-- name: runtime_proposerunmetadata_update_run :exec
UPDATE control_plane.runs
SET title=CASE WHEN title_source='USER_EDITED' OR $2='' THEN title ELSE $2 END,
    title_source=CASE WHEN title_source='USER_EDITED' OR $2='' THEN title_source ELSE 'AGENT_PROPOSED' END,
    presentation_metadata=jsonb_set(presentation_metadata,'{activitySummary}',to_jsonb($3::text)),version=version+1,updated_at=clock_timestamp()
WHERE id=$1::uuid
