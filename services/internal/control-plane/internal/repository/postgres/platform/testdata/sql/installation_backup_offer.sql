-- name: installation_backup_offer :exec
INSERT INTO control_plane.installation_backup (organization_id,target_sha256,offered_until)
SELECT organization_id, repeat('a',64), clock_timestamp()+interval '2 minutes'
FROM control_plane.owner_claim_contracts WHERE stable_key='installation-owner' AND state='CLAIMED';
