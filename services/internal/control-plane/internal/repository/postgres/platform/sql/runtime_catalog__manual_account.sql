-- name: runtime_catalog__manual_account :one
SELECT account.id::text
FROM control_plane.provider_accounts account
JOIN control_plane.runtime_profiles profile ON profile.stable_key=$4 AND profile.provider=$3 AND profile.enabled
WHERE account.organization_id=$1::uuid AND account.ref=$2 AND account.definition_key=$3
  AND account.enabled AND account.state='AUTHORIZED' AND account.current_credential_revision_id IS NOT NULL
  AND account.personal_owner_subject_id IS NULL
FOR SHARE OF account, profile;
