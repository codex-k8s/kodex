-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.work_messages (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    ref text UNIQUE NOT NULL CHECK (ref ~ '^msg_[A-Za-z0-9_-]{8,89}$'),
    seq bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    root_run_id uuid NOT NULL REFERENCES control_plane.runs(id) ON DELETE CASCADE,
    actor_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    attachment_set_id uuid REFERENCES control_plane.attachment_sets(id) DEFERRABLE,
    mode text NOT NULL CHECK (mode IN ('STEER', 'QUEUE', 'INTERRUPT', 'STOP')),
    content text NOT NULL CHECK (octet_length(content) <= 32768),
    request_key text NOT NULL CHECK (char_length(request_key) BETWEEN 8 AND 128),
    request_digest text NOT NULL CHECK (request_digest ~ '^[0-9a-f]{64}$'),
    cancel_key text NOT NULL DEFAULT '' CHECK (char_length(cancel_key) <= 128),
    cancel_version bigint NOT NULL DEFAULT 0 CHECK (cancel_version >= 0),
    version bigint NOT NULL DEFAULT 1 CHECK (version BETWEEN 1 AND 9007199254740991),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((mode = 'STOP' AND content = '' AND attachment_set_id IS NULL)
           OR (mode <> 'STOP' AND (content <> '' OR attachment_set_id IS NOT NULL))),
    UNIQUE (organization_id, root_run_id, actor_id, request_key)
);

CREATE INDEX work_messages_history ON control_plane.work_messages (organization_id, root_run_id, seq);

CREATE TABLE control_plane.work_message_deliveries (
    ref text PRIMARY KEY CHECK (ref ~ '^dlv_[A-Za-z0-9_-]{8,89}$'),
    message_id uuid NOT NULL REFERENCES control_plane.work_messages(id) ON DELETE CASCADE,
    session_id uuid NOT NULL REFERENCES control_plane.sessions(id) ON DELETE CASCADE,
    position smallint NOT NULL CHECK (position BETWEEN 0 AND 49),
    native_id text NOT NULL UNIQUE CHECK (native_id ~ '^msg_[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('ACCEPTED', 'WAIT_STEP', 'WAIT_TASK', 'DELIVERED', 'FAILED', 'CANCEL_PENDING', 'CANCELLED', 'STOPPED')),
    reason text NOT NULL DEFAULT '' CHECK (reason IN ('', 'SESSION_REQUIRES_CONTINUATION', 'DELIVERY_UNAVAILABLE', 'ACCESS_REVOKED',
        'ATTACHMENT_ACCESS_DENIED', 'ATTACHMENT_SESSION_UNAVAILABLE', 'ATTACHMENT_FORMAT_UNSUPPORTED')),
    claim_token text NOT NULL DEFAULT '' CHECK (claim_token = '' OR claim_token ~ '^dlc_[A-Za-z0-9_-]{8,89}$'),
    claim_lease_id uuid REFERENCES control_plane.runtime_leases(id) ON DELETE SET NULL,
    claim_generation bigint CHECK (claim_generation > 0),
    readback_only boolean NOT NULL DEFAULT FALSE,
    poll_after timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE (message_id, session_id),
    UNIQUE (message_id, position)
);

CREATE INDEX work_message_deliveries_pending ON control_plane.work_message_deliveries (session_id, poll_after)
    WHERE state IN ('ACCEPTED', 'WAIT_STEP', 'WAIT_TASK', 'CANCEL_PENDING');

CREATE TABLE control_plane.work_message_pauses (
    session_id uuid PRIMARY KEY REFERENCES control_plane.sessions(id) ON DELETE CASCADE
);

REVOKE ALL ON control_plane.work_messages, control_plane.work_message_deliveries, control_plane.work_message_pauses FROM PUBLIC;
REVOKE UPDATE, DELETE ON control_plane.work_messages, control_plane.work_message_deliveries FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.work_messages, control_plane.work_message_deliveries TO control_plane_runtime;
GRANT UPDATE (version, cancel_key, cancel_version) ON control_plane.work_messages TO control_plane_runtime;
GRANT USAGE ON SEQUENCE control_plane.work_messages_seq_seq TO control_plane_runtime;
GRANT UPDATE (state, reason, claim_token, claim_lease_id, claim_generation, readback_only, poll_after)
    ON control_plane.work_message_deliveries TO control_plane_runtime;
GRANT SELECT, INSERT, DELETE ON control_plane.work_message_pauses TO control_plane_runtime;

-- Иконки и журнал доставки включаются в точный граф удаления проекта.
-- +goose StatementBegin
DO $chat_project_purge$
DECLARE
    target oid := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    new_tables oid[] := ARRAY[
        'control_plane.work_messages'::regclass,
        'control_plane.work_message_deliveries'::regclass,
        'control_plane.work_message_pauses'::regclass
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
    old_nodes constant text := 'IF v_nodes <> 143 OR v_node_fingerprint <> ''66c36c0a538909f80abca94da7795f40'' THEN';
    old_edges constant text := 'IF v_edges <> 381 OR v_edge_fingerprint <> ''fb78354e8b749fbafd30147f8bd24fb7'' THEN';
    new_nodes constant text := 'IF v_nodes <> 146 OR v_node_fingerprint <> ''d75ae7c80429e4c3ba22b9beaa36e561'' THEN';
    new_edges constant text := 'IF v_edges <> 389 OR v_edge_fingerprint <> ''2777963cc9169e3a6fc3735b8db8c9c4'' THEN';
BEGIN
    SELECT pg_get_functiondef(p.oid), p.prosrc, p.proacl INTO STRICT definition, source, privileges
    FROM pg_proc p
    WHERE p.oid = target AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
      AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
      AND cardinality(p.proacl) = 2 AND p.proacl @> ARRAY[
          'control_plane_owner=X/control_plane_owner'::aclitem,
          'control_plane_runtime=X/control_plane_owner'::aclitem
      ];
    IF md5(source) <> 'd8f9f8e124a99717526dfb17c88de8e4'
       OR position(old_nodes IN definition) = 0 OR position(old_edges IN definition) = 0 THEN
        RAISE EXCEPTION 'Chat project purge predecessor changed';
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
            NOT (child.oid = ANY(new_tables) OR parent.oid = ANY(new_tables)
                  OR (parent.oid = 'control_plane.artifact_revisions'::regclass AND (
                    (child.oid = 'control_plane.projects'::regclass AND fk.conname = 'projects_icon_revision_id_fkey')
                    OR (child.oid = 'control_plane.workflows'::regclass AND fk.conname = 'workflows_icon_revision_id_fkey')
                  ))) AS existed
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
        ROW(143::bigint, '66c36c0a538909f80abca94da7795f40', 381::bigint, 'fb78354e8b749fbafd30147f8bd24fb7')
       OR ROW(node_count, node_digest, edge_count, edge_digest) IS DISTINCT FROM
        ROW(146::bigint, 'd75ae7c80429e4c3ba22b9beaa36e561', 389::bigint, '2777963cc9169e3a6fc3735b8db8c9c4') THEN
        RAISE EXCEPTION 'Chat project purge dependency graph changed';
    END IF;
    IF EXISTS (
        SELECT 1 FROM pg_constraint fk
        WHERE fk.contype = 'f' AND fk.confdeltype = 'a' AND NOT fk.condeferrable
          AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    ) THEN
        RAISE EXCEPTION 'Chat project purge dependency graph cannot defer constraints';
    END IF;

    EXECUTE replace(replace(definition, old_nodes, new_nodes), old_edges, new_edges);
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p WHERE p.oid = target
          AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
          AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
          AND p.proacl IS NOT DISTINCT FROM privileges
          AND md5(p.prosrc) = '0a35c6c19975f3c87951e8b93309daa7'
    ) THEN
        RAISE EXCEPTION 'Chat project purge readback failed';
    END IF;
END $chat_project_purge$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
SELECT 1;
