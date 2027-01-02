-- name: automation_launch_limits :one
WITH RECURSIVE selected AS (
 SELECT a.target_type,a.target_ref,e.rule_id,e.chain_id,e.source_run_id,e.depth
 FROM control_plane.automation_actions a JOIN control_plane.automation_events e ON e.id=a.event_id
 WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND a.id=$3::uuid
), lineage(run_id,depth) AS (
 SELECT source_run_id,depth FROM selected
 UNION ALL
 SELECT e.source_run_id,e.depth FROM lineage l
 JOIN control_plane.automation_actions a ON a.run_id=l.run_id
 JOIN control_plane.automation_events e ON e.id=a.event_id
 JOIN selected s ON s.chain_id=e.chain_id
 WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND e.depth=l.depth-1
)
SELECT CASE
 WHEN EXISTS (SELECT 1 FROM lineage l JOIN control_plane.runs u ON u.id=l.run_id
    JOIN selected s ON u.target_type=s.target_type AND u.target_ref=s.target_ref
    WHERE u.organization_id=$1::uuid AND u.project_id=$2::uuid) THEN 'CYCLE_DETECTED'
 WHEN NOT EXISTS (SELECT 1 FROM lineage WHERE depth=0) THEN 'SOURCE_CHANGED'
 WHEN (SELECT count(*) FROM control_plane.automation_events e
    JOIN control_plane.automation_actions a ON a.event_id=e.id
    WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid AND e.chain_id=s.chain_id
     AND a.run_id IS NOT NULL)>=64 THEN 'DESCENDANT_LIMIT'
 WHEN (SELECT count(*) FROM control_plane.automation_actions a
    JOIN control_plane.automation_events e ON e.id=a.event_id
    WHERE e.rule_id=s.rule_id AND a.state='STARTED') >= $4::integer THEN 'CONCURRENCY_LIMIT'
 WHEN (SELECT count(*) FROM control_plane.automation_actions a
    JOIN control_plane.automation_events e ON e.id=a.event_id
    JOIN control_plane.automation_attempts t ON t.action_id=a.id AND t.generation=a.generation
    WHERE e.rule_id=s.rule_id AND a.run_id IS NOT NULL AND t.started_at>statement_timestamp()-interval '1 minute')>=60 THEN 'RATE_LIMIT'
 ELSE '' END FROM selected s
