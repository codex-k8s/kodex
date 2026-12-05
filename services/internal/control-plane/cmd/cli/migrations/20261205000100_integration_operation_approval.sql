-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.integration_connections
    ADD COLUMN approval_minimum_policies jsonb NOT NULL DEFAULT '{}'::jsonb,
    ADD CONSTRAINT integration_connection_approval_minimum_policies CHECK (
        jsonb_typeof(approval_minimum_policies) = 'object'
        AND octet_length(approval_minimum_policies::text) <= 65536
        AND NOT jsonb_path_exists(approval_minimum_policies,
            '$.* ? (@.type() != "string" || (@ != "NONE" && @ != "HUMAN_SCOPED" && @ != "HUMAN_EACH_EFFECT"))')
    );

CREATE FUNCTION control_plane.integration_approval_policy_meets_minimum(selected text, minimum text) RETURNS boolean
LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, control_plane AS $$
    SELECT CASE COALESCE(minimum, 'NONE')
        WHEN 'NONE' THEN selected IN ('NONE', 'HUMAN_SCOPED', 'HUMAN_EACH_EFFECT')
        WHEN 'HUMAN_SCOPED' THEN selected IN ('HUMAN_SCOPED', 'HUMAN_EACH_EFFECT')
        WHEN 'HUMAN_EACH_EFFECT' THEN selected = 'HUMAN_EACH_EFFECT'
        ELSE false
    END
$$;
REVOKE ALL ON FUNCTION control_plane.integration_approval_policy_meets_minimum(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.integration_approval_policy_meets_minimum(text, text) TO control_plane_runtime;

-- Защищает включение существующего разрешения и запись из предыдущей версии
-- Control Plane. Владелец меняет минимум под эксклюзивной блокировкой той же строки.
-- +goose StatementBegin
CREATE FUNCTION control_plane.guard_integration_grant_approval_minimum() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, control_plane AS $$
DECLARE
    minimum text;
BEGIN
    IF NOT NEW.enabled THEN
        RETURN NEW;
    END IF;
    SELECT connection.approval_minimum_policies ->> NEW.capability_key
      INTO minimum
      FROM control_plane.integration_connections connection
     WHERE connection.organization_id = NEW.organization_id
       AND connection.id = NEW.connection_id
       FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'integration grant connection does not belong to this organization' USING ERRCODE = '23503';
    END IF;
    IF minimum IS NOT NULL AND NOT control_plane.integration_approval_policy_meets_minimum(NEW.approval_policy, minimum) THEN
        RAISE EXCEPTION 'integration grant approval policy is below the connection minimum' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.guard_integration_grant_approval_minimum() FROM PUBLIC;
CREATE TRIGGER integration_grant_approval_minimum_guard
    BEFORE INSERT OR UPDATE OF enabled, approval_policy, capability_key, connection_id, organization_id
    ON control_plane.integration_grants
    FOR EACH ROW EXECUTE FUNCTION control_plane.guard_integration_grant_approval_minimum();

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'integration operation approval schema is forward-only';
END $$;
-- +goose StatementEnd
