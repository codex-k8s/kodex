-- name: project_file_folder_create :one
WITH created AS (
  INSERT INTO control_plane.project_file_folders(project_id,parent_path,name,created_by,request_digest)
  VALUES (@project_id::uuid,@parent_path,@name,@actor_id::uuid,sha256(convert_to(@request_key,'UTF8')))
  ON CONFLICT DO NOTHING RETURNING id,path
), audit AS (
  INSERT INTO control_plane.audit_events(ref,organization_id,project_id,actor_id,action,resource_kind,resource_ref,outcome,safe_summary,correlation_ref)
  SELECT @audit_ref,@organization_id::uuid,@project_id::uuid,@actor_id::uuid,'artifact.folder.create','PROJECT',@project_ref,'SUCCEEDED','i18n:PROJECT_FOLDER_CREATED',@correlation
  FROM created
)
SELECT path FROM created
UNION ALL
SELECT path FROM control_plane.project_file_folders
WHERE project_id=@project_id::uuid AND created_by=@actor_id::uuid
  AND request_digest=sha256(convert_to(@request_key,'UTF8')) AND parent_path=@parent_path AND name=@name;
