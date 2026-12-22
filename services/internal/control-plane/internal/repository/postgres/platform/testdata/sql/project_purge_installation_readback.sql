-- Отпечаток полных исходных заявок и состояние квитанции до и после очистки.
SELECT md5(jsonb_build_array(to_jsonb(b),to_jsonb(a))::text),r.state
FROM control_plane.project_purge_receipts r
JOIN control_plane.installation_backup b USING (organization_id)
JOIN control_plane.installation_availability a USING (organization_id)
JOIN control_plane.installation_backup_owners o
  ON o.organization_id=b.organization_id AND o.binding_id=b.binding_id AND o.binding_id=a.binding_id
WHERE r.project_ref=$1 AND b.step='REQUESTED' AND a.step='REQUESTED';
