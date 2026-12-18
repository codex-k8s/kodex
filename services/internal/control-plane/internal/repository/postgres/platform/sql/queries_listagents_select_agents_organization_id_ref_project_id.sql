-- name: queries_listagents_select_agents_organization_id_ref_project_id :many
SELECT a.file_size_limit_mib, a.ref,p.ref,role.ref,role.name,COALESCE(a.system_key,''),a.name,a.purpose,a.role_description,a.avatar_url,
		COALESCE(avatar.ref,''),COALESCE(a.avatar_artifact_revision,0),a.state,a.enabled,a.version,
		a.runtime_key,r.name,config.provider,config.model,r.runtime_revision,a.capabilities,
		COALESCE((SELECT array_agg(ar.ref ORDER BY b.created_at) FROM control_plane.artifact_bindings b JOIN control_plane.artifact_history ar ON ar.id=b.artifact_id AND ar.revision_id=b.revision_id WHERE b.target_kind='KNOWLEDGE' AND b.target_ref=a.ref AND ar.scan_state IN ('CLEAN','NOT_SCANNED') AND ar.lifecycle_state='ACTIVE'),'{}'),
		a.created_at,a.updated_at,
		($3 IN ('OWNER','ADMINISTRATOR') OR EXISTS(SELECT 1 FROM control_plane.memberships m WHERE m.project_id=p.id AND m.subject_id=$4::uuid AND m.active AND 'MANAGE_AGENTS'=ANY(m.permissions))),
		($3 IN ('OWNER','ADMINISTRATOR') OR EXISTS(SELECT 1 FROM control_plane.memberships m WHERE m.project_id=p.id AND m.subject_id=$4::uuid AND m.active AND 'LAUNCH_RUNS'=ANY(m.permissions)))
		FROM control_plane.agents a LEFT JOIN control_plane.projects p ON p.id=a.project_id JOIN control_plane.role_definitions role ON role.id=a.role_definition_id JOIN control_plane.runtime_profiles r ON r.stable_key=a.runtime_key JOIN control_plane.agent_runtime_config_versions config ON config.id=a.current_runtime_config_id LEFT JOIN control_plane.artifact_history avatar ON avatar.id=a.avatar_artifact_id AND avatar.revision=a.avatar_artifact_revision
		WHERE a.organization_id=$1::uuid AND a.system_key IS NULL AND ($2='' OR p.ref=$2) AND a.state<>'ARCHIVED'
		AND ($5='' OR a.name ILIKE '%'||$5||'%' OR a.purpose ILIKE '%'||$5||'%' OR p.name ILIKE '%'||$5||'%') AND ($6='' OR a.state=$6)
		AND ($8='' OR a.ref > $8)
		AND ($9='' OR a.project_id = NULLIF($9,'')::uuid)
		AND control_plane.catalog_resource_visible(a.organization_id, $4::uuid, 'agent.view', 'AGENT',
		    a.id, a.project_id, a.created_by, jsonb_build_object('PROJECT',a.project_id::text), statement_timestamp())
		ORDER BY a.ref LIMIT $7
