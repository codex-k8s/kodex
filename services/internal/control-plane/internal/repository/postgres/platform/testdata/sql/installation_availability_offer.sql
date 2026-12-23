-- name: installation_availability_offer :exec
INSERT INTO control_plane.installation_availability (organization_id, target_sha256, plan_sha256, intervals, offered_until)
SELECT organization_id, repeat('a',64), repeat('b',64), ARRAY[0,12,10,9,15], clock_timestamp()+interval '2 minutes'
FROM control_plane.owner_claim_contracts WHERE stable_key='installation-owner' AND state='CLAIMED';
