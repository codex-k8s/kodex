-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.chat_rooms (
    ref text PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    project_id uuid NOT NULL REFERENCES control_plane.projects(id) ON DELETE CASCADE,
    creator_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    user_refs text[] NOT NULL CHECK (cardinality(user_refs) BETWEEN 1 AND 501),
    agent_refs text[] NOT NULL CHECK (cardinality(agent_refs)<=500),
    version integer NOT NULL DEFAULT 1 CHECK (version>0),
    create_key text NOT NULL,
    create_digest text NOT NULL,
    edit_key text,
    edit_digest text,
    UNIQUE(organization_id, creator_id, create_key),
    UNIQUE(organization_id, ref)
);
CREATE INDEX chat_rooms_project ON control_plane.chat_rooms(organization_id,project_id,ref);

CREATE TABLE control_plane.chat_room_messages (
    ref text PRIMARY KEY,
    organization_id uuid NOT NULL,
    room_ref text NOT NULL,
    author_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    body text NOT NULL CHECK (char_length(body)<=32000),
    reply_ref text,
    mentions text[] NOT NULL,
    attachment_set_id uuid REFERENCES control_plane.attachment_sets(id) ON DELETE SET NULL,
    request_key text NOT NULL,
    request_digest text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY(organization_id, room_ref) REFERENCES control_plane.chat_rooms(organization_id, ref) ON DELETE CASCADE,
    UNIQUE(organization_id, author_id, request_key),
    UNIQUE(organization_id, room_ref, ref)
);
CREATE INDEX chat_room_history ON control_plane.chat_room_messages(room_ref, created_at, ref);
CREATE INDEX chat_room_files ON control_plane.chat_room_messages(attachment_set_id) WHERE attachment_set_id IS NOT NULL;

CREATE TABLE control_plane.chat_room_dispatches (
    ref text PRIMARY KEY,
    organization_id uuid NOT NULL,
    room_ref text NOT NULL,
    message_ref text NOT NULL,
    agent_ref text NOT NULL,
    run_id uuid NOT NULL UNIQUE REFERENCES control_plane.runs(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY(organization_id,room_ref,message_ref)
        REFERENCES control_plane.chat_room_messages(organization_id,room_ref,ref) ON DELETE CASCADE,
    UNIQUE(message_ref,agent_ref)
);
CREATE INDEX chat_room_dispatch_history ON control_plane.chat_room_dispatches(room_ref, created_at, ref);

REVOKE ALL ON control_plane.chat_rooms, control_plane.chat_room_messages, control_plane.chat_room_dispatches FROM PUBLIC;
REVOKE UPDATE, DELETE ON control_plane.chat_rooms, control_plane.chat_room_messages, control_plane.chat_room_dispatches FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.chat_rooms, control_plane.chat_room_messages, control_plane.chat_room_dispatches TO control_plane_runtime;
GRANT UPDATE (user_refs,agent_refs,version,edit_key,edit_digest) ON control_plane.chat_rooms TO control_plane_runtime;

-- Открываем только конкретное вложение его автора, пока человек состоит в беседе.
-- Расширять права на результаты личных запусков и на другие редакции нельзя.
ALTER FUNCTION control_plane.private_file_allowed(uuid,uuid,uuid) RENAME TO private_file_origin_allowed;
-- +goose StatementBegin
CREATE FUNCTION control_plane.private_file_allowed(tenant uuid, actor uuid, file_id uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog, control_plane
AS $$
    SELECT control_plane.private_file_origin_allowed(tenant,actor,file_id) OR EXISTS (
        SELECT 1 FROM control_plane.artifact_heads h
        JOIN control_plane.artifact_revisions rev ON rev.artifact_id=h.id AND rev.id=h.current_revision_id
        JOIN control_plane.attachment_set_items i ON i.artifact_id=h.id AND i.artifact_revision=rev.revision
        JOIN control_plane.chat_room_messages m ON m.attachment_set_id=i.attachment_set_id AND m.author_id=h.created_by
        JOIN control_plane.chat_rooms room ON room.ref=m.room_ref AND room.organization_id=m.organization_id
        JOIN control_plane.subjects s ON s.id=actor AND s.organization_id=tenant AND s.ref=ANY(room.user_refs)
        WHERE h.organization_id=tenant AND h.id=file_id AND h.run_id IS NULL AND h.lifecycle_state='ACTIVE'
          AND room.organization_id=tenant AND room.project_id=h.project_id
          AND NOT EXISTS (SELECT FROM control_plane.artifact_revisions other WHERE other.artifact_id=h.id AND other.id<>rev.id)
          AND control_plane.chat_project_access(tenant,actor,h.project_id)
    )
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.private_file_allowed(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.private_file_allowed(uuid,uuid,uuid) TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Chat rooms preserve conversation history and are forward-only';
END $$;
-- +goose StatementEnd
