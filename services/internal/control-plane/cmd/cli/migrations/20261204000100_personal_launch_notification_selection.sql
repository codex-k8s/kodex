-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Прежние запуски сохраняют автоматическую личную доставку при наличии подписки.
ALTER TABLE control_plane.runs
 ADD COLUMN notification_personal_explicit boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT run_personal_notification_selection_check
  CHECK (NOT notification_personal_explicit OR notification_channels IS NOT NULL);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_run_notification_channels() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $guard$
BEGIN
 IF (OLD.notification_channels,OLD.notification_personal_explicit)
  IS DISTINCT FROM (NEW.notification_channels,NEW.notification_personal_explicit) THEN
  RAISE EXCEPTION 'Run notification choice is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $guard$;
-- +goose StatementEnd
DROP TRIGGER run_notification_channels_immutable ON control_plane.runs;
CREATE TRIGGER run_notification_channels_immutable
 BEFORE UPDATE OF notification_channels,notification_personal_explicit ON control_plane.runs
 FOR EACH ROW EXECUTE FUNCTION control_plane.guard_run_notification_channels();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.telegram_subscription_eligible(subscription_id uuid,run_id uuid,gate_id uuid,event_type text)
RETURNS boolean LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $eligible$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.telegram_subscriptions subscription
  JOIN control_plane.runs run ON run.id=run_id AND run.organization_id=subscription.organization_id
   AND run.project_id=subscription.project_id AND run.id=run.root_run_id
  LEFT JOIN control_plane.owner_gates gate ON gate.id=gate_id AND gate.organization_id=subscription.organization_id
   AND gate.project_id=subscription.project_id AND gate.root_run_id=run.id
  WHERE subscription.id=subscription_id AND control_plane.telegram_subscription_current(subscription.id)
   AND (subscription.expires_at IS NULL OR subscription.expires_at>clock_timestamp())
   AND (subscription.max_effects IS NULL OR subscription.used_effects<subscription.max_effects)
   AND event_type=ANY(subscription.event_types)
   AND CASE WHEN subscription.personal_subject_id IS NOT NULL THEN
     run.initiated_by=subscription.personal_subject_id AND (NOT run.notification_personal_explicit
      OR run.notification_channels @>
       jsonb_build_array(jsonb_build_object('ref',subscription.ref,'scopeDigest',subscription.scope_digest)))
    ELSE run.notification_channels IS NULL OR run.notification_channels @>
     jsonb_build_array(jsonb_build_object('ref',subscription.ref,'scopeDigest',subscription.scope_digest))
    END
   AND ((event_type='FINISHED' AND gate_id IS NULL AND run.state='SUCCEEDED')
    OR (event_type='FAILED' AND gate_id IS NULL AND run.state='FAILED')
    OR (event_type='HUMAN_GATE' AND gate.state='OPEN' AND run.state NOT IN ('SUCCEEDED','FAILED','CANCELLED','CANCELLING')))
   AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
    WHERE target.organization_id=run.organization_id AND target.kind='RUN' AND target.id=run.id
     AND control_plane.catalog_resource_visible(run.organization_id,subscription.approved_by,'run.view',target.kind,
      target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp()))
 );
$eligible$;
-- +goose StatementEnd
RESET ROLE;
