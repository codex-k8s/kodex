-- name: run_file_read_preview_catalog :one
SELECT EXISTS (
 SELECT 1
 FROM control_plane.runtime_file_catalog_entries entry
 JOIN control_plane.runtime_file_catalogs catalog ON catalog.id = entry.catalog_id
 JOIN control_plane.run_nodes node ON node.id = catalog.node_id
  AND node.run_id = catalog.run_id AND node.organization_id = catalog.organization_id
 JOIN control_plane.runs root ON root.id = node.root_run_id AND root.organization_id = node.organization_id
  AND root.project_id = catalog.project_id
 WHERE entry.ref = @entry_ref
  AND catalog.organization_id = @organization_id::uuid
  AND root.ref = @root_run_ref
  AND node.ref = @node_ref
  AND catalog.ref = @catalog_ref
  AND catalog.digest = @catalog_digest
  AND catalog.frozen
  AND entry.purpose = @purpose
  AND entry.purpose = ANY(catalog.purposes)
  AND entry.artifact_ref = @artifact_ref
  AND entry.artifact_revision = @file_revision
  AND entry.artifact_version = @file_version
  AND entry.artifact_digest = @source_digest
  AND entry.size_bytes = @size_bytes
  AND entry.entry_digest = control_plane.runtime_file_entry_digest(entry)
);
