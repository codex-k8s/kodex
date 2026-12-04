-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.integration_connections
 ADD COLUMN personal_telegram boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT integration_connections_personal_telegram_kind_check CHECK (
  NOT personal_telegram OR (definition_key='telegram' AND credential_policy='PROJECT_SHARED' AND broker_identity_revision_id IS NULL));

CREATE TABLE control_plane.telegram_personal_destinations (
 organization_id uuid NOT NULL,
 project_id uuid NOT NULL,
 subject_id uuid NOT NULL,
 connection_id uuid NOT NULL UNIQUE,
 PRIMARY KEY (organization_id,project_id,subject_id),
 CONSTRAINT telegram_personal_destinations_project_scope_fkey FOREIGN KEY (project_id,organization_id) REFERENCES control_plane.projects(id,organization_id) ON DELETE CASCADE,
 CONSTRAINT telegram_personal_destinations_subject_scope_fkey FOREIGN KEY (organization_id,subject_id) REFERENCES control_plane.subjects(organization_id,id),
 CONSTRAINT telegram_personal_destinations_connection_scope_fkey FOREIGN KEY (organization_id,connection_id) REFERENCES control_plane.integration_connections(organization_id,id)
);
REVOKE ALL ON control_plane.telegram_personal_destinations FROM PUBLIC,control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.telegram_personal_destinations TO control_plane_runtime;

-- +goose StatementBegin
CREATE FUNCTION control_plane.guard_telegram_personal_destination() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $guard$
BEGIN
 IF TG_TABLE_NAME='integration_connections' THEN
  IF OLD.personal_telegram IS DISTINCT FROM NEW.personal_telegram OR
     (OLD.personal_telegram AND (OLD.id,OLD.ref,OLD.organization_id,OLD.created_by)
        IS DISTINCT FROM (NEW.id,NEW.ref,NEW.organization_id,NEW.created_by)) THEN
   RAISE EXCEPTION 'personal Telegram connection ownership is immutable' USING ERRCODE='23514';
  END IF;
 ELSE
  IF NOT EXISTS (
   SELECT 1 FROM control_plane.integration_connections connection
   JOIN control_plane.subjects subject ON subject.organization_id=connection.organization_id
    AND subject.id=connection.created_by AND subject.kind='USER' AND subject.active
   WHERE connection.id=NEW.connection_id AND connection.organization_id=NEW.organization_id
    AND connection.personal_telegram AND subject.id=NEW.subject_id
  ) THEN
   RAISE EXCEPTION 'personal Telegram destination requires its exact user connection' USING ERRCODE='23514';
  END IF;
 END IF;
 RETURN NEW;
END $guard$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.guard_telegram_personal_destination() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.guard_telegram_personal_destination() TO control_plane_runtime;
CREATE TRIGGER telegram_personal_connection_immutable BEFORE UPDATE ON control_plane.integration_connections
 FOR EACH ROW EXECUTE FUNCTION control_plane.guard_telegram_personal_destination();
CREATE TRIGGER telegram_personal_destination_owner BEFORE INSERT ON control_plane.telegram_personal_destinations
 FOR EACH ROW EXECUTE FUNCTION control_plane.guard_telegram_personal_destination();

-- +goose StatementBegin
CREATE FUNCTION control_plane.telegram_personal_destination_current(connection_id uuid) RETURNS boolean
LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $current$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.telegram_personal_destinations destination
  JOIN control_plane.projects project ON project.organization_id=destination.organization_id AND project.id=destination.project_id
   AND project.lifecycle='ACTIVE'
  JOIN control_plane.subjects actor ON actor.organization_id=destination.organization_id AND actor.id=destination.subject_id
   AND actor.active AND actor.kind='USER'
  WHERE destination.connection_id=telegram_personal_destination_current.connection_id
   AND control_plane.catalog_resource_visible(project.organization_id,actor.id,'project.view','PROJECT',
    project.id,project.id,project.created_by,'{}'::jsonb,transaction_timestamp())
 );
$current$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.telegram_personal_destination_current(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.telegram_personal_destination_current(uuid) TO control_plane_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.telegram_subscription_current(subscription_id uuid)
RETURNS boolean LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $current$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.telegram_subscriptions subscription
  JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
  JOIN control_plane.subjects actor ON actor.id=subscription.approved_by
   AND actor.organization_id=subscription.organization_id AND actor.active
   AND (subscription.personal_subject_id IS NULL OR (actor.id=subscription.personal_subject_id AND actor.kind='USER'))
  JOIN control_plane.integration_connections connection ON connection.id=subscription.connection_id
   AND connection.organization_id=subscription.organization_id AND connection.definition_key='telegram'
   AND connection.lifecycle_state='ACTIVE' AND connection.enabled AND connection.state='CONNECTED'
   AND connection.credential_policy='PROJECT_SHARED' AND control_plane.integration_connection_configuration_ready(connection.id)
   AND connection.version=subscription.connection_version AND connection.definition_version=subscription.definition_version
   AND connection.definition_digest=subscription.definition_digest AND connection.credential_revision_id=subscription.credential_revision_id
   AND connection.public_configuration=subscription.configuration
  JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
   AND credential.organization_id=subscription.organization_id AND credential.connection_id=connection.id
  JOIN control_plane.integration_grants binding ON binding.id=subscription.grant_id
   AND binding.telegram_project_id=project.id AND binding.organization_id=subscription.organization_id AND binding.connection_id=connection.id
   AND binding.target_kind='TELEGRAM_SUBSCRIPTION' AND binding.target_ref=subscription.ref AND binding.enabled
   AND binding.capability_key='telegram.notifications' AND binding.approval_policy='HUMAN_SCOPED'
   AND binding.resource_scope_digest=subscription.scope_digest
   AND binding.resource_scope->>'personal_subject_id' IS NOT DISTINCT FROM subscription.personal_subject_id::text
   AND binding.definition_version=subscription.definition_version AND binding.definition_digest=subscription.definition_digest
  WHERE subscription.id=subscription_id AND subscription.enabled AND project.lifecycle='ACTIVE'
   AND control_plane.catalog_resource_visible(project.organization_id,actor.id,CASE WHEN subscription.personal_subject_id IS NULL THEN 'project.manage' ELSE 'project.view' END,'PROJECT',
    project.id,project.id,project.created_by,'{}'::jsonb,transaction_timestamp())
   AND CASE WHEN connection.personal_telegram
     THEN EXISTS (SELECT 1 FROM control_plane.telegram_personal_destinations destination
       WHERE destination.organization_id=subscription.organization_id AND destination.project_id=subscription.project_id
        AND destination.connection_id=connection.id AND destination.subject_id=subscription.personal_subject_id)
     ELSE control_plane.catalog_resource_visible(connection.organization_id,actor.id,'integration.manage','INTEGRATION',
       connection.id,NULL,connection.created_by,'{}'::jsonb,transaction_timestamp()) END
 );
$current$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_telegram_subscription() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $guard$
DECLARE subscription control_plane.telegram_subscriptions%ROWTYPE;
BEGIN
 IF TG_OP='DELETE' THEN
  IF TG_TABLE_NAME='telegram_subscriptions' AND control_plane.project_purge_authorized() AND EXISTS (
   SELECT 1 FROM control_plane.project_purge_targets target JOIN control_plane.project_purge_context context USING(transaction_id)
   WHERE target.relation_id=TG_RELID AND target.row_key=jsonb_build_array(OLD.id)
    AND context.project_id=OLD.project_id AND context.transaction_id=pg_current_xact_id_if_assigned()
    AND context.backend_pid=pg_backend_pid()) THEN RETURN OLD; END IF;
  RAISE EXCEPTION 'telegram subscription requires exact project purge authority';
 END IF;
 IF TG_TABLE_NAME='telegram_subscriptions' THEN
  IF TG_OP='UPDATE' AND (NEW.id,NEW.ref,NEW.organization_id,NEW.project_id,NEW.personal_subject_id,NEW.created_at)
   IS DISTINCT FROM (OLD.id,OLD.ref,OLD.organization_id,OLD.project_id,OLD.personal_subject_id,OLD.created_at) THEN
   RAISE EXCEPTION 'telegram subscription ownership is immutable';
  END IF;
  SELECT * INTO subscription FROM control_plane.telegram_subscriptions WHERE id=NEW.id;
 ELSE
  IF TG_OP='UPDATE' AND OLD.target_kind='TELEGRAM_SUBSCRIPTION'
   AND (NEW.organization_id,NEW.connection_id,NEW.telegram_project_id,NEW.capability_key,NEW.target_kind,NEW.target_ref)
    IS DISTINCT FROM (OLD.organization_id,OLD.connection_id,OLD.telegram_project_id,OLD.capability_key,OLD.target_kind,OLD.target_ref) THEN
   RAISE EXCEPTION 'telegram grant ownership is immutable';
  END IF;
  IF NEW.target_kind<>'TELEGRAM_SUBSCRIPTION' THEN
   IF EXISTS (SELECT 1 FROM control_plane.integration_connections connection
     WHERE connection.id=NEW.connection_id AND connection.organization_id=NEW.organization_id AND connection.personal_telegram) THEN
    RAISE EXCEPTION 'personal Telegram permits only its notification subscription' USING ERRCODE='23514';
   END IF;
   RETURN NULL;
  END IF;
  SELECT * INTO subscription FROM control_plane.telegram_subscriptions
   WHERE organization_id=NEW.organization_id AND ref=NEW.target_ref;
  IF NOT FOUND THEN RAISE EXCEPTION 'telegram grant requires its exact subscription owner'; END IF;
 END IF;
 IF NOT FOUND THEN RETURN NULL; END IF;
 IF NOT EXISTS(SELECT 1 FROM control_plane.projects project JOIN control_plane.integration_connections connection
   ON connection.id=subscription.connection_id AND connection.organization_id=project.organization_id
  JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
   AND credential.organization_id=subscription.organization_id AND credential.connection_id=connection.id
  WHERE project.id=subscription.project_id AND project.organization_id=subscription.organization_id
   AND connection.definition_key='telegram' AND (NOT subscription.enabled OR connection.credential_policy='PROJECT_SHARED')
   AND (NOT connection.personal_telegram OR EXISTS (
    SELECT 1 FROM control_plane.telegram_personal_destinations destination
    WHERE destination.organization_id=subscription.organization_id AND destination.project_id=subscription.project_id
     AND destination.connection_id=connection.id AND destination.subject_id=subscription.personal_subject_id))
   AND (subscription.personal_subject_id IS NULL OR EXISTS (SELECT 1 FROM control_plane.subjects subject
    WHERE subject.id=subscription.personal_subject_id AND subject.organization_id=subscription.organization_id AND subject.kind='USER'))) THEN
  RAISE EXCEPTION 'telegram subscription tenant and service credential pins are invalid';
 END IF;
 IF subscription.enabled AND NOT EXISTS(SELECT 1 FROM control_plane.integration_grants binding
  WHERE binding.id=subscription.grant_id AND binding.organization_id=subscription.organization_id
   AND binding.connection_id=subscription.connection_id AND binding.telegram_project_id=subscription.project_id AND binding.target_kind='TELEGRAM_SUBSCRIPTION'
   AND binding.target_ref=subscription.ref AND binding.capability_key='telegram.notifications' AND binding.enabled
   AND binding.resource_scope_digest=subscription.scope_digest AND binding.definition_version=subscription.definition_version
   AND binding.resource_scope->>'personal_subject_id' IS NOT DISTINCT FROM subscription.personal_subject_id::text
   AND binding.definition_digest=subscription.definition_digest) THEN
  RAISE EXCEPTION 'telegram subscription requires its exact bounded grant';
 END IF;
 RETURN NULL;
END $guard$;
-- +goose StatementEnd

-- Обычная запись сохраняет немедленную проверку FK. Транзакция полного удаления
-- уже откладывает проверку связей окружения и зависимых файлов до commit.
ALTER TABLE control_plane.artifact_bindings
 ALTER CONSTRAINT artifact_bindings_environment_version_id_fkey DEFERRABLE INITIALLY IMMEDIATE;

-- Последний подтверждённый граф включает оба ребра VFS и закрытую настройку Telegram.
-- +goose StatementBegin
DO $personal_telegram_purge$
DECLARE
 target oid:='control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
 definition text;source text;nodes oid[];
 node_count integer;edge_count integer;nodes_digest text;edges_digest text;
 old_nodes text:='IF v_nodes <> 139 OR v_node_fingerprint <> ''fa3830df53c1264f778a60a4f269c5b8'' THEN';
 old_edges text:='IF v_edges <> 376 OR v_edge_fingerprint <> ''512cddddde0e7b818ebcfe40f4719f3d'' THEN';
 new_nodes text:='IF v_nodes <> 141 OR v_node_fingerprint <> ''d60095ab798f1d0ee76330582b6bd207'' THEN';
 new_edges text:='IF v_edges <> 379 OR v_edge_fingerprint <> ''022ba6437e9b089315b4bec6f8521321'' THEN';
BEGIN
 SELECT pg_get_functiondef(p.oid),p.prosrc INTO STRICT definition,source
 FROM pg_proc p WHERE p.oid=target AND p.proowner='control_plane_owner'::regrole AND p.prosecdef
  AND p.proconfig=ARRAY['search_path=pg_catalog'] AND p.provolatile='v'
  AND has_function_privilege('control_plane_runtime',p.oid,'EXECUTE');
 IF md5(source)<>'84710a040d7d0e7450b735af0ff4f834' OR position(old_nodes IN definition)=0 OR position(old_edges IN definition)=0 THEN
  RAISE EXCEPTION 'personal Telegram project purge predecessor changed';
 END IF;
 WITH RECURSIVE graph(id) AS (
  SELECT 'control_plane.projects'::regclass::oid UNION
  SELECT bound.conrelid FROM graph JOIN pg_constraint bound ON bound.confrelid=graph.id
  WHERE bound.contype='f' AND bound.connamespace='control_plane'::regnamespace
 )
 SELECT array_agg(id) INTO nodes FROM graph;
 SELECT count(*),md5(string_agg(n.nspname||'.'||relation.relname,E'\n' ORDER BY n.nspname,relation.relname))
 INTO node_count,nodes_digest
 FROM pg_class relation JOIN pg_namespace n ON n.oid=relation.relnamespace WHERE relation.oid=ANY(nodes);
 SELECT count(*),md5(string_agg(cn.nspname||'.'||child.relname||'|'||bound.conname||'|'||pn.nspname||'.'||parent.relname||'|'||bound.confdeltype::text,
  E'\n' ORDER BY cn.nspname,child.relname,bound.conname))
 INTO edge_count,edges_digest
 FROM pg_constraint bound JOIN pg_class child ON child.oid=bound.conrelid JOIN pg_namespace cn ON cn.oid=child.relnamespace
 JOIN pg_class parent ON parent.oid=bound.confrelid JOIN pg_namespace pn ON pn.oid=parent.relnamespace
 WHERE bound.contype='f' AND bound.conrelid=ANY(nodes) AND bound.confrelid=ANY(nodes);
 IF ROW(node_count,nodes_digest,edge_count,edges_digest)
  IS DISTINCT FROM ROW(141,'d60095ab798f1d0ee76330582b6bd207',379,'022ba6437e9b089315b4bec6f8521321') THEN
  RAISE EXCEPTION 'personal Telegram project purge successor graph changed';
 END IF;
 EXECUTE replace(replace(definition,old_nodes,new_nodes),old_edges,new_edges);
 IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND
  p.prosrc=replace(replace(source,old_nodes,new_nodes),old_edges,new_edges)) THEN
  RAISE EXCEPTION 'personal Telegram project purge readback failed';
 END IF;
END $personal_telegram_purge$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $personal_telegram_forward_only$
BEGIN
 RAISE EXCEPTION 'personal Telegram destination migration is forward-only';
END $personal_telegram_forward_only$;
-- +goose StatementEnd
