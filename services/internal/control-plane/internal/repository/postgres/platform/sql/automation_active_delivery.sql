-- name: automation_active_delivery :one
SELECT EXISTS(
 SELECT 1 FROM control_plane.automation_actions a
 JOIN control_plane.automation_events e ON e.id=a.event_id
 JOIN control_plane.automation_rules r ON r.id=e.rule_id
 LEFT JOIN control_plane.automation_receivers c ON c.id=a.receiver_id
 WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid
   AND (r.ref=$3 OR c.ref=$4) AND a.state='SENDING')
