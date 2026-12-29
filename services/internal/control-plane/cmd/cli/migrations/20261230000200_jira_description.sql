-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Сохраняем существующие профили и добавляем только проверку изменения описания.
-- +goose StatementBegin
DO $jira$
DECLARE
  guard text;
  previous text;
  profile constant text := 'integration_personal_invocati_resource_permission_profile_check';
  denied constant text := $d$'jira.issue.create','jira.issue.comment.write','jira.issue.transition.apply',$d$;
  allowed constant text := $a$OR (NEW.resource_permission_profile='JIRA_SERVER_COMMENT_WRITE_V1' AND invocation.capability_key='jira.issue.comment.write')$a$;
  pinned constant text := $p$WHEN (c.definition_version,c.definition_digest)=(d.definition_version,d.digest) THEN d.capabilities$p$;
BEGIN
  SELECT pg_get_expr(conbin,conrelid) INTO STRICT previous FROM pg_constraint
   WHERE conrelid='control_plane.integration_personal_invocation_credentials'::regclass
     AND conname=profile AND contype='c' AND convalidated;
  IF position('JIRA_SERVER_COMMENT_WRITE_V1' in previous)=0 OR position('JIRA_SERVER_DESCRIPTION_WRITE_V1' in previous)>0 THEN
    RAISE EXCEPTION 'Jira permission profile predecessor changed';
  END IF;
  EXECUTE format('ALTER TABLE control_plane.integration_personal_invocation_credentials DROP CONSTRAINT %I,
    ADD CONSTRAINT %I CHECK ((%s) OR resource_permission_profile=%L)',profile,profile,previous,'JIRA_SERVER_DESCRIPTION_WRITE_V1');

  SELECT pg_get_functiondef('control_plane.guard_personal_invocation_credential()'::regprocedure) INTO STRICT guard;
  IF (length(guard)-length(replace(guard,denied,'')))/length(denied)<>1
     OR (length(guard)-length(replace(guard,allowed,'')))/length(allowed)<>1 THEN
    RAISE EXCEPTION 'Jira personal credential guard predecessor changed';
  END IF;
  guard := replace(guard,denied,denied || $d$'jira.issue.description.update',$d$);
  EXECUTE replace(guard,allowed,allowed || $a$
                OR (NEW.resource_permission_profile='JIRA_SERVER_DESCRIPTION_WRITE_V1'
                    AND invocation.capability_key='jira.issue.description.update'
                    AND invocation.approval_policy='HUMAN_EACH_EFFECT'
                    AND invocation.resource_scope->>'project_key'<>''
                    AND COALESCE(invocation.resource_scope->>'scope_kind','PROJECT')='PROJECT')$a$);

  -- Старые подключения сохраняют прежний набор полномочий, включая прежнее чтение задачи.
  SELECT pg_get_functiondef('control_plane.integration_pinned_capabilities(uuid)'::regprocedure) INTO STRICT guard;
  IF (length(guard)-length(replace(guard,pinned,'')))/length(pinned)<>1 THEN
    RAISE EXCEPTION 'Jira pinned capability predecessor changed';
  END IF;
  EXECUTE replace(guard,pinned,pinned || $p$
  WHEN (c.definition_key,d.definition_version,d.digest)=
    ('jira-server-dc','1.6.0','3a2170a84a6e07d39758597d4ae599759e62640cb933253b0f20ee769c7911c0')
   AND (c.definition_version,c.definition_digest) IN (
    ('1.5.0','2b48f960b320eee843bdb28d4f2bd851b842fc3627219c5a3583edea147d0ced'),
    ('1.4.0','0cfaf76c8d2372a3e95af9e0f7b6882fd1004751a96a9ebb337272b6c2403dbd'))
  THEN (SELECT jsonb_agg(cap ORDER BY position) FROM jsonb_array_elements(d.capabilities)
    WITH ORDINALITY AS prior(cap,position) WHERE cap->>'key'<>'jira.issue.description.update')$p$);
END
$jira$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Jira description migration is forward-only'; END $$;
-- +goose StatementEnd
