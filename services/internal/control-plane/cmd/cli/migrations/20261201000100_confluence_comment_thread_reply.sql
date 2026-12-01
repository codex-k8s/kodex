-- +goose Up
-- Сохраняет возможности закреплённых выпусков без выдачи новой операции ответа.
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.integration_pinned_capabilities(p_connection uuid)
RETURNS jsonb LANGUAGE sql STABLE SECURITY INVOKER SET search_path=pg_catalog,control_plane AS $pinned$
 SELECT CASE
  WHEN (c.definition_version,c.definition_digest)=(d.definition_version,d.digest) THEN d.capabilities
  -- Новые селекторы меняют вход и scope, но не сохраняемую проекцию полномочий.
  WHEN (c.definition_key,d.definition_version,d.digest,c.definition_version,c.definition_digest) IN (
    ('jira-server-dc','1.5.0','2b48f960b320eee843bdb28d4f2bd851b842fc3627219c5a3583edea147d0ced',
     '1.4.0','0cfaf76c8d2372a3e95af9e0f7b6882fd1004751a96a9ebb337272b6c2403dbd'),
    ('confluence-server-dc','1.4.0','dcdd1ba446ba55e5e6a79d64bf7e925beb8e03364b0e6d2ccc743eb393d44969',
     '1.3.0','92a7da297fa13ba4c2f49b48e1e4da044e31f88d14f8231ca5cc286f3bf4e9a8')
  ) THEN d.capabilities
  WHEN (c.definition_key,d.definition_version,d.digest)=
    ('confluence-server-dc','1.7.0','d77f43b51a45e127d9f673ae49894c534c48eee0922e17ae4ff29cbf1008de9c')
    AND (c.definition_version,c.definition_digest) IN (
      ('1.3.0','92a7da297fa13ba4c2f49b48e1e4da044e31f88d14f8231ca5cc286f3bf4e9a8'),
      ('1.4.0','dcdd1ba446ba55e5e6a79d64bf7e925beb8e03364b0e6d2ccc743eb393d44969'),
      ('1.5.0','5a7be4ce1bfcaabd8a945ac8e55ea37bda0c100d79ca2972512ff601f052c852'),
      ('1.6.0','ed04999eb52a2c83366f1ca2c7b6d5e0a3ef5b112f5053df654d2e8912c13bdf')
    )
  THEN (
   SELECT jsonb_agg(cap ORDER BY position)
   FROM jsonb_array_elements(d.capabilities) WITH ORDINALITY AS prior(cap,position)
   WHERE cap->>'key'<>'confluence.page.comment.reply'
      AND (c.definition_version='1.6.0' OR cap->>'key'<>'confluence.page.comment.inline.create')
  )
  -- Старые закреплённые контракты не объявляют полномочие на новую запись.
  WHEN (c.definition_key,d.definition_version,d.digest)=
    ('confluence-server-dc','1.6.0','ed04999eb52a2c83366f1ca2c7b6d5e0a3ef5b112f5053df654d2e8912c13bdf')
    AND (c.definition_version,c.definition_digest) IN (
      ('1.3.0','92a7da297fa13ba4c2f49b48e1e4da044e31f88d14f8231ca5cc286f3bf4e9a8'),
      ('1.4.0','dcdd1ba446ba55e5e6a79d64bf7e925beb8e03364b0e6d2ccc743eb393d44969'),
      ('1.5.0','5a7be4ce1bfcaabd8a945ac8e55ea37bda0c100d79ca2972512ff601f052c852')
    )
  THEN (
   SELECT jsonb_agg(cap ORDER BY position)
   FROM jsonb_array_elements(d.capabilities) WITH ORDINALITY AS prior(cap,position)
   WHERE cap->>'key'<>'confluence.page.comment.inline.create'
  )
  WHEN (c.definition_key,d.definition_version,d.digest,c.definition_version,c.definition_digest)=(
   'gitlab','2.1.0','ce4be39772c9051cedf9ec4f5ed41d38d0ded0e5352befa3e79576558ba07bbb',
   '2.0.0','ce63966754a8575e0139b7f2887a6d0e4a8516e7fcfc0e4c4d888f134c51499e')
  THEN (
   SELECT jsonb_agg(cap ORDER BY position)
   FROM jsonb_array_elements(d.capabilities) WITH ORDINALITY AS prior(cap,position)
   WHERE cap->>'key'<>'gitlab.merge_request.approval.read'
  )
  ELSE COALESCE(
   control_plane.integration_policy_legacy_capabilities(c.definition_key,d.definition_version,d.digest,c.definition_version,c.definition_digest),
   CASE WHEN (c.definition_key,d.definition_version,d.digest,c.definition_version,c.definition_digest)=(
    'gitlab','2.1.0','ce4be39772c9051cedf9ec4f5ed41d38d0ded0e5352befa3e79576558ba07bbb',
    '1.2.1','1662b4b83b9a6b62c13ed448e8457ba547eb743f9c296349a4389c8ac1909062')
   THEN control_plane.integration_policy_legacy_capabilities(
    'gitlab','2.0.0','ce63966754a8575e0139b7f2887a6d0e4a8516e7fcfc0e4c4d888f134c51499e',c.definition_version,c.definition_digest) END,
   (
    SELECT revision.content::jsonb #> '{spec,capabilities}'
    FROM control_plane.managed_configuration_bindings binding
    JOIN control_plane.managed_configuration_sets configuration ON configuration.id=binding.configuration_set_id AND configuration.organization_id=binding.organization_id
    JOIN control_plane.managed_configuration_revisions revision ON revision.id=binding.configuration_revision_id AND revision.organization_id=binding.organization_id AND revision.configuration_set_id=configuration.id
    WHERE binding.organization_id=c.organization_id AND binding.consumer_kind='INTEGRATION_CONNECTION' AND binding.consumer_ref=c.ref
      AND binding.configuration_kind='INTEGRATION_DEFINITION' AND configuration.kind='INTEGRATION_DEFINITION'
      AND revision.state='PUBLISHED' AND revision.content_format='JSON'
      AND encode(public.digest(convert_to(revision.content,'UTF8'),'sha256'),'hex')=c.definition_digest
      AND revision.content::jsonb #>> '{metadata,key}'=c.definition_key AND revision.content::jsonb #>> '{metadata,version}'=c.definition_version
   ))
 END
 FROM control_plane.integration_connections c JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
 WHERE c.id=p_connection;
$pinned$;
-- +goose StatementEnd

-- Ответ в обсуждении требует тот же профиль прав, что и создание комментария.
-- +goose StatementBegin
DO $thread_reply$
DECLARE
  source text;
  create_allow constant text := $allow$('confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create')$allow$;
  generic_deny constant text := $deny$('confluence.page.update','confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create')$deny$;
BEGIN
  SELECT pg_get_functiondef('control_plane.guard_personal_invocation_credential()'::regprocedure) INTO STRICT source;
  IF (length(source)-length(replace(source,create_allow,'')))/length(create_allow) <> 1
   OR (length(source)-length(replace(source,generic_deny,'')))/length(generic_deny) <> 1 THEN
    RAISE EXCEPTION 'Confluence reply credential guard predecessor changed';
  END IF;
  source := replace(source,create_allow,$allow$('confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create','confluence.page.comment.reply')$allow$);
  EXECUTE replace(source,generic_deny,$deny$('confluence.page.update','confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create','confluence.page.comment.reply')$deny$);
END $thread_reply$;
-- +goose StatementEnd

RESET ROLE;
