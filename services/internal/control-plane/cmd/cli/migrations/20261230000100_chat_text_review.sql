-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';

-- Включение только по явной привязке к сотруднику. Возможность запросить
-- решение не даёт сотруднику возможности принять решение за человека.
INSERT INTO control_plane.platform_capabilities(stable_key,name,description,risk)
VALUES ('platform.gate.request','i18n:CAPABILITY_GATE_REQUEST_NAME','i18n:CAPABILITY_GATE_REQUEST_DESCRIPTION','LOW');

ALTER TABLE control_plane.owner_gates ADD COLUMN text_review jsonb,
    ADD CONSTRAINT owner_gates_text_review_check CHECK (text_review IS NULL OR (
        scope_kind='PROJECT' AND project_id IS NOT NULL AND integration_invocation_id IS NULL
        AND kubernetes_child_id IS NULL AND expires_at IS NULL
        AND allowed_decisions=ARRAY['APPROVE','REQUEST_CHANGES','REJECT']::text[]
        AND jsonb_typeof(text_review)='object'
        AND text_review ?& ARRAY['requestTurnRef','sourceTurnRef','sourceMessageRef','revision','firstLine','lastLine','sha256','markdown']
        AND octet_length(text_review->>'markdown') BETWEEN 1 AND 65536
        AND text_review->>'sha256' ~ '^[0-9a-f]{64}$'
    ));
CREATE UNIQUE INDEX owner_gates_one_text_review_per_turn
    ON control_plane.owner_gates(organization_id,root_run_id,(text_review->>'requestTurnRef'))
    WHERE text_review IS NOT NULL;
RESET ROLE;

-- +goose Down
-- Удаление подтверждённых редакций разрушит историю решений.
SELECT 1;
