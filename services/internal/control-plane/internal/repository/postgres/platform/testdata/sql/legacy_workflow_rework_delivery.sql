-- name: legacy_workflow_rework_delivery :one
SELECT count(*)=1
FROM control_plane.runs root
JOIN control_plane.runs child ON child.root_run_id=root.id AND child.organization_id=root.organization_id
    AND child.project_id=root.project_id AND child.ref=@child_ref AND child.state='SUCCEEDED'
JOIN control_plane.run_nodes node ON node.run_id=child.id AND node.organization_id=root.organization_id
    AND node.ref=@node_ref AND node.attempt=@attempt AND node.state='SUCCEEDED'
JOIN control_plane.runtime_revisions revision ON revision.run_id=child.id AND revision.node_id=node.id
    AND revision.organization_id=root.organization_id AND revision.ref=@revision_ref
    AND revision.attempt=node.attempt AND revision.generation=@generation
JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id AND lease.ref=@lease_ref
    AND lease.generation=revision.generation AND lease.state='COMPLETED'
JOIN control_plane.run_edges edge ON edge.root_run_id=root.id AND edge.source_node_id=node.id
    AND edge.organization_id=root.organization_id AND edge.type='CALLBACK_TO'
JOIN control_plane.callback_receipts receipt ON receipt.child_run_id=child.id AND receipt.callback_edge_id=edge.id
    AND receipt.delivered_at IS NOT NULL AND receipt.result_snapshot->>'childRunRef'=child.ref
    AND receipt.result_snapshot->>'nodeRef'=node.ref
JOIN control_plane.artifacts artifact ON artifact.run_id=child.id AND artifact.node_id=node.id
    AND artifact.organization_id=root.organization_id AND artifact.ref=@artifact_ref
CROSS JOIN LATERAL jsonb_array_elements(receipt.result_snapshot->'artifacts') pin(value)
WHERE root.ref=@root_ref AND pin.value->>'ref'=artifact.ref AND pin.value->>'digest'=artifact.digest
    AND pin.value->'revision'=to_jsonb(artifact.revision) AND pin.value->>'runtimeRevisionRef'=revision.ref
    AND pin.value->'attempt'=to_jsonb(revision.attempt) AND pin.value->'generation'=to_jsonb(revision.generation);
