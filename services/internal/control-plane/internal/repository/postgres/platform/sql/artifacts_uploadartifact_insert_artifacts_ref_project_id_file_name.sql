-- name: artifacts_uploadartifact_insert_artifacts_ref_project_id_file_name :one
INSERT INTO control_plane.artifacts(ref,organization_id,project_id,run_id,file_name,media_type,size_bytes,digest,source,scan_state,object_receipt_ref,preview_state,revision,created_by)
SELECT $1,$2::uuid,NULLIF($3,'')::uuid,NULLIF($4,'')::uuid,$5,$6,$7,$8,'CONTROL_CENTER',$9,$10,$11,COALESCE(MAX(previous.revision),0)+1,$12::uuid
FROM control_plane.artifacts previous
WHERE previous.organization_id=$2::uuid
  AND previous.project_id IS NOT DISTINCT FROM NULLIF($3,'')::uuid
  AND previous.file_name=$5
  AND previous.created_by=$12::uuid
  AND previous.run_id IS NOT DISTINCT FROM NULLIF($4,'')::uuid
  AND previous.source='CONTROL_CENTER'
  AND COALESCE((
      SELECT COALESCE(f.path,'/projects/'||p.ref||'/files')
      FROM control_plane.project_file_locations l
      JOIN control_plane.projects p ON p.id=previous.project_id AND p.organization_id=previous.organization_id
      LEFT JOIN control_plane.project_file_folders f ON f.project_id=p.id AND f.id=l.folder_id
      WHERE l.artifact_id=previous.id
  ),(SELECT folder_path FROM control_plane.vfs_knowledge_files v WHERE v.artifact_id=previous.id),'')=$13
RETURNING ref,file_name,media_type,size_bytes,digest,scan_state,preview_state,revision,version,created_at,current_revision_ref
