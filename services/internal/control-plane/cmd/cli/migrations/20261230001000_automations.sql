-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Черновик календаря не меняет опубликованное задание и не выдаётся планировщику.
ALTER TABLE control_plane.schedules
  ADD COLUMN draft jsonb CHECK (jsonb_typeof(draft)='object' AND octet_length(draft::text)<=524288);

-- Один проект владеет всеми версиями правила. Ключи и пароли в определение не входят.
CREATE TABLE control_plane.automation_rules (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  ref text UNIQUE NOT NULL CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 160),
  state text NOT NULL CHECK (state IN ('DRAFT','ACTIVE','PAUSED','ARCHIVED')),
  version bigint NOT NULL DEFAULT 1 CHECK (version>0),
  draft jsonb CHECK (jsonb_typeof(draft)='object' AND octet_length(draft::text)<=524288),
  current_revision bigint,
  endpoint_ref text UNIQUE CHECK (endpoint_ref ~ '^[A-Za-z0-9_-]{22,96}$'),
  signing_key jsonb CHECK (jsonb_typeof(signing_key)='object' AND octet_length(signing_key::text)<=2048),
  created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  UNIQUE (id,organization_id,project_id),
  CONSTRAINT automation_owner FOREIGN KEY(project_id,organization_id)
    REFERENCES control_plane.projects(id,organization_id) ON DELETE CASCADE,
  CHECK ((endpoint_ref IS NULL)=(signing_key IS NULL)),
  CHECK (state NOT IN ('ACTIVE','PAUSED') OR current_revision IS NOT NULL),
  CHECK (state<>'DRAFT' OR (current_revision IS NULL AND draft IS NOT NULL))
);
CREATE INDEX automation_project ON control_plane.automation_rules(organization_id,project_id,state,id);

CREATE TABLE control_plane.automation_revisions (
  rule_id uuid NOT NULL,
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  revision bigint NOT NULL CHECK (revision>0),
  created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  source_kind text NOT NULL CHECK (source_kind IN ('WEBHOOK','RUN_FINISHED')),
  source_type text,
  source_ref text,
  source_version bigint,
  definition jsonb NOT NULL CHECK (jsonb_typeof(definition)='object' AND octet_length(definition::text)<=524288),
  digest text NOT NULL CHECK (digest ~ '^[a-f0-9]{64}$'),
  PRIMARY KEY(rule_id,revision),
  UNIQUE (rule_id,revision,organization_id,project_id),
  CONSTRAINT automation_revision_owner FOREIGN KEY(rule_id,organization_id,project_id)
    REFERENCES control_plane.automation_rules(id,organization_id,project_id) ON DELETE CASCADE,
  CHECK ((CASE WHEN source_kind='WEBHOOK' THEN source_type IS NULL AND source_ref IS NULL AND source_version IS NULL
          ELSE source_type IN ('AGENT','WORKFLOW') AND char_length(source_ref) BETWEEN 8 AND 96 AND source_version>0 END) IS TRUE)
);
CREATE INDEX automation_finished ON control_plane.automation_revisions(organization_id,project_id,source_type,source_ref,source_version)
  WHERE source_kind='RUN_FINISHED';
ALTER TABLE control_plane.automation_rules ADD CONSTRAINT automation_current
  FOREIGN KEY(id,current_revision) REFERENCES control_plane.automation_revisions(rule_id,revision)
  DEFERRABLE INITIALLY DEFERRED;

-- Версия подключения увеличивается и при отзыве. JSON содержит только дескрипторы материализованных ключей.
CREATE TABLE control_plane.automation_receivers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  ref text NOT NULL UNIQUE CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 160),
  version bigint NOT NULL DEFAULT 1 CHECK (version>0),
  enabled boolean NOT NULL,
  idempotent boolean NOT NULL,
  origin text NOT NULL CHECK (origin LIKE 'https://%' AND char_length(origin)<=280),
  path text NOT NULL CHECK (path LIKE '/%' AND char_length(path)<=1024),
  auth_scheme text NOT NULL CHECK (auth_scheme IN ('HMAC_SHA256','HMAC_SHA256_BEARER')),
  signing_key jsonb NOT NULL CHECK (jsonb_typeof(signing_key)='object' AND octet_length(signing_key::text)<=2048),
  bearer_key jsonb CHECK (jsonb_typeof(bearer_key)='object' AND octet_length(bearer_key::text)<=2048),
  created_by uuid NOT NULL,
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  UNIQUE (id,organization_id,project_id),
  CONSTRAINT automation_receiver_owner FOREIGN KEY(project_id,organization_id)
    REFERENCES control_plane.projects(id,organization_id) ON DELETE CASCADE,
  CHECK ((auth_scheme='HMAC_SHA256_BEARER')=(bearer_key IS NOT NULL))
);

-- Событие фиксируется с версией. Ключ отправителя уникален и после смены версии.
CREATE TABLE control_plane.automation_events (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  ref text NOT NULL UNIQUE CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  rule_id uuid NOT NULL,
  revision bigint NOT NULL,
  event_key text NOT NULL CHECK (char_length(event_key) BETWEEN 1 AND 192),
  event_type text NOT NULL CHECK (char_length(event_type) BETWEEN 1 AND 128),
  event_digest text NOT NULL CHECK (event_digest ~ '^[a-f0-9]{64}$'),
  state text NOT NULL CHECK (state IN ('PENDING','ROUTED','FILTERED','REJECTED','CANCELLED')),
  reason text NOT NULL DEFAULT '' CHECK (char_length(reason)<=96),
  version bigint NOT NULL DEFAULT 1 CHECK (version>0),
  initiated_by uuid NOT NULL,
  source_run_id uuid,
  source_run_version bigint,
  chain_id uuid NOT NULL,
  depth integer NOT NULL CHECK (depth BETWEEN 0 AND 8),
  input jsonb CHECK (jsonb_typeof(input)='object' AND octet_length(input::text)<=524288),
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  UNIQUE (rule_id,event_key),
  UNIQUE (id,organization_id,project_id),
  CONSTRAINT automation_event_owner FOREIGN KEY(rule_id,revision,organization_id,project_id)
    REFERENCES control_plane.automation_revisions(rule_id,revision,organization_id,project_id) ON DELETE CASCADE,
  CHECK ((source_run_id IS NULL)=(source_run_version IS NULL))
);
CREATE INDEX automation_pending ON control_plane.automation_events(organization_id,created_at,id) WHERE state='PENDING';
CREATE INDEX automation_history ON control_plane.automation_events(rule_id,created_at DESC,id DESC);
CREATE INDEX automation_lineage ON control_plane.automation_events(organization_id,project_id,chain_id);
CREATE INDEX automation_source ON control_plane.automation_events(organization_id,project_id,source_run_id) WHERE source_run_id IS NOT NULL;

CREATE TABLE control_plane.automation_actions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  ref text NOT NULL UNIQUE CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  event_id uuid NOT NULL,
  branch_key text NOT NULL CHECK (branch_key ~ '^[A-Za-z][A-Za-z0-9_-]{0,63}$'),
  target_type text NOT NULL CHECK (target_type IN ('AGENT','WORKFLOW','WEBHOOK')),
  target_ref text NOT NULL,
  target_version bigint NOT NULL CHECK (target_version>0),
  run_id uuid UNIQUE,
  receiver_id uuid,
  delivery_id text UNIQUE,
  input bytea CHECK (octet_length(input) BETWEEN 2 AND 2097152),
  input_digest text CHECK (input_digest ~ '^[a-f0-9]{64}$'),
  files jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(files)='array' AND octet_length(files::text)<=262144),
  state text NOT NULL CHECK (state IN ('SKIPPED','PENDING','QUEUED','CLAIMED','SENDING','STARTED','SUCCEEDED','FAILED',
                                      'UNKNOWN','RETRY_WAIT','CANCELLED','DEAD_LETTER','REJECTED')),
  reason text NOT NULL DEFAULT '' CHECK (char_length(reason)<=96),
  attempt integer NOT NULL DEFAULT 0 CHECK (attempt>=0),
  generation bigint NOT NULL DEFAULT 0 CHECK (generation>=0),
  version bigint NOT NULL DEFAULT 1 CHECK (version>0),
  next_attempt_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  UNIQUE(event_id,branch_key),
  UNIQUE(id,organization_id,project_id),
  CONSTRAINT automation_action_owner FOREIGN KEY(event_id,organization_id,project_id)
    REFERENCES control_plane.automation_events(id,organization_id,project_id) ON DELETE CASCADE,
  CONSTRAINT automation_receiver FOREIGN KEY(receiver_id,organization_id,project_id)
    REFERENCES control_plane.automation_receivers(id,organization_id,project_id) DEFERRABLE INITIALLY DEFERRED,
  CHECK ((input IS NULL OR input_digest=encode(sha256(input),'hex')) IS TRUE),
  CHECK (state NOT IN ('QUEUED','CLAIMED','SENDING','RETRY_WAIT') OR input IS NOT NULL),
  CHECK ((target_type='WEBHOOK' AND run_id IS NULL AND (state IN ('SKIPPED','REJECTED') OR (receiver_id IS NOT NULL AND delivery_id IS NOT NULL)))
     OR (target_type<>'WEBHOOK' AND receiver_id IS NULL AND delivery_id IS NULL AND state NOT IN ('CLAIMED','SENDING')))
);
CREATE INDEX automation_queue ON control_plane.automation_actions(organization_id,next_attempt_at,id)
  WHERE state IN ('PENDING','QUEUED','RETRY_WAIT','CLAIMED','SENDING');
CREATE TABLE control_plane.automation_attempts (
  action_id uuid NOT NULL,
  organization_id uuid NOT NULL,
  project_id uuid NOT NULL,
  generation bigint NOT NULL CHECK (generation>0),
  attempt integer NOT NULL CHECK (attempt>0),
  lease_ref text UNIQUE,
  fence_digest text CHECK (fence_digest ~ '^[a-f0-9]{64}$'),
  workload_instance text,
  expires_at timestamptz,
  started_at timestamptz,
  completed_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
  outcome text NOT NULL CHECK (outcome IN ('CLAIMED','SENDING','EXPIRED','UNKNOWN','DELIVERED','NOT_SENT','RATE_LIMITED',
                    'REJECTED','CANCELLED','STARTED','FAILED','SUCCEEDED')),
  http_status integer CHECK (http_status BETWEEN 0 AND 999),
  code text NOT NULL DEFAULT '' CHECK (char_length(code)<=96),
  receipt_digest text CHECK (receipt_digest ~ '^[a-f0-9]{64}$'),
  PRIMARY KEY(action_id,generation),
  CONSTRAINT automation_attempt_owner FOREIGN KEY(action_id,organization_id,project_id)
    REFERENCES control_plane.automation_actions(id,organization_id,project_id) ON DELETE CASCADE,
  CHECK (outcome NOT IN ('CLAIMED','SENDING') OR (expires_at IS NOT NULL AND lease_ref IS NOT NULL
     AND workload_instance IS NOT NULL AND fence_digest IS NOT NULL AND completed_at IS NULL)),
  CHECK ((outcome IN ('CLAIMED','SENDING','STARTED'))=(completed_at IS NULL))
);
CREATE UNIQUE INDEX automation_active_attempt ON control_plane.automation_attempts(action_id) WHERE completed_at IS NULL;
CREATE INDEX automation_expiry ON control_plane.automation_attempts(organization_id,expires_at) WHERE completed_at IS NULL;

-- Старые запуски не порождают ретроспективных отправок. Номер из актуальной
-- карточки сотрудника нельзя подставить вместо закреплённого при старте.
ALTER TABLE control_plane.runs ADD COLUMN automation_target_version bigint;
-- +goose StatementBegin
CREATE FUNCTION control_plane.pin_automation_run_target() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
  NEW.automation_target_version:=NULL;
  IF NEW.target_type='WORKFLOW' THEN
    SELECT version_number INTO NEW.automation_target_version
      FROM control_plane.workflow_versions WHERE id=NEW.workflow_version_id;
  ELSIF NEW.target_type='AGENT' THEN
    SELECT version INTO NEW.automation_target_version FROM control_plane.agents
      WHERE organization_id=NEW.organization_id AND project_id=NEW.project_id
        AND ref=NEW.target_ref AND system_key IS NULL;
  END IF;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER pin_automation_run_target BEFORE INSERT ON control_plane.runs
  FOR EACH ROW EXECUTE FUNCTION control_plane.pin_automation_run_target();

-- Постановка в очередь и завершение родительского запуска — одна транзакция.
-- Поля, файлы и право передачи проверяются отдельно до подготовки каждой ветки.
-- +goose StatementBegin
CREATE FUNCTION control_plane.capture_automation_result() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE
  chain uuid;
  level integer;
BEGIN
  IF NEW.id IS DISTINCT FROM NEW.root_run_id OR NEW.parent_run_id IS NOT NULL
     OR NEW.automation_target_version IS NULL OR NEW.initiated_by IS NULL THEN
    RETURN NEW;
  END IF;
  WITH finished AS (
    UPDATE control_plane.automation_actions a
    SET state=NEW.state,reason=NEW.state,version=a.version+1,updated_at=clock_timestamp()
    FROM control_plane.automation_events e
    WHERE a.organization_id=NEW.organization_id AND a.project_id=NEW.project_id
      AND a.run_id=NEW.id AND a.state='STARTED' AND e.id=a.event_id
    RETURNING a.id,a.generation,e.chain_id,e.depth
  ), recorded AS (
    UPDATE control_plane.automation_attempts t SET outcome=NEW.state,completed_at=clock_timestamp()
    FROM finished f WHERE t.action_id=f.id AND t.generation=f.generation AND t.outcome='STARTED'
  )
  SELECT chain_id,depth+1 INTO chain,level FROM finished;

  INSERT INTO control_plane.automation_events
    (ref,organization_id,project_id,rule_id,revision,event_key,event_type,event_digest,state,reason,
     initiated_by,source_run_id,source_run_version,chain_id,depth)
  SELECT 'aev_'||replace(gen_random_uuid()::text,'-',''),v.organization_id,v.project_id,v.rule_id,
         v.revision,'run_'||NEW.id::text,NEW.state,
         encode(sha256(convert_to(NEW.id::text||':'||NEW.version::text||':'||NEW.state,'UTF8')),'hex'),
         CASE WHEN level>8 THEN 'REJECTED' ELSE 'PENDING' END,
         CASE WHEN level>8 THEN 'DEPTH_LIMIT' ELSE '' END,
         NEW.initiated_by,NEW.id,NEW.version,coalesce(chain,NEW.id),least(coalesce(level,0),8)
  FROM control_plane.automation_revisions v
  JOIN control_plane.automation_rules r ON r.id=v.rule_id AND r.current_revision=v.revision
  JOIN control_plane.projects p ON p.id=v.project_id AND p.organization_id=v.organization_id
  WHERE v.organization_id=NEW.organization_id AND v.project_id=NEW.project_id
    AND v.source_kind='RUN_FINISHED' AND v.source_type=NEW.target_type AND v.source_ref=NEW.target_ref
    AND v.source_version=NEW.automation_target_version AND r.state='ACTIVE' AND p.lifecycle='ACTIVE'
  ON CONFLICT(rule_id,event_key) DO NOTHING;
  RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER capture_automation_result AFTER UPDATE OF state ON control_plane.runs
  FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.state IN ('SUCCEEDED','FAILED','CANCELLED'))
  EXECUTE FUNCTION control_plane.capture_automation_result();
REVOKE ALL ON FUNCTION control_plane.pin_automation_run_target(),control_plane.capture_automation_result() FROM PUBLIC;
REVOKE ALL ON control_plane.automation_rules,control_plane.automation_revisions,control_plane.automation_receivers,
    control_plane.automation_events,control_plane.automation_actions,control_plane.automation_attempts FROM control_plane_runtime;
GRANT SELECT,INSERT ON control_plane.automation_revisions TO control_plane_runtime;
GRANT SELECT,INSERT ON control_plane.automation_rules,control_plane.automation_receivers,
    control_plane.automation_events,control_plane.automation_actions,control_plane.automation_attempts TO control_plane_runtime;
GRANT UPDATE(name,state,version,draft,current_revision,endpoint_ref,signing_key,updated_at)
  ON control_plane.automation_rules TO control_plane_runtime;
GRANT UPDATE(name,version,enabled,idempotent,origin,path,auth_scheme,signing_key,bearer_key,updated_at)
  ON control_plane.automation_receivers TO control_plane_runtime;
GRANT UPDATE(state,reason,version,updated_at,input)
  ON control_plane.automation_events TO control_plane_runtime;
GRANT UPDATE(run_id,input,state,reason,attempt,generation,version,next_attempt_at,updated_at)
  ON control_plane.automation_actions TO control_plane_runtime;
GRANT UPDATE(started_at,completed_at,outcome,http_status,code,receipt_digest)
  ON control_plane.automation_attempts TO control_plane_runtime;

-- Меняются только две контрольные суммы графа и число рёбер и узлов.
-- Сохраняются проверки границ установки и отложенных внешних ключей.
-- +goose StatementBegin
DO $graph$
DECLARE
    target constant regprocedure := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    original text;
    definition text;
    attributes jsonb;
    repaired text;
BEGIN
    SELECT p.prosrc, pg_get_functiondef(p.oid), to_jsonb(p)-'prosrc'
      INTO STRICT original, definition, attributes FROM pg_proc p WHERE p.oid=target;
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> 'fd524beab05236695371e8edf697287137b572056a38d7b4d883e4f66e9a3254' THEN
        RAISE EXCEPTION 'Unexpected project purge predecessor';
    END IF;
    repaired := replace(replace(original,
        'IF v_nodes <> 158 OR v_node_fingerprint <> ''582917772831c9b6edf4cb843c21a186'' THEN',
        'IF v_nodes <> 164 OR v_node_fingerprint <> ''279cf4d5fc08b4e897428cf1eab3422b'' THEN'),
        'IF v_edges <> 406 OR v_edge_fingerprint <> ''91c807ff5899c14d030a40c8785c7758'' THEN',
        'IF v_edges <> 414 OR v_edge_fingerprint <> ''d7cdf7dfcb05b85e8028973d47145173'' THEN');
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || substr(repaired, position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired),
            position('    v_transaction_id := pg_current_xact_id();' IN repaired)-position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired))
            || 'END $verify$';
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Automation purge replacement mismatch';
    END IF;
END $graph$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Automation migration is forward-only';
END $$;
-- +goose StatementEnd
