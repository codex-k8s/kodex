-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Владелец выпуска и его исходников совпадает с владельцем исходного вызова.
-- Существующие внешние ключи, RLS и граф удаления проекта не расширяются.
-- Открытой проекцией остаётся только штатная квитанция вызова.
ALTER TABLE control_plane.integration_invocations
  ADD COLUMN application_source bytea,
  ADD COLUMN application_input jsonb,
  ADD COLUMN application_state text,
  ADD COLUMN application_version bigint,
  ADD COLUMN application_generation bigint,
  ADD COLUMN application_lease jsonb,
  ADD COLUMN application_deadline timestamptz,
  ADD COLUMN application_evidence jsonb,
  ADD CONSTRAINT application_release_shape CHECK (
    (application_state IS NULL AND application_source IS NULL AND application_input IS NULL
      AND application_version IS NULL AND application_generation IS NULL
      AND application_lease IS NULL AND application_deadline IS NULL AND application_evidence IS NULL)
    OR (
      operation='application.build' AND resource_kind='SSH_TARGET' AND ssh_compose_snapshot IS NOT NULL
      AND application_state IN ('BUILD_PENDING','BUILDING','ADMISSION_PENDING','ADMITTING',
        'PROMOTION_PENDING','PROMOTING','AUTHORIZED','READY','FAILED','REJECTED','CANCELLED','UNKNOWN')
      AND application_version>0 AND application_generation>=0
      AND jsonb_typeof(application_input)='object' AND octet_length(application_input::text)<=16384
      AND application_input->>'inputSha256' ~ '^[0-9a-f]{64}$'
      AND application_input->>'sourceSha256' ~ '^[0-9a-f]{64}$'
      AND application_input->>'recipeSha256' ~ '^[0-9a-f]{64}$'
      AND application_input->>'platform'='linux/amd64'
      AND application_input->>'mergedSha'=ssh_compose_snapshot->>'mergedSha'
      AND application_input->>'repository'=ssh_compose_snapshot->'target'->>'repository'
      AND application_input->>'targetRef'=ssh_compose_snapshot->'target'->>'ref'
      AND application_input->>'treeSha' ~ '^[0-9a-f]{40}$'
      AND jsonb_typeof(application_evidence)='object' AND octet_length(application_evidence::text)<=131072
      AND CASE WHEN application_state IN ('BUILD_PENDING','BUILDING') THEN
        octet_length(application_source)>0 AND octet_length(application_source)<=2097152
        AND encode(sha256(application_source),'hex')=application_input->>'sourceSha256'
      ELSE application_source IS NULL END
      AND CASE WHEN application_state IN ('BUILDING','ADMITTING','PROMOTING','AUTHORIZED') THEN
        jsonb_typeof(application_lease)='object' AND octet_length(application_lease::text)<=4096
        AND application_lease->>'fenceSha256' ~ '^[0-9a-f]{64}$'
        AND application_generation>0 AND application_deadline IS NOT NULL
        AND application_lease->>'workload'=CASE application_state
          WHEN 'BUILDING' THEN 'role-image-builder' WHEN 'ADMITTING' THEN 'image-admission'
          ELSE 'image-promotion' END
      ELSE application_lease IS NULL AND application_deadline IS NULL END
    ) IS TRUE
  );
CREATE INDEX application_release_queue ON control_plane.integration_invocations
  (organization_id,application_state,application_deadline,created_at,id)
  WHERE application_state IS NOT NULL;
CREATE UNIQUE INDEX application_release_intent ON control_plane.integration_invocations
  (organization_id,(application_input->>'inputSha256')) WHERE application_state IS NOT NULL;

-- +goose StatementBegin
CREATE FUNCTION control_plane.guard_application_release()
RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
  IF TG_OP='DELETE' THEN
    IF OLD.application_state NOT IN ('READY','FAILED','REJECTED','CANCELLED') THEN
      RAISE EXCEPTION 'unresolved application release cannot be purged';
    END IF;
    RETURN OLD;
  END IF;
  IF TG_OP='INSERT' THEN
    IF NEW.application_state IS NOT NULL THEN
      RAISE EXCEPTION 'application release requires an existing invocation';
    END IF;
    RETURN NEW;
  END IF;
  IF OLD.application_state IS NULL THEN
    IF NEW.application_state IS NOT NULL AND (
      NEW.application_state<>'BUILD_PENDING' OR NEW.application_version<>1 OR NEW.application_generation<>0
      OR OLD.state<>'RUNNING' OR OLD.operation<>'application.build' OR OLD.claimed_workload IS DISTINCT FROM 'integration-gateway'
      OR OLD.lease_expires_at IS NULL OR OLD.lease_expires_at<=clock_timestamp()
      OR OLD.ssh_compose_snapshot IS NULL OR NEW.application_evidence<>'{}'::jsonb) THEN
      RAISE EXCEPTION 'invalid initial application release';
    END IF;
    RETURN NEW;
  END IF;
  IF ROW(OLD.id,OLD.ref,OLD.organization_id,OLD.run_id,OLD.node_id,OLD.connection_id,OLD.grant_id,OLD.grant_version,
         OLD.operation,OLD.input_digest,OLD.effect_key,OLD.application_input)
     IS DISTINCT FROM
     ROW(NEW.id,NEW.ref,NEW.organization_id,NEW.run_id,NEW.node_id,NEW.connection_id,NEW.grant_id,NEW.grant_version,
         NEW.operation,NEW.input_digest,NEW.effect_key,NEW.application_input)
     OR (NEW.application_source IS NOT NULL AND OLD.application_source IS DISTINCT FROM NEW.application_source) THEN
    RAISE EXCEPTION 'application release origin is immutable';
  END IF;
  IF ROW(OLD.application_state,OLD.application_version,OLD.application_generation,OLD.application_lease,
         OLD.application_deadline,OLD.application_evidence) IS NOT DISTINCT FROM
     ROW(NEW.application_state,NEW.application_version,NEW.application_generation,NEW.application_lease,
         NEW.application_deadline,NEW.application_evidence) THEN
    RETURN NEW;
  END IF;
  IF OLD.application_state IN ('READY','FAILED','REJECTED','CANCELLED','UNKNOWN')
     OR NEW.application_version IS DISTINCT FROM OLD.application_version+1
     OR NEW.application_generation IS DISTINCT FROM OLD.application_generation+(
       CASE WHEN NEW.application_state IN ('BUILDING','ADMITTING','PROMOTING','AUTHORIZED')
              AND OLD.application_state<>NEW.application_state THEN 1 ELSE 0 END)
     OR NOT (NEW.application_state IN ('FAILED','CANCELLED','UNKNOWN')
       OR (OLD.application_state,NEW.application_state) IN (
         ('BUILD_PENDING','BUILDING'),('BUILDING','BUILDING'),('BUILDING','ADMISSION_PENDING'),
         ('ADMISSION_PENDING','ADMITTING'),('ADMITTING','ADMITTING'),('ADMITTING','REJECTED'),
         ('ADMITTING','PROMOTION_PENDING'),('PROMOTION_PENDING','PROMOTING'),
         ('PROMOTING','AUTHORIZED'),('AUTHORIZED','READY')))
     OR (OLD.application_state=NEW.application_state AND
         (OLD.application_lease IS DISTINCT FROM NEW.application_lease OR
          OLD.application_evidence IS DISTINCT FROM NEW.application_evidence OR
          OLD.application_deadline>=NEW.application_deadline)) THEN
    RAISE EXCEPTION 'invalid application release transition';
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER application_release_guard
  BEFORE INSERT OR UPDATE OR DELETE ON control_plane.integration_invocations
  FOR EACH ROW EXECUTE FUNCTION control_plane.guard_application_release();

-- Закрытие корня отзывает аренду в той же транзакции. Уже возможную запись
-- в registry нельзя считать отменённой до проверки фактического результата.
-- +goose StatementBegin
CREATE FUNCTION control_plane.close_root_application_releases()
RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
  UPDATE control_plane.integration_invocations i
     SET application_state=CASE WHEN i.application_state IN ('BUILDING','ADMITTING','AUTHORIZED')
                                THEN 'UNKNOWN' ELSE 'CANCELLED' END,
         application_source=NULL, application_lease=NULL, application_deadline=NULL,
         application_version=i.application_version+1
    FROM control_plane.runs r
   WHERE r.id=i.run_id AND r.organization_id=NEW.organization_id AND i.organization_id=NEW.organization_id
     AND r.root_run_id=NEW.id AND i.application_state IS NOT NULL
     AND i.application_state NOT IN ('READY','FAILED','REJECTED','CANCELLED','UNKNOWN');
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER application_release_root_terminal AFTER UPDATE OF state ON control_plane.runs
  FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.id=NEW.root_run_id
    AND NEW.state IN ('CANCELLING','CANCELLED','SUCCEEDED','FAILED'))
  EXECUTE FUNCTION control_plane.close_root_application_releases();
REVOKE ALL ON FUNCTION control_plane.guard_application_release(),control_plane.close_root_application_releases() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.guard_application_release(),control_plane.close_root_application_releases() TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'application release migration is forward only'; END $$;
-- +goose StatementEnd
