-- Изолированная база. Версия 2 в карантине на момент публикации или более поздняя версия вне снимка.
INSERT INTO control_plane.artifact_revisions
    (ref,artifact_id,revision,file_name,media_type,size_bytes,digest,source,scan_state,object_receipt_ref,preview_state,created_by,created_at)
SELECT 'arv_'||replace(gen_random_uuid()::text,'-',''),head.id,old.revision+1,
       old.file_name,old.media_type,old.size_bytes,old.digest,old.source,$2,old.object_receipt_ref,'BLOCKED',head.created_by,
       CASE WHEN $2='QUARANTINED' THEN old.created_at ELSE clock_timestamp() END
FROM control_plane.artifact_heads head
JOIN control_plane.artifact_revisions old ON old.id=head.current_revision_id
WHERE head.ref=$1;
