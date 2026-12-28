import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {routineMigrationAPIFixture} from './fixtures/routine-migration-api-synthetic.mjs';

test('native CLI rejects converged API substitutions after terminal inspect but before final Service gate',t=>{
 for(const change of ['image','env','replicas']){
  const f=routineMigrationAPIFixture(t);f.pass('plan');f.edit(state=>state.apiDriftAfterOwner=change);
  const refused=f.run('apply');assert.notEqual(refused.status,0,change);assert.match(refused.stderr,/MIGRATION_API_SPEC_CHANGED/);
  assert.deepEqual(f.state().effects,[]);
 }
});

test('native CLI rejects stale authority, replaced Job and changed migration/open journals before Service effects',t=>{
 for(const change of ['stale','job','migration-journal','open-journal']){
  const f=routineMigrationAPIFixture(t);f.pass('plan');
  if(change==='stale')f.edit(state=>state.staleOwner='2001-01-01T00:00:00Z');
  if(change==='job')f.edit(state=>state.job.metadata.uid='99999999-9999-4999-8999-999999999999');
  if(change==='migration-journal'){
   const path=join(f.directory,'migration.jsonl');writeFileSync(path,readFileSync(path,'utf8')+'{"type":"INSPECT","stage":"UPGRADED"}\n');
  }
  if(change==='open-journal'){
   const path=join(f.directory,'open.jsonl');writeFileSync(path,readFileSync(path,'utf8')+'{"type":"STATUS_ONLY"}\n');
  }
  const refused=f.run('apply');assert.notEqual(refused.status,0,change);assert.deepEqual(f.state().effects,[]);
 }
});

test('native CLI requires explicit source and rejects unrelated source or changed selected-source SQL',t=>{
 for(const change of ['missing','unrelated','sql']){
  const f=routineMigrationAPIFixture(t,{predecessorSource:true});
  const mutate=args=>{
   const index=args.indexOf('--migration-source-sha');
   if(change==='missing')args.splice(index,2);
   if(change==='unrelated')args[index+1]='f'.repeat(40);
  };
  if(change==='unrelated'){
   const migration=f.read('migration.json');migration.source.revision='f'.repeat(40);f.save('migration.json',migration);
  }
  if(change==='sql'){
   const path=join(f.sourceRoot,'tools/release/sentry-observability-backup-migration-postcondition.sql');
   writeFileSync(path,readFileSync(path,'utf8')+'\n-- synthetic source drift\n');
  }
  const refused=f.run('plan',[],mutate);assert.notEqual(refused.status,0,change);assert.deepEqual(f.state().effects,[]);
 }
});


test('native CLI rejects non-controller annotation drift and invalid or decreasing rollout revision before restore',t=>{
 const revision='deployment.kubernetes.io/revision';
 for(const after of [{[revision]:'5'},{[revision]:'NaN'},{[revision]:''},{[revision]:'07'},{[revision]:'7','kodex.dev/foreign':'changed'}]){
  const f=routineMigrationAPIFixture(t,{rolloutAnnotations:{before:{[revision]:'6'},after}});
  const result=f.run('plan');assert.notEqual(result.status,0);assert.match(result.stderr,/OPEN_STAGE_CHANGED/);
  assert.deepEqual(f.state().effects,[]);
 }
});
