import test from 'node:test';
import assert from 'node:assert/strict';
import {telegramEgressRevisionRepairSpec,readTelegramEgressRevisionCandidate,planTelegramEgressRevisionRepair,readTelegramEgressRevisionRepair} from './telegram-egress-revision-repair.mjs';
import {image,fixture,materializeEgress} from './fixtures/telegram-egress-synthetic.mjs';
import {fingerprint} from './scoped-release.mjs';
import {mkdtempSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {join} from 'node:path';

test('egress repair сохраняет base policy, probes, replicas, volumes и добавляет только отдельный pin/image',()=>{
 const before=fixture(),saved=structuredClone(before),after=telegramEgressRevisionRepairSpec(before,image('c'));
 const expected=structuredClone(before);expected.template.spec.containers[0].image=image('c');
 expected.template.spec.containers[0].env.push({name:'EGRESS_GATEWAY_TELEGRAM_POLICY_REVISION',value:'2026-09-05.1'});
 assert.deepEqual(after,expected);assert.deepEqual(before,saved);
});

test('egress repair отклоняет mutable/foreign/zero image и отсутствие реальной замены',()=>{
 for(const candidate of [image('a'),'registry.local.kodex/kodex/egress-gateway:latest',image('0'),image('c').replace('egress-gateway','control-plane')])
  assert.throws(()=>telegramEgressRevisionRepairSpec(fixture(),candidate),/REPAIR_REJECTED/);
});

test('egress repair отклоняет уже назначенный pin, duplicate env, valueFrom и чужой Telegram digest',()=>{
 for(const mutate of [
  e=>e.push({name:'EGRESS_GATEWAY_TELEGRAM_POLICY_REVISION',value:'2026-09-05.1'}),
  e=>e.push({...e[0]}),e=>{delete e[2].value;e[2].valueFrom={configMapKeyRef:{name:'foreign',key:'value'}};},
  e=>e[3].value='d'.repeat(64),e=>e.splice(0,1)
 ]){const before=fixture();mutate(before.template.spec.containers[0].env);assert.throws(()=>telegramEgressRevisionRepairSpec(before,image('c')),/REPAIR_REJECTED/);}
});

test('egress repair не принимает другой workload, дополнительные containers или остановленный predecessor',()=>{
 for(const mutate of [f=>f.replicas=0,f=>f.replicas=1.5,f=>f.template.spec.containers[0].name='foreign',
  f=>f.template.spec.containers.push(structuredClone(f.template.spec.containers[0]))]){
  const before=fixture();mutate(before);assert.throws(()=>telegramEgressRevisionRepairSpec(before,image('c')),/REPAIR_REJECTED/);
 }
});

async function sourceFixture(t){
 const directory=mkdtempSync('/tmp/kodex-egress-candidate-');
 t.after(()=>rmSync(directory,{recursive:true,force:true}));
 return materializeEgress(directory);
}

test('candidate связывает реальный Git archive, registry receipt и node proof; repair prefix остаётся immutable',async t=>{
 const f=await sourceFixture(t),candidate=await readTelegramEgressRevisionCandidate(f.candidatePath,f.migration);
 const repair=planTelegramEgressRevisionRepair({migration:f.migration,migrationPlanPath:f.migrationPath,migrationEvidencePath:f.evidencePath,
  evidence:f.evidence,candidate,observedAt:'2026-11-15T02:00:00Z'}),path=join(f.directory,'repair.json');f.write(path,repair);
 const bound=await readTelegramEgressRevisionRepair(path,{migration:f.migration});assert.equal(bound.sha256,fingerprint(repair));
 assert.equal(bound.part.resumedSpec.template.spec.containers[0].image,image('c'));assert.equal(readFileSync(f.evidencePath,'utf8'),f.evidence);
 for(const change of [r=>r.afterSpec.replicas=9,r=>r.evidencePrefixSHA256='f'.repeat(64),r=>r.candidate.imageRef=image('d')]){
  const changed=structuredClone(repair);change(changed);f.write(path,changed);await assert.rejects(()=>readTelegramEgressRevisionRepair(path,{migration:f.migration}));
 }
});

test('candidate отказывает при unqualified/foreign node, image, source, dirty checkout и несовпадающем target',async t=>{
 const f=await sourceFixture(t),original=structuredClone(f.candidate);
 for(const mutate of [c=>c.nodeProof=null,c=>c.nodeProof.sourceSHA='d'.repeat(40),c=>c.nodeProof.imageRef=image('d'),
  c=>c.nodeProof.nodes[0].uid='10000000-0000-4000-8000-000000000099',c=>c.nodeProof.nodes.push({...c.nodeProof.nodes[0]}),c=>c.nodeProof.nodes[0].repoDigestVerified=false]){
  const candidate=structuredClone(original);mutate(candidate);f.write(f.candidatePath,candidate);
  await assert.rejects(()=>readTelegramEgressRevisionCandidate(f.candidatePath,f.migration));
 }
 f.write(f.candidatePath,original);await assert.rejects(()=>readTelegramEgressRevisionCandidate(f.candidatePath,{...f.migration,clusterUID:'10000000-0000-4000-8000-000000000099'}));
 writeFileSync(join(f.source,'untracked.txt'),'synthetic\n');await assert.rejects(()=>readTelegramEgressRevisionCandidate(f.candidatePath,f.migration),/SOURCE_CHECKOUT_NOT_EXACT/);
});
