-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_workflow_rework_node() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,control_plane AS $$
DECLARE v_root record; v_parent record; v_valid boolean;
BEGIN
    IF TG_OP='DELETE' THEN
        IF OLD.workflow_rework_gate_id IS NOT NULL AND (NOT control_plane.project_purge_authorized() OR NOT EXISTS (
            SELECT 1 FROM control_plane.project_purge_targets target JOIN control_plane.project_purge_context context USING(transaction_id)
            WHERE target.transaction_id=pg_current_xact_id_if_assigned() AND context.backend_pid=pg_backend_pid()
                AND target.relation_id='control_plane.run_nodes'::regclass AND target.row_key=jsonb_build_array(OLD.id)
        )) THEN RAISE EXCEPTION 'workflow rework pin requires authorized purge' USING ERRCODE='23514'; END IF;
        RETURN OLD;
    END IF;
    IF TG_OP='UPDATE' THEN
        IF NEW.workflow_rework_gate_id IS DISTINCT FROM OLD.workflow_rework_gate_id THEN
            RAISE EXCEPTION 'workflow rework approval pin is immutable' USING ERRCODE='23514';
        END IF;
        IF NOT (OLD.materialization_state='PLANNED' AND NEW.materialization_state='MATERIALIZED') THEN RETURN NEW; END IF;
    END IF;
    SELECT root.state,root.started_at,root.workflow_exception,version.spec INTO v_root FROM control_plane.runs root
    JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
    WHERE root.organization_id=NEW.organization_id AND root.id=NEW.root_run_id AND root.id=root.root_run_id;
    IF NEW.workflow_rework_gate_id IS NOT NULL AND (v_root.spec->>'ReworkPolicy' IS DISTINCT FROM 'OWNER_APPROVED_UPSTREAM_V1'
        OR v_root.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1' OR NEW.workflow_business_attempt NOT BETWEEN 2 AND 4) THEN
        RAISE EXCEPTION 'workflow rework pin requires the explicit published profile' USING ERRCODE='23514';
    END IF;
    IF NEW.workflow_business_attempt=0 OR v_root.spec->>'ReworkPolicy' IS DISTINCT FROM 'OWNER_APPROVED_UPSTREAM_V1' THEN RETURN NEW; END IF;
    IF v_root.state IS DISTINCT FROM 'RUNNING' AND v_root.state IS DISTINCT FROM 'WAITING_HUMAN' THEN
        IF v_root.state IS DISTINCT FROM 'QUEUED' OR TG_OP<>'UPDATE' THEN
            RAISE EXCEPTION 'workflow rework requires an active root' USING ERRCODE='23514';
        END IF;
        -- Корень ещё ожидает первой аренды. Разрешено только назначение независимого шага исходного плана.
        IF v_root.started_at IS NOT NULL OR v_root.workflow_exception IS NOT NULL
           OR v_root.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1'
           OR OLD.state IS DISTINCT FROM 'PLANNED' OR OLD.workflow_business_attempt IS DISTINCT FROM 0 OR OLD.turn_id IS NOT NULL
           OR NEW.state IS DISTINCT FROM 'QUEUED' OR NEW.workflow_business_attempt IS DISTINCT FROM 1
           OR NEW.attempt IS DISTINCT FROM 1 OR NEW.workflow_step_origin_node_id IS NOT NULL
           OR NEW.workflow_rework_gate_id IS NOT NULL OR NEW.workflow_inputs IS DISTINCT FROM '[]'::jsonb
           OR NOT EXISTS (
               SELECT 1 FROM jsonb_array_elements(v_root.spec->'Steps') step(value)
               WHERE step.value->>'Key'=NEW.workflow_step_key
                 AND COALESCE(NULLIF(step.value->'DependsOn','null'::jsonb),'[]'::jsonb)='[]'::jsonb
           ) THEN
            RAISE EXCEPTION 'queued workflow requires an unassigned initial step' USING ERRCODE='23514';
        END IF;
    END IF;
    IF NEW.attempt>1 THEN
        SELECT node.workflow_rework_gate_id,node.workflow_inputs INTO v_parent FROM control_plane.run_nodes node
        WHERE node.id=NEW.parent_node_id AND node.organization_id=NEW.organization_id AND node.root_run_id=NEW.root_run_id
            AND node.run_id=NEW.run_id AND node.agent_id=NEW.agent_id AND node.workflow_step_key=NEW.workflow_step_key
            AND node.workflow_business_attempt=NEW.workflow_business_attempt AND node.attempt=NEW.attempt-1
            AND node.state='SUCCEEDED' AND node.workflow_captured_artifacts IS NOT NULL;
        IF NOT FOUND OR NEW.workflow_rework_gate_id IS DISTINCT FROM v_parent.workflow_rework_gate_id
            OR NEW.workflow_inputs IS DISTINCT FROM v_parent.workflow_inputs THEN
            RAISE EXCEPTION 'workflow continuation must inherit exact rework pins' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.workflow_inputs IS DISTINCT FROM control_plane.workflow_effective_inputs(NEW.organization_id,NEW.root_run_id,NEW.workflow_step_key) THEN
        RAISE EXCEPTION 'workflow fresh execution requires current accepted inputs' USING ERRCODE='23514';
    END IF;
    IF NEW.workflow_rework_gate_id IS NULL THEN RETURN NEW; END IF;
    SELECT EXISTS(SELECT 1 FROM control_plane.runs root
        CROSS JOIN LATERAL jsonb_array_elements(root.workflow_exception_history) episode(value)
        JOIN control_plane.owner_gates gate ON gate.id=NEW.workflow_rework_gate_id AND gate.id::text=episode.value->>'gateId'
            AND gate.ref=episode.value->>'gateRef' AND gate.organization_id=NEW.organization_id AND gate.root_run_id=NEW.root_run_id
            AND gate.project_id=root.project_id AND gate.integration_invocation_id IS NULL AND gate.state='APPROVED' AND gate.decision='APPROVE'
        CROSS JOIN LATERAL jsonb_array_elements((episode.value->'reworkPlan'->'targets')||(episode.value->'reworkPlan'->'rechecks')) member(value)
        WHERE root.organization_id=NEW.organization_id AND root.id=NEW.root_run_id
            AND episode.value->>'kind'='UPSTREAM_REWORK' AND episode.value->>'state' IN ('WAITING_OWNER','RECOVERED')
            AND COALESCE(episode.value->'reworkPlan'->>'blockReason','')=''
            AND member.value->>'stepKey'=NEW.workflow_step_key AND member.value->>'originNodeId'=NEW.workflow_step_origin_node_id::text
            AND member.value->'nextAttempt'=to_jsonb(NEW.workflow_business_attempt)
            AND member.value->'previousAttempt'=to_jsonb(NEW.workflow_business_attempt-1)) INTO v_valid;
    IF NOT v_valid THEN
        -- Обычный business retry наследует context pin, но его authority остаётся новым ordinary recovery Gate.
        SELECT EXISTS(SELECT 1 FROM control_plane.run_nodes previous
            JOIN control_plane.owner_gates recovery ON recovery.id::text=v_root.workflow_exception->>'gateId'
                AND recovery.organization_id=NEW.organization_id AND recovery.root_run_id=NEW.root_run_id
                AND recovery.integration_invocation_id IS NULL AND recovery.state='APPROVED' AND recovery.decision='APPROVE'
            WHERE previous.organization_id=NEW.organization_id AND previous.root_run_id=NEW.root_run_id
                AND COALESCE(previous.workflow_step_origin_node_id,previous.id)=NEW.workflow_step_origin_node_id
                AND previous.id::text=v_root.workflow_exception->>'finalNodeId'
                AND previous.workflow_business_attempt=NEW.workflow_business_attempt-1
                AND previous.workflow_rework_gate_id=NEW.workflow_rework_gate_id AND previous.workflow_inputs=NEW.workflow_inputs
                AND v_root.workflow_exception->>'state'='WAITING_OWNER' AND NOT v_root.workflow_exception ? 'kind'
                AND v_root.workflow_exception->>'stepKey'=NEW.workflow_step_key
                AND v_root.workflow_exception->'attempt'=to_jsonb(NEW.workflow_business_attempt-1)) INTO v_valid;
    END IF;
    IF NOT v_valid THEN RAISE EXCEPTION 'workflow rework approval does not cover the execution' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'workflow queued initial step migration is forward-only';
END $$;
-- +goose StatementEnd
