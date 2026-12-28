import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { bootstrapDigests, bootstrapSpecification, publishedState, verifyPublishedState, requireIdle } from './runner-policy-model.mjs';
const query = readFileSync(new URL('./runner-policy-readback.sql', import.meta.url), 'utf8');
const diagnosticQuery = readFileSync(new URL('./runner-pending-promotions-readback.sql', import.meta.url), 'utf8');
const adapter = new URL('../../services/internal/control-plane/internal/repository/postgres/platform/sql/', import.meta.url);
test('all canonical recipe writers are monotonic; native request/claim cannot resurrect predecessor', () => {
  const names = ['role_images_update_recipe.sql','role_images_change_recipe_state.sql','role_images_refresh_recipe_policy.sql','role_images_activate_artifact.sql','runtime_configuration__activate_system_image.sql','runtime_configuration__materialize_system_image.sql'];
  const writers = readdirSync(adapter).filter(name => /UPDATE\s+control_plane\.role_image_recipes\b/.test(readFileSync(new URL(name, adapter), 'utf8')) || name === 'runtime_configuration__materialize_system_image.sql');
  assert.deepEqual(writers.sort(), names.sort());
  for (const name of names) {
    const sql = readFileSync(new URL(name, adapter), 'utf8');
    assert.match(sql, /(?:recipe\.|control_plane\.role_image_recipes\.)?version \+ 1/, name);
    const assignments = /\bSET\b([\s\S]*?)(?:\bWHERE\b|\bFROM\b)/.exec(sql)?.[1];assert.ok(assignments,name);
    assert.doesNotMatch(assignments, /(?:version|generation)\s*=\s*(?:EXCLUDED|@|\$\d)|(?:version|generation)\s*-\s*1/i, name);
    if (name === 'role_images_update_recipe.sql') assert.match(assignments,/generation = generation \+ 1/);
    else if (name === 'role_images_change_recipe_state.sql') assert.match(assignments,/generation = CASE WHEN \$3 = 'ACTIVE' THEN generation \+ 1 ELSE generation END/);
    else if (name === 'runtime_configuration__materialize_system_image.sql') assert.match(assignments,/generation = control_plane\.role_image_recipes\.generation \+ 1/);
    else assert.doesNotMatch(assignments,/\bgeneration\s*=/);
  }
  const claim = readFileSync(new URL('role_images_claim_promotion_candidate.sql', adapter), 'utf8');
  for (const pin of ['version', 'generation']) assert.ok(claim.includes(`recipe.${pin} = artifact.recipe_${pin}`));
  const request = readFileSync(new URL('../../services/internal/control-plane/internal/repository/postgres/platform/role_images_promotions.go', import.meta.url), 'utf8');
  assert.match(request, /artifact\.Artifact\.RecipeVersion == recipe\.Recipe\.Version/);
  assert.match(request, /artifact\.Artifact\.RecipeGeneration == recipe\.Recipe\.Generation/);
});
test('counter remains read-only, pin-complete and failclosed for effect-bearing/unknown promotion', () => {
  const body = query.replace(/--[^\n]*/g, '');
  assert.match(body, /BEGIN TRANSACTION READ ONLY/);assert.match(body, /statement_timeout = '10s'/);
  assert.doesNotMatch(body, /\b(?:UPDATE|INSERT|DELETE|ALTER|CREATE|DROP|GRANT|REVOKE)\b/i);
  assert.match(body, /COALESCE\([\s\S]*false\) AS superseded_unrequested/);
  assert.match(body, /recipe\.version > artifact\.recipe_version AND recipe\.generation > artifact\.recipe_generation/);
  assert.match(body, /artifact\.admission_state = 'ACCEPTED' AND artifact\.promotion_state = 'PENDING'/);
  assert.match(body, /artifact\.promotion_state IN \('CLAIMED', 'AUTHORIZED'\)/);
  assert.match(body, /artifact\.admission_state IS NULL OR artifact\.admission_state NOT IN \('PENDING', 'CLAIMED', 'ACCEPTED', 'REJECTED', 'FAILED'\)/);
  assert.match(body, /artifact\.promotion_state IS NULL OR artifact\.promotion_state NOT IN \('PENDING', 'CLAIMED', 'AUTHORIZED', 'PROMOTED', 'REJECTED'\)/);
  assert.match(body, /'supersededUnrequestedPromotions', \(SELECT count\(\*\) FROM promotion_candidates WHERE superseded_unrequested\)/);
});
// Сверяем и смежные профили на том же снимке владельца. Решение человека
// может возобновить WAITING_HUMAN, даже когда нет ни одной текущей аренды.
function verifyRuntimeAdmission(sql) {
  const sources = [query, ...['./worker-grant-readback.sql', '../dev/supply-chain-owner-readback.sql']
    .map(name => readFileSync(new URL(name, import.meta.url), 'utf8'))];
  sql(`CREATE TABLE control_plane.worker_grant_high_watermarks(
      workload_id text, credential_generation bigint, revision bigint, updated_at timestamptz);
    CREATE TABLE control_plane.worker_grant_instance_high_watermarks(
      workload_id text, instance_id text, credential_generation bigint, revision bigint, expires_at timestamptz, updated_at timestamptz);`);
  const scenarios = [
    ["INSERT INTO control_plane.runs VALUES ('WAITING_HUMAN')", 1, 0],
    ["INSERT INTO control_plane.runs VALUES ('QUEUED'),('RUNNING'),('CANCELLING')", 3, 0],
    ["INSERT INTO control_plane.runtime_leases VALUES ('CLAIMED')", 0, 1],
    [`INSERT INTO control_plane.runs VALUES ('UNKNOWN'),(NULL);
      INSERT INTO control_plane.runtime_leases VALUES ('UNKNOWN'),(NULL)`, 2, 2],
    [`INSERT INTO control_plane.runs VALUES ('SUCCEEDED'),('CANCELLED'),('FAILED');
      INSERT INTO control_plane.runtime_leases VALUES ('COMPLETED'),('CANCELLED'),('EXPIRED')`, 0, 0],
  ];
  const reset = 'TRUNCATE control_plane.runs, control_plane.runtime_leases;';
  for (const [seed, runs, leases] of scenarios) {
    const rows = sql([reset, seed + ';', ...sources].join('\n')).trim().split('\n').map(line => JSON.parse(line));
    assert.equal(rows.length, sources.length);
    for (const row of rows) {
      assert.equal(row.activeRuntimeRuns, runs, seed);
      assert.equal(row.claimedRuntimeLeases, leases, seed);
    }
    if (runs || leases) assert.throws(() => requireIdle(rows[0]), /FRESH_IDLE_OWNER_STATE_REQUIRED/);
    else requireIdle(rows[0]);
  }
  sql(reset);
}

const image = 'docker.io/library/postgres:18.3-alpine3.23@sha256:54451ecb8ab38c24c3ec123f2fd501303a3a1856a5c66e98cecf2460d5e1e9d7';
function publication(n) {
  const digest = 'sha256:' + String(n).repeat(64);
  return {nodeReadbackImage:'pull.example.invalid/kodex/agent-runner@'+digest, trustedRoleBaseDigest:digest,
    roleRuntimeContractSHA256:String(n+2).repeat(64), policyRevision:String(24+n), policySHA256:String(n+4).repeat(64)};
}

function assistantFixture(n) {
  const data = publication(n), proof = bootstrapDigests(data);
  const spec = bootstrapSpecification(data), imageRef=data.nodeReadbackImage, manifest=data.trustedRoleBaseDigest;
  return `BEGIN;
INSERT INTO control_plane.role_image_recipes(id,role_definition_id,name,active_image_artifact_id,specification,
  version,generation,spec_sha256,policy_revision,policy_sha256,role_runtime_contract_revision,role_runtime_contract_sha256)
VALUES('system','assistant-role','i18n:SYSTEM_BASE_ROLE_IMAGE','system-${n}','${spec}',${2*n},${n},
  '${proof.spec}',${proof.revision},'${proof.policy}',5,'${proof.contract}')
ON CONFLICT(id) DO UPDATE SET active_image_artifact_id=excluded.active_image_artifact_id, specification=excluded.specification,
  version=excluded.version,generation=excluded.generation,spec_sha256=excluded.spec_sha256,policy_revision=excluded.policy_revision,
  policy_sha256=excluded.policy_sha256,role_runtime_contract_sha256=excluded.role_runtime_contract_sha256;
INSERT INTO control_plane.image_builds(id,recipe_id,version,recipe_version,recipe_generation,spec_sha256,
  specification,manifest_digest,staging_reference,provenance_sha256,immutable_build_sha256)
VALUES('build-${n}','system',1,${2*n-1},${n},'${proof.spec}','${spec}','${manifest}','${imageRef}','${proof.provenance}','${proof.build}');
INSERT INTO control_plane.image_artifacts(id,recipe_id,build_id,version,recipe_version,recipe_generation,build_version,spec_sha256,
  specification,manifest_digest,staging_reference,provenance_sha256,immutable_build_sha256,promotion_state,promoted_reference,
  policy_revision,policy_sha256,role_runtime_contract_revision,role_runtime_contract_sha256,signature_identity,signature_sha256,
  sbom_sha256,vulnerability_evidence_sha256,admission_receipt_sha256,admission_receipt_oci_manifest_digest,promotion_readback_sha256,promoted_at)
VALUES('system-${n}','system','build-${n}',1,${2*n-1},${n},1,'${proof.spec}','${spec}','${manifest}','${imageRef}',
  '${proof.provenance}','${proof.build}','PROMOTED','${imageRef}',${proof.revision},'${proof.policy}',5,'${proof.contract}',
  'platform-owned-bootstrap','${proof.evidence}','${proof.evidence}','${proof.evidence}','${proof.evidence}','${manifest}',
  '${proof.evidence}',clock_timestamp());
INSERT INTO control_plane.runtime_environment_versions VALUES('v${n}','org','env',${n},'v${n-1}','system-${n}','actor');
UPDATE control_plane.runtime_environment_sets SET current_version_id='v${n}' WHERE id='env';
INSERT INTO control_plane.audit_events VALUES('actor','agent','org','system_assistant.runtime_environment_reconciled',
  'SUCCEEDED','RUNTIME_ENVIRONMENT','env-ref','bootstrap');
${projectFixtures(n)}
COMMIT;`;
}

// Несколько проектных окружений разделяют один рецепт. У одного окружения
// каждого проекта есть текущая и отдельно закреплённая версия.
function projectFixtures(n) {
  const first = n === 1;
  return `
CREATE TEMP TABLE owners ON COMMIT DROP AS SELECT 'project-'||id p, 'role-'||id role_id FROM generate_series(1,6) id;
CREATE TEMP TABLE environments ON COMMIT DROP AS SELECT o.*, p||'-env-'||idx e, idx FROM owners o
 CROSS JOIN LATERAL generate_series(1,CASE p WHEN 'project-5' THEN 2 WHEN 'project-6' THEN 5 ELSE 1 END) idx;
CREATE TEMP TABLE versions ON COMMIT DROP AS SELECT e.*, n slot, e||'-'||n||'-' version_prefix FROM environments e
 CROSS JOIN LATERAL generate_series(CASE WHEN idx=1 THEN 1 ELSE 2 END,2) n;
${first ? `
INSERT INTO control_plane.projects(id,organization_id,lifecycle) SELECT p,'org','ACTIVE' FROM owners;
INSERT INTO control_plane.agents SELECT p||'-agent','org',p,NULL,role_id FROM owners;
INSERT INTO control_plane.runtime_environment_sets SELECT e,'org',p,'ACTIVE',e||'-2-1',e,'PROJECT' FROM environments;
INSERT INTO control_plane.agent_runtime_environment_bindings
 SELECT p||'-agent',e,p||'-binding','org',e||'-1-1',1,'actor' FROM environments WHERE idx=1;` : `
UPDATE control_plane.runtime_environment_sets SET current_version_id=id||'-2-2' WHERE scope_kind='PROJECT';
UPDATE control_plane.agent_runtime_environment_bindings SET version=version+1,environment_version_id=environment_set_id||'-1-2'
 WHERE organization_id='org';`}
INSERT INTO control_plane.role_image_recipes
SELECT (jsonb_populate_record(r,jsonb_build_object('id',p,'project_id',p,'scope_kind','PROJECT','role_definition_id',role_id,
 'active_image_artifact_id',p||'-a${n}'))).* FROM control_plane.role_image_recipes r CROSS JOIN owners WHERE r.id='system'
ON CONFLICT(id) DO UPDATE SET active_image_artifact_id=excluded.active_image_artifact_id, specification=excluded.specification,
 version=excluded.version,generation=excluded.generation,spec_sha256=excluded.spec_sha256,policy_revision=excluded.policy_revision,
 policy_sha256=excluded.policy_sha256,role_runtime_contract_sha256=excluded.role_runtime_contract_sha256;
INSERT INTO control_plane.image_builds
SELECT (jsonb_populate_record(b,jsonb_build_object('id',p||'-b${n}','project_id',p,'scope_kind','PROJECT','recipe_id',p))).*
 FROM control_plane.image_builds b CROSS JOIN owners WHERE b.id='build-${n}';
INSERT INTO control_plane.image_artifacts
SELECT (jsonb_populate_record(a,jsonb_build_object('id',p||'-a${n}','project_id',p,'scope_kind','PROJECT','recipe_id',p,
 'build_id',p||'-b${n}'))).* FROM control_plane.image_artifacts a CROSS JOIN owners WHERE a.id='system-${n}';
INSERT INTO control_plane.runtime_environment_versions
 SELECT version_prefix||'${n}','org',e,slot+${2*(n-1)},version_prefix||'${n-1}',p||'-a${n}','actor',version_prefix FROM versions;
INSERT INTO control_plane.audit_events SELECT 'actor',NULL,'org','runtime_environment.project_default_image_reconciled',
 'SUCCEEDED','RUNTIME_ENVIRONMENT',e,'bootstrap',p FROM versions;`;
}

function verifySystemPublication(sql) {
  sql(`TRUNCATE control_plane.image_artifacts,control_plane.role_image_promotion_requests;
INSERT INTO control_plane.image_artifacts SELECT * FROM baseline_artifacts WHERE promotion_state='PROMOTED';
INSERT INTO control_plane.assistant_runtime VALUES('org','agent','system-assistant');
INSERT INTO control_plane.agents VALUES('agent','org',NULL,'system-assistant','assistant-role');
INSERT INTO control_plane.agent_runtime_environment_bindings VALUES('agent','env');
INSERT INTO control_plane.runtime_environment_sets VALUES('env','org',NULL,'ACTIVE',NULL,'env-ref');
INSERT INTO control_plane.subjects VALUES('actor','org','kodex-system',true);
${assistantFixture(1)}`);
  const old = publishedState(JSON.parse(sql(query)));
  assert.equal(old.count,9); assert.equal(old.assistant.generation,1);
  assert.equal(old.projects.length,6);
  assert.equal(old.projects.reduce((sum,item) => sum + item.environments,0),11);
  assert.equal(old.projects.reduce((sum,item) => sum + item.versions,0),17);
  sql(assistantFixture(2));
  const next = JSON.parse(sql(query)), expected = publication(2);
  assert.equal(next.promotedArtifactCount,16);
  assert.equal(next.assistantBootstrap.created,true);
  verifyPublishedState(next,old,expected,true);
  const reject = (candidate, data=expected, switched=true) =>
    assert.throws(()=>verifyPublishedState(candidate,old,data,switched),/PUBLISHED_ARTIFACTS_CHANGED/);
  reject(next,expected,false);
  reject(next,{...expected,nodeReadbackImage:publication(1).nodeReadbackImage,trustedRoleBaseDigest:publication(1).trustedRoleBaseDigest});
  for (const field of Object.keys(next.assistantBootstrap)) {
    reject({...next, assistantBootstrap:{...next.assistantBootstrap,[field]:null}});
  }
  for (const [index, item] of next.projectBootstrap.entries()) {
    for (const key of Object.keys(item)) {
      const bad = structuredClone(next);
      bad.projectBootstrap[index][key] = key === 'transaction' ? 'f'.repeat(64) : null;
      reject(bad);
    }
    const missing = structuredClone(next);
    missing.projectBootstrap.splice(index,1);
    reject(missing);
  }
  const duplicate = structuredClone(next);
  duplicate.projectBootstrap[2] = duplicate.projectBootstrap[1];
  reject(duplicate);
  // Каждая подмена живёт в отдельной откатываемой транзакции одноразовой БД.
  // В контрольном чтении оставляем тот же SELECT и возвращаемся к исходным xmin.
  const select = query.slice(query.indexOf('WITH promotion_candidates'),query.indexOf('COMMIT;'));
  for (const change of [
    "DELETE FROM control_plane.audit_events WHERE project_id='project-6' AND resource_ref='project-6-env-2'",
    "UPDATE control_plane.runtime_environment_versions SET settings='other' WHERE id='project-2-env-1-2-2'",
    "UPDATE control_plane.runtime_environment_versions SET parent_version_id='project-3-env-1-2-1' WHERE id='project-3-env-1-1-2'",
    "UPDATE control_plane.agent_runtime_environment_bindings SET version=4 WHERE id='project-1-binding'",
    "UPDATE control_plane.agent_runtime_environment_bindings SET agent_id='project-4-agent' WHERE id='project-3-binding'",
    "UPDATE control_plane.image_artifacts SET signature_identity='manual' WHERE id='project-4-a2'",
    "UPDATE control_plane.role_image_recipes SET state='ARCHIVED' WHERE id='project-2'",
    "UPDATE control_plane.image_artifacts SET signature_sha256=repeat('b',64) WHERE id='project-5-a1'",
    "UPDATE control_plane.image_artifacts SET provenance_sha256=repeat('9',64) WHERE id='promoted-1'",
    "INSERT INTO control_plane.image_artifacts(id,promotion_state) VALUES('unknown','PROMOTED')",
  ]) {
    reject(JSON.parse(sql(`BEGIN; ${change}; ${select} ROLLBACK;`)));
  }
  verifyPublishedState(JSON.parse(sql(query)),old,expected,true);
  sql("DELETE FROM control_plane.agent_runtime_environment_bindings WHERE id='project-1-binding'");
  const lost = JSON.parse(sql(query));
  assert.equal(lost.projectBootstrap.reduce((sum,item) => sum + item.versions,0),16);
  reject(lost);
}
test('canonical admission terminal mappings distinguish technical failure from promotion effect', () => {
  const source = name => readFileSync(new URL(name, adapter), 'utf8');
  const baseline = readFileSync(new URL('../../services/internal/control-plane/cmd/cli/migrations/20260822000100_web_first_baseline.sql', import.meta.url), 'utf8');
  const technical = readFileSync(new URL('../../services/internal/control-plane/cmd/cli/migrations/20261005000100_image_admission_technical_failure.sql', import.meta.url), 'utf8');
  assert.match(baseline,/promotion_state text NOT NULL DEFAULT 'PENDING'/);
  assert.match(technical,/admission_state IN \('PENDING', 'CLAIMED', 'ACCEPTED', 'REJECTED', 'FAILED'\)/);
  for (const name of ['role_images_fail_admission.sql','role_images_expire_admissions.sql']) {
    assert.match(source(name),/admission_state = 'FAILED'/);assert.doesNotMatch(source(name),/promotion_state\s*=/);
  }
  assert.match(source('role_images_record_admission.sql'),/promotion_state = CASE WHEN \$4 = 'ACCEPTED' THEN 'PENDING' ELSE 'REJECTED' END/);
  assert.match(source('role_images_reject_stale_admission_candidates.sql'),/promotion_state = 'REJECTED'/);
  assert.match(source('role_images_risk_restart_admission.sql'),/promotion_state='REJECTED'/);
});
test('actual disposable PostgreSQL counter excludes only strict superseded unrequested tuple without modifying history', {skip:process.env.KODEX_TEST_RUNNER_POLICY_POSTGRES !== '1',timeout:90000}, async () => {
  const directory = mkdtempSync(join(tmpdir(), 'runner-policy-idle-pg.'));let container;
  const env = {PATH:process.env.PATH,DOCKER_CONFIG:directory};
  if (process.env.DOCKER_HOST) {assert.match(process.env.DOCKER_HOST,/^unix:\/\//);env.DOCKER_HOST=process.env.DOCKER_HOST;}
  const docker = (...args) => execFileSync('docker', args, {env,encoding:'utf8',timeout:45000,maxBuffer:1<<20,stdio:['pipe','pipe','pipe']});
  const sql = input => execFileSync('docker', ['exec','-i',container,'psql','-X','-qAt','-v','ON_ERROR_STOP=1','-U','postgres','-d','postgres'], {env,input,encoding:'utf8',timeout:15000,maxBuffer:1<<20,stdio:['pipe','pipe','pipe']});
  try {
    assert.match(docker('context','inspect','--format','{{.Endpoints.docker.Host}}'),/^unix:\/\//);
    assert.equal(docker('info','--format','{{.OSType}}').trim(),'linux');docker('image','inspect',image);
    writeFileSync(join(directory,'password'),randomUUID(),{mode:0o600});
    container=docker('run','--pull=never','--rm','-d','--network','none','--memory','256m','--cpus','1','--name','kodex-runner-idle-'+randomUUID(),'--label','kodex.dev/disposable-test=runner-policy-readback','--mount',`type=bind,src=${directory},dst=/run/test-fixture,readonly`,'--tmpfs','/var/lib/postgresql:rw,size=268435456','-e','POSTGRES_PASSWORD_FILE=/run/test-fixture/password',image).trim();
    assert.match(container,/^[a-f0-9]{64}$/);
    for (let attempt=0;;attempt++) {try {docker('exec',container,'pg_isready','-h','127.0.0.1','-U','postgres');break;}catch {assert.ok(attempt<20,'Disposable PostgreSQL startup exhausted');await new Promise(resolve=>setTimeout(resolve,250));}}
    sql(`CREATE SCHEMA control_plane;
CREATE TABLE control_plane.organizations(id text PRIMARY KEY);
CREATE TABLE control_plane.projects(id text PRIMARY KEY,organization_id text);
CREATE TABLE control_plane.role_image_recipes(id text PRIMARY KEY,organization_id text DEFAULT 'org',project_id text,scope_kind text DEFAULT 'ORGANIZATION',state text DEFAULT 'ACTIVE',version bigint DEFAULT 5,generation bigint DEFAULT 4,spec_sha256 text DEFAULT repeat('a',64),policy_revision bigint DEFAULT 1,policy_sha256 text DEFAULT repeat('a',64),role_runtime_contract_revision bigint DEFAULT 1,role_runtime_contract_sha256 text DEFAULT repeat('a',64));
CREATE TABLE control_plane.image_builds(id text PRIMARY KEY,organization_id text DEFAULT 'org',project_id text,scope_kind text DEFAULT 'ORGANIZATION',recipe_id text DEFAULT 'recipe',version bigint DEFAULT 11,recipe_version bigint DEFAULT 3,recipe_generation bigint DEFAULT 3,spec_sha256 text DEFAULT repeat('a',64),attempt integer DEFAULT 1,stage text DEFAULT 'COMPLETED');
CREATE TABLE control_plane.image_artifacts(id text PRIMARY KEY,organization_id text DEFAULT 'org',project_id text,scope_kind text DEFAULT 'ORGANIZATION',recipe_id text DEFAULT 'recipe',build_id text DEFAULT 'build',version bigint DEFAULT 2,recipe_version bigint DEFAULT 3,recipe_generation bigint DEFAULT 3,build_version bigint DEFAULT 11,build_attempt integer DEFAULT 1,spec_sha256 text DEFAULT repeat('a',64),policy_revision bigint DEFAULT 1,policy_sha256 text DEFAULT repeat('a',64),role_runtime_contract_revision bigint DEFAULT 1,role_runtime_contract_sha256 text DEFAULT repeat('a',64),admission_state text DEFAULT 'ACCEPTED',admission_verdict text DEFAULT 'ACCEPTED',promotion_state text DEFAULT 'PENDING',promotion_request_id text,promoted_reference text DEFAULT '',promotion_fence bigint DEFAULT 0,promotion_authority_generation bigint DEFAULT 0,promotion_claimant_workload text,promotion_claim_token_sha256 text,promotion_claim_expires_at timestamptz,promotion_authorization_token_sha256 text,promotion_authorization_expires_at timestamptz,manifest_digest text DEFAULT 'sha256:'||repeat('a',64),provenance_sha256 text DEFAULT repeat('a',64),immutable_build_sha256 text DEFAULT repeat('a',64),sbom_sha256 text DEFAULT repeat('a',64),vulnerability_evidence_sha256 text DEFAULT repeat('a',64),signature_identity text DEFAULT 'synthetic-signature',signature_sha256 text DEFAULT repeat('a',64),admission_revision bigint DEFAULT 1,admission_receipt_sha256 text DEFAULT repeat('a',64),admission_receipt_oci_manifest_digest text DEFAULT 'sha256:'||repeat('a',64));
CREATE TABLE control_plane.role_image_promotion_requests(id text PRIMARY KEY,image_artifact_id text,state text);
CREATE TABLE control_plane.runs(state text);CREATE TABLE control_plane.runtime_leases(state text);
CREATE TABLE control_plane.assistant_runtime(organization_id text,agent_id text,stable_key text);
CREATE TABLE control_plane.agents(id text,organization_id text,project_id text,system_key text,role_definition_id text);
CREATE TABLE control_plane.agent_runtime_environment_bindings(agent_id text,environment_set_id text);
CREATE TABLE control_plane.runtime_environment_sets(id text,organization_id text,project_id text,state text,current_version_id text,ref text);
CREATE TABLE control_plane.runtime_environment_versions(id text,organization_id text,environment_set_id text,version_number integer,parent_version_id text,role_image_artifact_id text,created_by text);
CREATE TABLE control_plane.subjects(id text,organization_id text,issuer text,active boolean);
CREATE TABLE control_plane.audit_events(actor_id text,assistant_agent_id text,organization_id text,action text,outcome text,resource_kind text,resource_ref text,correlation_ref text);
ALTER TABLE control_plane.audit_events ADD COLUMN project_id text;
ALTER TABLE control_plane.agent_runtime_environment_bindings ADD COLUMN id text,ADD COLUMN organization_id text,
    ADD COLUMN environment_version_id text,ADD COLUMN version int,ADD COLUMN updated_by text;
ALTER TABLE control_plane.runtime_environment_sets ADD COLUMN scope_kind text DEFAULT 'ORGANIZATION';
ALTER TABLE control_plane.runtime_environment_versions ADD COLUMN settings text;
ALTER TABLE control_plane.projects ADD COLUMN lifecycle text DEFAULT 'ACTIVE';
ALTER TABLE control_plane.subjects ADD COLUMN ref text DEFAULT 'sys_platform';
ALTER TABLE control_plane.role_image_recipes ADD COLUMN role_definition_id text, ADD COLUMN name text,
    ADD COLUMN active_image_artifact_id text, ADD COLUMN specification jsonb;
ALTER TABLE control_plane.image_builds ADD COLUMN maximum_attempts int DEFAULT 1, ADD COLUMN progress_percent int DEFAULT 100,
    ADD COLUMN authority_generation int DEFAULT 0, ADD COLUMN fence int DEFAULT 0, ADD COLUMN claimant_workload text,
    ADD COLUMN lease_token_sha256 text, ADD COLUMN lease_expires_at timestamptz, ADD COLUMN manifest_digest text,
    ADD COLUMN staging_reference text, ADD COLUMN provenance_sha256 text, ADD COLUMN immutable_build_sha256 text, ADD COLUMN specification jsonb;
ALTER TABLE control_plane.image_artifacts ADD COLUMN admission_fence int DEFAULT 0, ADD COLUMN admission_authority_generation int DEFAULT 0,
    ADD COLUMN admission_claimant_workload text, ADD COLUMN admission_claim_token_sha256 text, ADD COLUMN admission_claim_expires_at timestamptz,
    ADD COLUMN promotion_readback_sha256 text, ADD COLUMN promoted_at timestamptz, ADD COLUMN staging_reference text, ADD COLUMN specification jsonb;
ALTER TABLE control_plane.organizations ADD COLUMN ref text DEFAULT 'org-ref';
ALTER TABLE control_plane.projects ADD COLUMN ref text DEFAULT 'project-ref';
ALTER TABLE control_plane.role_image_recipes ADD COLUMN ref text DEFAULT 'recipe-ref';
ALTER TABLE control_plane.image_artifacts ADD COLUMN ref text DEFAULT 'artifact-ref';
ALTER TABLE control_plane.image_builds ADD COLUMN ref text DEFAULT 'build-ref',ADD COLUMN created_at timestamptz DEFAULT now(),ADD COLUMN updated_at timestamptz DEFAULT now();
ALTER TABLE control_plane.role_image_promotion_requests ADD COLUMN ref text DEFAULT 'request-ref',ADD COLUMN organization_id text DEFAULT 'org',ADD COLUMN project_id text,ADD COLUMN recipe_id text DEFAULT 'recipe',ADD COLUMN expected_provenance_sha256 text DEFAULT repeat('a',64),ADD COLUMN manifest_digest text DEFAULT 'sha256:'||repeat('a',64),ADD COLUMN receipt_sha256 text DEFAULT repeat('a',64);
INSERT INTO control_plane.organizations VALUES('org');INSERT INTO control_plane.projects VALUES('project','org');
INSERT INTO control_plane.role_image_recipes(id) VALUES('recipe');INSERT INTO control_plane.image_builds(id) VALUES('build');INSERT INTO control_plane.image_artifacts(id) VALUES('artifact');
INSERT INTO control_plane.image_artifacts(id,promotion_state,promoted_reference) SELECT 'promoted-'||n,'PROMOTED','synthetic-pull-'||n FROM generate_series(1,2) n;
CREATE TABLE baseline_recipes AS TABLE control_plane.role_image_recipes;CREATE TABLE baseline_builds AS TABLE control_plane.image_builds;CREATE TABLE baseline_artifacts AS TABLE control_plane.image_artifacts;`);
    verifyRuntimeAdmission(sql);
    const baseline=JSON.parse(sql(query));assert.equal(baseline.promotedArtifactCount,2);
    const scenarios = {
      superseded:['',0],current:["UPDATE control_plane.role_image_recipes SET version=3,generation=3",1],
      'version-only':["UPDATE control_plane.role_image_recipes SET generation=3",1], 'generation-only':["UPDATE control_plane.role_image_recipes SET version=3",1],
      rollback:["UPDATE control_plane.role_image_recipes SET version=2,generation=2",1],
      requested:["UPDATE control_plane.image_artifacts SET promotion_request_id='request'",1],
      'orphan-request':["INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','QUEUED')",1],
      claimed:["UPDATE control_plane.image_artifacts SET promotion_state='CLAIMED'",1],authorized:["UPDATE control_plane.image_artifacts SET promotion_state='AUTHORIZED'",1],
      'unknown-state':["UPDATE control_plane.image_artifacts SET promotion_state='UNKNOWN'",1], 'null-state':["UPDATE control_plane.image_artifacts SET promotion_state=NULL",1],
      'unknown-admission':["UPDATE control_plane.image_artifacts SET admission_state='UNKNOWN'",1], 'null-admission':["UPDATE control_plane.image_artifacts SET admission_state=NULL",1],
      'rejected-admission-initial-pending':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED',admission_verdict='REJECTED'",0],
      'failed-admission-initial-pending':["UPDATE control_plane.image_artifacts SET admission_state='FAILED',admission_verdict=''",0],
      'pending-admission-initial-pending':["UPDATE control_plane.image_artifacts SET admission_state='PENDING',admission_verdict=''",0],
      'claimed-admission-initial-pending':["UPDATE control_plane.image_artifacts SET admission_state='CLAIMED',admission_verdict=''",0],
      'rejected-admission-current-pending':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED';UPDATE control_plane.role_image_recipes SET version=3,generation=3",0],
      'failed-admission-current-pending':["UPDATE control_plane.image_artifacts SET admission_state='FAILED';UPDATE control_plane.role_image_recipes SET version=3,generation=3",0],
      'rejected-admission-promotion-claimed':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED',promotion_state='CLAIMED'",1],
      'failed-admission-promotion-authorized':["UPDATE control_plane.image_artifacts SET admission_state='FAILED',promotion_state='AUTHORIZED'",1],
      'rejected-admission-requested':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED',promotion_request_id='missing-request'",1],
      'failed-admission-open-request':["UPDATE control_plane.image_artifacts SET admission_state='FAILED';INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','QUEUED')",1],
      'rejected-admission-unknown-request':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED';INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','UNKNOWN')",1],
      'failed-admission-claim-token':["UPDATE control_plane.image_artifacts SET admission_state='FAILED',promotion_claim_token_sha256=repeat('a',64)",1],
      'rejected-admission-authorization-token':["UPDATE control_plane.image_artifacts SET admission_state='REJECTED',promotion_authorization_token_sha256=repeat('a',64)",1],
      'pin-null':["UPDATE control_plane.image_artifacts SET spec_sha256=NULL",1], 'pin-corrupt':["UPDATE control_plane.role_image_recipes SET policy_sha256='unknown'",1],
      'recipe-pin-null':["UPDATE control_plane.role_image_recipes SET version=NULL",1], 'artifact-generation-invalid':["UPDATE control_plane.image_artifacts SET recipe_generation=0",1],
      'owner-foreign':["UPDATE control_plane.role_image_recipes SET organization_id='foreign'",1], 'build-foreign':["UPDATE control_plane.image_builds SET organization_id='foreign'",1],
      'scope-foreign':["UPDATE control_plane.image_builds SET scope_kind='PROJECT'",1], 'scope-unknown':["UPDATE control_plane.image_artifacts SET scope_kind='UNKNOWN'",1],
      'project-mismatch':["UPDATE control_plane.image_artifacts SET project_id='project'",1],
      'build-pin':["UPDATE control_plane.image_builds SET recipe_generation=2",1], 'build-version':["UPDATE control_plane.image_builds SET version=12",1], 'build-running':["UPDATE control_plane.image_builds SET stage='BUILDING'",1],
      'promoted-ref':["UPDATE control_plane.image_artifacts SET promoted_reference='synthetic-promoted-reference'",1],
      'claim-leftover':["UPDATE control_plane.image_artifacts SET promotion_fence=1",1], 'authorization-leftover':["UPDATE control_plane.image_artifacts SET promotion_authorization_token_sha256=repeat('a',64)",1],
      'evidence-missing':["UPDATE control_plane.image_artifacts SET sbom_sha256=''",1], 'verdict-unknown':["UPDATE control_plane.image_artifacts SET admission_verdict='PENDING'",1],
      'recipe-archived':["UPDATE control_plane.role_image_recipes SET state='ARCHIVED'",1],
      promoted:["UPDATE control_plane.image_artifacts SET promotion_state='PROMOTED',promoted_reference='synthetic-promoted-reference'",0], rejected:["UPDATE control_plane.image_artifacts SET promotion_state='REJECTED'",0],
      'promoted-open-request':["UPDATE control_plane.image_artifacts SET promotion_state='PROMOTED';INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','QUEUED')",1],
      'rejected-open-request':["UPDATE control_plane.image_artifacts SET promotion_state='REJECTED';INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','PROMOTING')",1],
      'terminal-unknown-request':["UPDATE control_plane.image_artifacts SET promotion_state='REJECTED';INSERT INTO control_plane.role_image_promotion_requests(id,image_artifact_id,state) VALUES('request','artifact','UNKNOWN')",1],
      'project-superseded':["UPDATE control_plane.role_image_recipes SET scope_kind='PROJECT',project_id='project';UPDATE control_plane.image_builds SET scope_kind='PROJECT',project_id='project';UPDATE control_plane.image_artifacts SET scope_kind='PROJECT',project_id='project'",0],
    };
    for (const [name,[change,pending]] of Object.entries(scenarios)) {
      const exactChange=change.split(';').map(statement=>statement.startsWith('UPDATE control_plane.image_artifacts ')?statement+" WHERE id='artifact'":statement).join(';');
      sql(`TRUNCATE control_plane.role_image_recipes,control_plane.image_builds,control_plane.image_artifacts,control_plane.role_image_promotion_requests;INSERT INTO control_plane.role_image_recipes SELECT * FROM baseline_recipes;INSERT INTO control_plane.image_builds SELECT * FROM baseline_builds;INSERT INTO control_plane.image_artifacts SELECT * FROM baseline_artifacts;${exactChange};`);
      const digest = () => sql("SELECT md5((SELECT jsonb_agg(to_jsonb(t))::text FROM control_plane.role_image_recipes t)||(SELECT jsonb_agg(to_jsonb(t))::text FROM control_plane.image_builds t)||(SELECT jsonb_agg(to_jsonb(t))::text FROM control_plane.image_artifacts t)||COALESCE((SELECT jsonb_agg(to_jsonb(t))::text FROM control_plane.role_image_promotion_requests t),'[]'))").trim();
      const before=digest(),state=JSON.parse(sql(query));assert.equal(state.pendingPromotions,pending,name);assert.equal(digest(),before,`${name}: readback mutated history`);
      const newlyPromoted=['promoted','promoted-open-request'].includes(name);assert.equal(state.promotedArtifactCount,newlyPromoted?3:2,name);if(!newlyPromoted) assert.equal(state.promotedPinsSHA256,baseline.promotedPinsSHA256,name);
      assert.equal(state.supersededUnrequestedPromotions,['superseded','project-superseded'].includes(name)?1:0,name);
      const diagnostic=JSON.parse(sql(diagnosticQuery));assert.equal(diagnostic.version,2,name);
      assert.equal(diagnostic.status,'OBSERVED',name);assert.equal(diagnostic.complete,true,name);
      assert.equal(diagnostic.total,pending+state.supersededUnrequestedPromotions,name);
      assert.equal(diagnostic.items.length,diagnostic.total,name);assert.equal(digest(),before,`${name}: diagnostic mutated history`);
      const admissionPending=['pending-admission-initial-pending','claimed-admission-initial-pending'].includes(name);
      assert.equal(state.pendingAdmissions,admissionPending?1:0,name);
      if(pending||admissionPending) assert.throws(()=>requireIdle(state),/FRESH_IDLE_OWNER_STATE_REQUIRED/,name);else assert.doesNotThrow(()=>requireIdle(state),name);
    }
    verifySystemPublication(sql);
  } finally {
    if (container && /^[a-f0-9]{64}$/.test(container)) docker('stop','--time','5',container);
    rmSync(directory,{recursive:true,force:true});
  }
});
