-- +goose Up
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
SET LOCAL ROLE control_plane_owner;

CREATE TABLE control_plane.mattermost_notification_subscriptions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 ref text NOT NULL UNIQUE CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
 organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
 project_id uuid NOT NULL REFERENCES control_plane.projects(id) ON DELETE CASCADE,
 subject_id uuid REFERENCES control_plane.subjects(id),
 approved_by uuid NOT NULL REFERENCES control_plane.subjects(id),
 connection_id uuid NOT NULL REFERENCES control_plane.integration_connections(id),
 connection_version bigint NOT NULL CHECK (connection_version > 0),
 credential_revision_id uuid NOT NULL REFERENCES control_plane.integration_credential_revisions(id),
 identity_id uuid REFERENCES control_plane.interaction_identities(id),
 identity_version bigint,
 recipient_user_id text CHECK (recipient_user_id ~ '^[a-z0-9]{26}$'),
 event_types text[] NOT NULL CHECK (cardinality(event_types) BETWEEN 1 AND 3 AND event_types <@ ARRAY['FINISHED','FAILED','HUMAN_GATE']::text[]),
 scope_digest text NOT NULL CHECK (scope_digest ~ '^[a-f0-9]{64}$'),
 enabled boolean NOT NULL,
 bot_user_id text CHECK (bot_user_id ~ '^[a-z0-9]{26}$'),
 team_id text CHECK (team_id ~ '^[a-z0-9]{26}$'),
 channel_id text CHECK (channel_id ~ '^[a-z0-9]{26}$'),
 version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE NULLS NOT DISTINCT (organization_id,project_id,subject_id),
 CHECK ((subject_id IS NULL AND identity_id IS NULL AND identity_version IS NULL AND recipient_user_id IS NULL)
    OR (subject_id IS NOT NULL AND identity_id IS NOT NULL AND identity_version > 0 AND recipient_user_id IS NOT NULL)),
 CHECK ((bot_user_id IS NULL AND team_id IS NULL AND channel_id IS NULL)
    OR (bot_user_id IS NOT NULL AND team_id IS NOT NULL AND channel_id IS NOT NULL))
);

ALTER TABLE control_plane.interaction_deliveries
 ALTER COLUMN grant_id DROP NOT NULL,
 ALTER COLUMN root_run_id DROP NOT NULL,
 DROP CONSTRAINT interaction_deliveries_capability_key_check,
 ADD CONSTRAINT interaction_deliveries_capability_key_check CHECK (capability_key IN (
   'mattermost.notifications','mattermost.result_mirror','mattermost.gate_decisions','mattermost.acknowledgements',
   'telegram.notifications','mattermost.subscription_notifications')),
 ADD COLUMN mattermost_subscription_id uuid REFERENCES control_plane.mattermost_notification_subscriptions(id) ON DELETE CASCADE,
 ADD COLUMN mattermost_subscription_version bigint,
 ADD COLUMN mattermost_source_key text,
 ADD COLUMN mattermost_event_type text,
 ADD COLUMN mattermost_snapshot jsonb,
 ADD COLUMN mattermost_input_digest text,
 ADD COLUMN mattermost_effect_started_at timestamptz,
 ADD COLUMN mattermost_effect_target jsonb,
 ADD COLUMN mattermost_expires_at timestamptz,
 ADD CONSTRAINT interaction_deliveries_mattermost_notification_pin_check CHECK (
  ((capability_key='mattermost.subscription_notifications' AND grant_id IS NULL AND approval_gate_id IS NULL
      AND acceptance_receipt_id IS NULL AND gate_id IS NULL AND mattermost_subscription_id IS NOT NULL
      AND mattermost_subscription_version > 0 AND mattermost_event_type IN ('FINISHED','FAILED','HUMAN_GATE','TEST')
      AND (mattermost_event_type='TEST') = (root_run_id IS NULL) AND length(mattermost_source_key) BETWEEN 1 AND 192
      AND jsonb_typeof(mattermost_snapshot)='object' AND octet_length(mattermost_snapshot::text)<=8192
      AND mattermost_input_digest ~ '^[a-f0-9]{64}$' AND mattermost_expires_at IS NOT NULL
      AND ((mattermost_effect_started_at IS NULL AND mattermost_effect_target IS NULL) OR
        (mattermost_effect_started_at IS NOT NULL AND jsonb_typeof(mattermost_effect_target)='object'))) IS TRUE)
  OR (capability_key<>'mattermost.subscription_notifications' AND grant_id IS NOT NULL AND root_run_id IS NOT NULL
      AND mattermost_subscription_id IS NULL AND mattermost_subscription_version IS NULL AND mattermost_event_type IS NULL
      AND mattermost_source_key IS NULL AND mattermost_snapshot IS NULL AND mattermost_input_digest IS NULL
      AND mattermost_effect_started_at IS NULL AND mattermost_effect_target IS NULL AND mattermost_expires_at IS NULL));

DROP INDEX control_plane.interaction_deliveries_effect;
CREATE UNIQUE INDEX interaction_deliveries_effect ON control_plane.interaction_deliveries(
 connection_id,capability_key,root_run_id,COALESCE(gate_id,'00000000-0000-0000-0000-000000000000'::uuid))
 WHERE acceptance_receipt_id IS NULL AND capability_key NOT IN ('telegram.notifications','mattermost.subscription_notifications');

CREATE UNIQUE INDEX interaction_deliveries_mattermost_source ON control_plane.interaction_deliveries(mattermost_subscription_id,mattermost_source_key)
 WHERE mattermost_subscription_id IS NOT NULL;

CREATE INDEX interaction_deliveries_mattermost_due ON control_plane.interaction_deliveries(organization_id,available_at,created_at)
 WHERE capability_key='mattermost.subscription_notifications' AND state IN ('DUE','FAILED','CLAIMED');

RESET ROLE;

SET LOCAL ROLE control_plane_owner;

-- +goose StatementBegin
CREATE FUNCTION control_plane.mattermost_notification_current(subscription_id uuid) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, control_plane AS $$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.mattermost_notification_subscriptions subscription
  JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
  JOIN control_plane.integration_connections connection ON connection.id=subscription.connection_id
     AND connection.organization_id=subscription.organization_id
  JOIN control_plane.subjects approver ON approver.id=subscription.approved_by AND approver.organization_id=subscription.organization_id
  LEFT JOIN control_plane.interaction_identities identity ON identity.id=subscription.identity_id
     AND identity.organization_id=subscription.organization_id
  WHERE subscription.id=subscription_id AND subscription.enabled AND project.lifecycle='ACTIVE' AND approver.active
    AND connection.definition_key='mattermost' AND connection.enabled AND connection.lifecycle_state='ACTIVE' AND connection.state='CONNECTED'
    AND connection.version=subscription.connection_version AND connection.credential_revision_id=subscription.credential_revision_id
    AND control_plane.catalog_resource_visible(subscription.organization_id,subscription.approved_by,
      CASE WHEN subscription.subject_id IS NULL THEN 'project.manage' ELSE 'project.view' END,
      'PROJECT',project.id,project.id,project.created_by,'{}'::jsonb,statement_timestamp())
    AND control_plane.catalog_resource_visible(subscription.organization_id,subscription.approved_by,
      CASE WHEN subscription.subject_id IS NULL THEN 'integration.manage' ELSE 'integration.view' END,
      'INTEGRATION',connection.id,NULL,connection.created_by,'{}'::jsonb,statement_timestamp())
    AND (subscription.subject_id IS NULL OR (identity.state='ACTIVE' AND identity.version=subscription.identity_version
      AND identity.subject_id=subscription.subject_id AND identity.connection_id=connection.id
      AND identity.connection_version=connection.version
      AND identity.external_user_digest=encode(public.digest(subscription.recipient_user_id,'sha256'),'hex')))
 );
$$;
-- +goose StatementEnd

RESET ROLE;

SET LOCAL ROLE control_plane_owner;

-- +goose StatementBegin
CREATE FUNCTION control_plane.mattermost_notification_delivery_current(delivery_id uuid) RETURNS boolean
LANGUAGE sql STABLE SET search_path = pg_catalog, control_plane AS $$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.interaction_deliveries delivery
  JOIN control_plane.mattermost_notification_subscriptions subscription ON subscription.id=delivery.mattermost_subscription_id
     AND subscription.organization_id=delivery.organization_id AND subscription.project_id=delivery.project_id
  LEFT JOIN control_plane.runs run ON run.id=delivery.root_run_id AND run.organization_id=delivery.organization_id
     AND run.project_id=delivery.project_id AND run.id=run.root_run_id
  WHERE delivery.id=delivery_id AND delivery.capability_key='mattermost.subscription_notifications'
    AND subscription.version=delivery.mattermost_subscription_version AND subscription.connection_id=delivery.connection_id
    AND control_plane.mattermost_notification_current(subscription.id)
    AND (delivery.mattermost_event_type='TEST' OR (run.id IS NOT NULL
       AND (subscription.subject_id IS NULL OR run.initiated_by=subscription.subject_id)
       AND delivery.mattermost_event_type=ANY(subscription.event_types)
       AND (run.notification_channels IS NULL OR run.notification_channels @>
            jsonb_build_array(jsonb_build_object('ref',subscription.ref,'scopeDigest',subscription.scope_digest)))
       AND EXISTS (
           SELECT 1 FROM control_plane.catalog_access_targets target WHERE target.id=run.id
             AND target.organization_id=run.organization_id AND target.kind='RUN'
             AND control_plane.catalog_resource_visible(run.organization_id,subscription.approved_by,'run.view',
                 target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp()))
       AND CASE delivery.mattermost_event_type
         WHEN 'HUMAN_GATE' THEN EXISTS (
            SELECT 1 FROM control_plane.owner_gates gate WHERE gate.organization_id=run.organization_id
              AND gate.project_id=run.project_id AND gate.root_run_id=run.id AND gate.state='OPEN'
              AND gate.ref=delivery.mattermost_snapshot->>'gateRef')
         WHEN 'FINISHED' THEN run.state='SUCCEEDED'
         WHEN 'FAILED' THEN run.state='FAILED'
         ELSE false END))
 );
$$;
-- +goose StatementEnd


-- Снимки модели и подписки Mattermost входят в точный граф удаления проекта.
-- Переход проверяет прежний и новый граф, источник функции и сохранение ACL.
-- +goose StatementBegin
DO $runtime_inspection_project_purge$
DECLARE
    target oid := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    new_tables oid[] := ARRAY[
        'control_plane.model_input_snapshot_parts'::regclass,
        'control_plane.mattermost_notification_subscriptions'::regclass
    ];
    definition text;
    source text;
    privileges aclitem[];
    nodes oid[];
    node_count bigint;
    node_digest text;
    prior_node_count bigint;
    prior_node_digest text;
    edge_count bigint;
    edge_digest text;
    prior_edge_count bigint;
    prior_edge_digest text;
    old_nodes constant text := 'IF v_nodes <> 146 OR v_node_fingerprint <> ''d75ae7c80429e4c3ba22b9beaa36e561'' THEN';
    old_edges constant text := 'IF v_edges <> 389 OR v_edge_fingerprint <> ''2777963cc9169e3a6fc3735b8db8c9c4'' THEN';
    new_nodes constant text := 'IF v_nodes <> 148 OR v_node_fingerprint <> ''c444cb289d81f8324e57f3e361318ce5'' THEN';
    new_edges constant text := 'IF v_edges <> 393 OR v_edge_fingerprint <> ''288179bf38e5715b1b666c896e565e5a'' THEN';
BEGIN
    SELECT pg_get_functiondef(p.oid), p.prosrc, p.proacl INTO STRICT definition, source, privileges
    FROM pg_proc p
    WHERE p.oid = target AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
      AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
      AND cardinality(p.proacl) = 2 AND p.proacl @> ARRAY[
          'control_plane_owner=X/control_plane_owner'::aclitem,
          'control_plane_runtime=X/control_plane_owner'::aclitem
      ];
    IF md5(source) <> '0a35c6c19975f3c87951e8b93309daa7'
       OR position(old_nodes IN definition) = 0 OR position(old_edges IN definition) = 0 THEN
        RAISE EXCEPTION 'Runtime inspection project purge predecessor changed';
    END IF;

    WITH RECURSIVE graph(id) AS (
        SELECT 'control_plane.projects'::regclass::oid
        UNION
        SELECT fk.conrelid FROM graph JOIN pg_constraint fk ON fk.confrelid = graph.id
        WHERE fk.contype = 'f' AND fk.connamespace = 'control_plane'::regnamespace
    )
    SELECT array_agg(id) INTO nodes FROM graph;

    SELECT count(*), md5(string_agg(n.nspname || '.' || c.relname, E'\n' ORDER BY n.nspname, c.relname)),
        count(*) FILTER (WHERE NOT c.oid = ANY(new_tables)),
        md5(string_agg(n.nspname || '.' || c.relname, E'\n' ORDER BY n.nspname, c.relname)
            FILTER (WHERE NOT c.oid = ANY(new_tables)))
    INTO node_count, node_digest, prior_node_count, prior_node_digest
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = ANY(nodes);

    WITH edges AS (
        SELECT cn.nspname AS child_namespace, child.relname AS child_name, fk.conname,
            cn.nspname || '.' || child.relname || '|' || fk.conname || '|' ||
                pn.nspname || '.' || parent.relname || '|' || fk.confdeltype::text AS pin,
            NOT (child.oid = ANY(new_tables) OR parent.oid = ANY(new_tables)) AS existed
        FROM pg_constraint fk
        JOIN pg_class child ON child.oid = fk.conrelid
        JOIN pg_namespace cn ON cn.oid = child.relnamespace
        JOIN pg_class parent ON parent.oid = fk.confrelid
        JOIN pg_namespace pn ON pn.oid = parent.relnamespace
        WHERE fk.contype = 'f' AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    )
    SELECT count(*), md5(string_agg(pin, E'\n' ORDER BY child_namespace, child_name, conname)),
        count(*) FILTER (WHERE existed),
        md5(string_agg(pin, E'\n' ORDER BY child_namespace, child_name, conname) FILTER (WHERE existed))
    INTO edge_count, edge_digest, prior_edge_count, prior_edge_digest
    FROM edges;

    IF ROW(prior_node_count, prior_node_digest, prior_edge_count, prior_edge_digest) IS DISTINCT FROM
        ROW(146::bigint, 'd75ae7c80429e4c3ba22b9beaa36e561', 389::bigint, '2777963cc9169e3a6fc3735b8db8c9c4')
       OR ROW(node_count, node_digest, edge_count, edge_digest) IS DISTINCT FROM
        ROW(148::bigint, 'c444cb289d81f8324e57f3e361318ce5', 393::bigint, '288179bf38e5715b1b666c896e565e5a') THEN
        RAISE EXCEPTION 'Runtime inspection project purge dependency graph changed';
    END IF;
    IF EXISTS (
        SELECT 1 FROM pg_constraint fk
        WHERE fk.contype = 'f' AND fk.confdeltype = 'a' AND NOT fk.condeferrable
          AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    ) THEN
        RAISE EXCEPTION 'Runtime inspection project purge dependency graph cannot defer constraints';
    END IF;

    EXECUTE replace(replace(definition, old_nodes, new_nodes), old_edges, new_edges);
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p WHERE p.oid = target
          AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
          AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
          AND p.proacl IS NOT DISTINCT FROM privileges
          AND md5(p.prosrc) = '4291ada5c12b338bb134a1a2d80d7700'
    ) THEN
        RAISE EXCEPTION 'Runtime inspection project purge readback failed';
    END IF;
END $runtime_inspection_project_purge$;
-- +goose StatementEnd

RESET ROLE;
