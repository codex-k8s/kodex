-- name: automation_files__sibling :exec
-- Незавершённое уведомление и начатая запись другого шага. Внешние вызовы отсутствуют.
WITH sibling AS (
 SELECT g.organization_id,g.project_id,g.root_run_id,g.node_id,g.ref,c.id AS connection_id,
        c.version,c.credential_revision_id,c.definition_version,c.definition_digest,
        r.initiated_by,r.target_ref,r.target_type
 FROM control_plane.owner_gates g
 JOIN control_plane.runs r ON r.id=g.root_run_id
 JOIN control_plane.integration_connections c ON c.organization_id=g.organization_id AND c.ref=$2
 WHERE g.ref=$1 AND g.state='OPEN'
), subscription AS (
 INSERT INTO control_plane.mattermost_notification_subscriptions
 (ref,organization_id,project_id,approved_by,connection_id,connection_version,credential_revision_id,
 event_types,scope_digest,enabled)
 SELECT 'mms_sibling',organization_id,project_id,initiated_by,connection_id,version,credential_revision_id,
 ARRAY['HUMAN_GATE'],repeat('a',64),true FROM sibling
 RETURNING id
), delivery AS (
 INSERT INTO control_plane.interaction_deliveries
 (ref,organization_id,project_id,connection_id,root_run_id,capability_key,message_key,template_data,
 state,attempt,generation,lease_ref,fence_digest,workload_instance,lease_expires_at,
 mattermost_subscription_id,mattermost_subscription_version,mattermost_source_key,
 mattermost_event_type,mattermost_snapshot,mattermost_input_digest,mattermost_expires_at,
 mattermost_effect_started_at,mattermost_effect_target)
 SELECT 'int_sibling',organization_id,project_id,connection_id,root_run_id,
 'mattermost.subscription_notifications','MATTERMOST_SUBSCRIPTION_NOTIFICATION','{}',
 'CLAIMED',1,1,'lease_sibling',repeat('b',64),'worker',now()+interval '1 minute',
 subscription.id,1,'gate-'||ref,'HUMAN_GATE',jsonb_build_object('gateRef',ref),
 repeat('c',64),now()+interval '1 hour',CASE WHEN $3::boolean THEN now() END,
 CASE WHEN $3 THEN '{}'::jsonb END
 FROM sibling,subscription
), permission AS (
 INSERT INTO control_plane.integration_grants
 (ref,organization_id,connection_id,capability_key,target_kind,target_ref,created_by,risk,
 resource_kind,definition_version,definition_digest)
 SELECT 'grant_sibling',organization_id,connection_id,'mattermost.notifications',target_type,
 target_ref,initiated_by,'WRITE','MATTERMOST_CHANNEL',definition_version,definition_digest FROM sibling
 RETURNING *
)
INSERT INTO control_plane.integration_invocations
(ref,organization_id,run_id,node_id,connection_id,grant_id,capability_key,operation,idempotency_key,
 intent_digest,input_digest,bounded_input,state,definition_version,definition_digest,risk,approval_policy,
 resource_kind,resource_scope,resource_scope_digest,effect_key,grant_version,approval_scope_paths,
 generation,lease_ref,effect_fence_digest,workload_instance,lease_expires_at)
SELECT 'inv_sibling',s.organization_id,s.root_run_id,s.node_id,s.connection_id,p.id,p.capability_key,
 p.capability_key,'sibling-effect',repeat('a',64),repeat('b',64),'{}','RUNNING',p.definition_version,
 p.definition_digest,p.risk,'HUMAN_EACH_EFFECT',p.resource_kind,p.resource_scope,p.resource_scope_digest,
 'eff_sibling',p.version,'{}',1,'lease_write',repeat('d',64),'worker',now()+interval '1 minute'
FROM sibling s,permission p;
