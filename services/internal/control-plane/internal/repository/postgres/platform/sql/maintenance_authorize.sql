-- name: maintenance_authorize :one
SELECT EXISTS (
    SELECT 1
    FROM control_plane.owner_claim_contracts contract
    JOIN control_plane.subjects actor ON actor.organization_id=contract.organization_id
    WHERE contract.stable_key='installation-owner'
      AND contract.state='CLAIMED'
      AND contract.organization_id=$1::uuid
      AND actor.id=$2::uuid AND actor.kind='USER' AND actor.active
);
