import {createHash} from 'node:crypto';
import {readFileSync} from 'node:fs';
import {join,resolve} from 'node:path';
import {fingerprint} from './scoped-release.mjs';
import {authorityPostgresIdentity} from './catalog-authority-baseline.mjs';
import {authorityOwnerDatabase} from './migration-owner-database.mjs';
import {readCatalogTarget,readAuthorityPrivateJSON,readAuthorityPrivateText,parseAuthorityPrivateJSON,validateAuthorityPolicy} from './authority-catalog-transition.mjs';
import {authorityReadbackContract} from './authority-readback-targets.mjs';
import {canonicalRegistryMatches,deriveRegistryRotationIdentity,validateRetiredCatalogOwnerState} from './authority-rotation-transition.mjs';
import {providerRouteRegistrationAuthorityTransition as profile,workChatAuthorityReadbackContract,workChatRegistrySource} from './authority-work-chat-transition.mjs';
import {readWorkChatPolicyProjection} from './control-plane-policy-projection.mjs';
import {readComponentServingInventory,componentServingReady} from './portable-component-migration.mjs';
import {activeDeploymentPods} from './stable-archive-transition.mjs';

const sqlSHA='2ed895df510afad36eafc130ce690ce1e6853c21ff419cade9edf62c5dd14d69';
const registryName='internal-rpc-authority-publisher-target-registry';
const controlPlane='control-plane',gateway='control-api-gateway';
const fail=()=>{throw Error('PROVIDER_CATALOG_API_REOPEN_REJECTED');};
const requireValue=condition=>{if(!condition)fail();};
const same=(a,b)=>fingerprint(a)===fingerprint(b);
const digest=value=>createHash('sha256').update(value).digest('hex');
const sha=value=>/^[a-f0-9]{64}$/.test(value??'');
const uuid=value=>/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(value??'');
const catalogName=value=>/^kodex-model-provider-[a-f0-9]{16}$/.test(value??'');
const requestRef=value=>/^preg_[A-Za-z0-9_-]{24}$/.test(value??'');
const path=value=>typeof value==='string'&&value.startsWith('/')&&value===resolve(value)&&!/[\0\n\r]/.test(value);
const phases=['catalog','egress-gateway','secret-broker','stop-control-plane','control-plane'];
const consumerStates={'egress-gateway':'SERVED','secret-broker':'MOUNTED_AND_READY','control-plane':'MOUNTED_AND_READY'};
const scopeFields=['context','clusterUID','namespaceUID','installationUID','installationSHA256'];

export function validateProviderCatalogReopenBinding(binding){
  requireValue(binding&&path(binding.planPath)&&path(binding.stateDirectory)&&sha(binding.planSHA256)&&binding.authorityTarget&&
    sha(binding.authorityIdentitySHA256)&&catalogName(binding.catalogName)&&requestRef(binding.requestRef)&&sha(binding.registrationSHA256)&&sha(binding.catalogSHA256)&&
    Object.keys(binding).sort().join(',')==='authorityIdentitySHA256,authorityTarget,catalogName,catalogSHA256,planPath,planSHA256,registrationSHA256,requestRef,stateDirectory');
}

// Plan владельца связывает только идентификатор заявки и хеши. Адреса и pins
// остаются в приватном исходном плане выпуска.
export function readProviderCatalogPublicationInput({planPath,planSHA256,stateDirectory,authorityTarget},apiTarget){
  requireValue(path(planPath)&&path(stateDirectory)&&sha(planSHA256)&&authorityTarget&&scopeFields.every(key=>authorityTarget[key]===apiTarget[key]));
  const raw=readAuthorityPrivateText(planPath);
  requireValue(digest(raw)===planSHA256);
  const plan=parseAuthorityPrivateJSON(raw), catalog=plan.catalog?.data?.['provider.json'],name=plan.catalog?.metadata?.name;
  requireValue(plan.schema==='kodex.model-provider-publication-plan/v1'&&plan.replay===false&&requestRef(plan.requestRef)&&
    sha(plan.registrationSha256)&&catalogName(name)&&typeof catalog==='string'&&name===`kodex-model-provider-${digest(catalog).slice(0,16)}`&&scopeFields.slice(0,3).every(key=>plan[key]===apiTarget[key]));
  return {planPath,planSHA256,stateDirectory,authorityTarget,requestRef:plan.requestRef,registrationSHA256:plan.registrationSha256,catalogName:name,catalogSHA256:digest(catalog)};
}

// Чистый bootstrap имеет один PROMOTED genesis. Установка после ротации
// обязана доказать прежний RETIRED operation, без промежуточного состояния.
export function providerCatalogAuthorityOwnerState(owner,identity,readers,now=Date.now()){
  const state=owner?.status;
  requireValue(owner?.signedHeadMatches===true&&owner.fenceAllows===true&&state);
  if(owner.genesisOnly===true){
    const observed=Date.parse(state.observedAt),promoted=Date.parse(state.promotedAt);
    requireValue(state.status==='PROMOTED'&&state.operationId===undefined&&identity.sourceRevision===1&&state.sourceRevision===1&&
      state.protocolVersion===2&&state.registrySourceDigestSHA256===identity.sourceDigestSHA256&&uuid(state.intentId)&&sha(state.sourceDigestSHA256)&&
      state.predecessorRevision===0&&state.predecessorDigestSHA256==='0'.repeat(64)&&
      state.expectedReadbackCount===readers.expectedReadbackCount&&Number.isSafeInteger(state.actualReadbackCount)&&
      state.actualReadbackCount>=readers.expectedReadbackCount&&state.actualReadbackCount<=readers.registeredReadbackCount&&
      Number.isFinite(now)&&observed<=now+5000&&now-observed<=30000&&promoted<=observed);
    return 'GENESIS';
  }
  requireValue(owner.genesisOnly===false);
  validateRetiredCatalogOwnerState(state,{ownerOperationID:identity.ownerOperationID},identity,readers,now);
  requireValue(state.actualReadbackCount<=readers.registeredReadbackCount);
  return 'RETIRED';
}

function stockGenesisMount(app,spec,registry,kubeGet){
  const name='authority-policy',where='/var/run/config/kodex/control-plane/authority',field='CONTROL_PLANE_AUTHORITY_POLICY_FILE';
  const fields=(app.env??[]).filter(row=>row.name===field);
  const volumes=(spec.volumes??[]).filter(row=>row.name===name);
  const mounts=(app.volumeMounts??[]).filter(row=>row.name===name||row.mountPath===where);
  requireValue(same(app.envFrom??[],[{configMapRef:{name:'control-plane-runtime'}}])&&fields.length===0&&
    same(mounts,[{name,mountPath:where,readOnly:true}])&&same(volumes,[{name,configMap:{defaultMode:288,name:registryName,
      items:[{key:'authority-policy.json',path:'policy.json'}]}}]));
  const runtime=kubeGet('configmap','control-plane-runtime');
  requireValue(runtime.kind==='ConfigMap'&&runtime.apiVersion==='v1'&&runtime.metadata?.namespace==='kodex-system'&&
    runtime.metadata.name==='control-plane-runtime'&&uuid(runtime.metadata.uid)&&!runtime.metadata.deletionTimestamp&&
    runtime.metadata.labels?.['app.kubernetes.io/part-of']==='kodex'&&!Object.hasOwn(runtime.data??{},field)&&!Object.hasOwn(runtime.binaryData??{},field));
  requireValue(same(kubeGet('configmap','control-plane-runtime'),runtime));
  return {policyProjectionUID:registry.metadata.uid,runtimeConfigUID:runtime.metadata.uid,runtimeConfigSHA256:fingerprint(runtime.data??{})};
}

// Сверяет read-only owner status и фактическую policy, разрешая ровно тот же
// snapshot на том же PostgreSQL и в той же установке между isolate и restore.
export function readProviderCatalogAuthorityIdentity({authorityTarget},apiTarget,kube){
  const get=(kind,name)=>parseAuthorityPrivateJSON(kube(['-n','kodex-system','get',kind,name,'-o','json']));
  const current=readCatalogTarget(authorityTarget,apiTarget.context,get,profile);
  requireValue(scopeFields.every(key=>apiTarget[key]===authorityTarget[key])&&apiTarget.resources.every(resource=>
    authorityTarget.resources.some(candidate=>same(resource,candidate)))&&current.target.allows(get('deployment',gateway))&&current.target.allows(get('service',gateway)));
  const {registry,publisher,deployment,transition,configMaps}=current;
  const raw=registry.data?.['authority-policy.json'], registryRaw=registry.data?.['key-delivery-targets.yaml'];
  requireValue(typeof raw==='string'&&typeof registryRaw==='string'&&canonicalRegistryMatches(registryRaw,workChatRegistrySource()));
  const policy=validateAuthorityPolicy(raw,'desired',transition), identity=deriveRegistryRotationIdentity(registryRaw);
  const readers=authorityReadbackContract(registryRaw);
  requireValue(policy.revision===125&&same(readers,workChatAuthorityReadbackContract()));
  for(const component of [publisher,deployment]){
    // Установка с policy 125 может хранить завершённые Job прошлых миграций.
    // Используем ту же строгую проверку владельца, spec и terminal state, что при её ротации.
    const peers=readComponentServingInventory(kube,component.metadata.name,component.metadata.uid,
      {workChatAuthorityRollout:component.metadata.name===controlPlane});
    requireValue(componentServingReady(component,activeDeploymentPods(peers,component.metadata.uid),component.spec.replicas));
  }
  const postgresIdentity=()=>authorityPostgresIdentity(kube),postgres=postgresIdentity();
  const database=authorityOwnerDatabase(kube,postgresIdentity),backend=database.identity(postgres);
  const sql=readFileSync(new URL('./provider-catalog-api-authority-readback.sql',import.meta.url));
  requireValue(digest(sql)===sqlSHA);
  const owner=database.read(sql,postgres,backend),mode=providerCatalogAuthorityOwnerState(owner,identity,readers);
  const spec=deployment.spec.template.spec,app=spec.containers.find(row=>row.name===controlPlane);
  const mount=mode==='GENESIS'?stockGenesisMount(app,spec,registry,get):
    {policyProjectionUID:readWorkChatPolicyProjection(deployment,raw,transition,get)};
  const state=owner.status;
  if(mode==='GENESIS')requireValue(!registry.metadata.annotations?.['kodex.dev/rotation-operation']&&
    !registry.metadata.annotations?.['kodex.dev/rotation-intent']&&!publisher.spec.template.metadata.annotations?.['kodex.dev/authority-rotation-operation']);
  else requireValue(registry.metadata.annotations?.['kodex.dev/rotation-operation']===state.operationId&&
    uuid(registry.metadata.annotations?.['kodex.dev/rotation-intent'])&&publisher.spec.template.metadata.annotations?.['kodex.dev/authority-rotation-operation']===state.operationId);
  requireValue([registry,publisher,deployment,...configMaps].every(resource=>same(get(resource.kind.toLowerCase(),resource.metadata.name),resource)));
  return fingerprint({mode,scope:transition.targetSHA256,registry:identity,registryUID:registry.metadata.uid,registryDataSHA256:fingerprint(registry.data),
    registryRotationIntent:registry.metadata.annotations?.['kodex.dev/rotation-intent']??null,publisherUID:publisher.metadata.uid,publisherSpecSHA256:fingerprint(publisher.spec),
    controlPlaneUID:deployment.metadata.uid,controlPlaneImage:app.image,configMapSource:transition.environment.evidence.configMaps,
    policySHA256:policy.sha256,mount,readers,postgres,backend,sourceRevision:state.sourceRevision,sourceDigestSHA256:state.sourceDigestSHA256,intentID:state.intentId});
}

function providerCatalogReceiptMatches(binding,receipt){
  return receipt?.schema==='kodex.model-provider-publication/v1'&&Number.isSafeInteger(receipt.requestVersion)&&receipt.requestVersion>0&&
    receipt.requestRef===binding.requestRef&&receipt.registrationSha256===binding.registrationSHA256&&receipt.planSha256===binding.planSHA256&&
    receipt.catalogSha256===binding.catalogSHA256;
}

export function requireProviderCatalogApproved(binding,receipt){
  requireValue(providerCatalogReceiptMatches(binding,receipt)&&receipt.state==='PLANNED'&&receipt.requestState==='APPROVED');
}

export function providerCatalogReopenTerminal({binding,receipt,journal,admission,authorityIdentitySHA256,now=Date.now()}){
  validateProviderCatalogReopenBinding(binding);
  requireValue(authorityIdentitySHA256===binding.authorityIdentitySHA256&&providerCatalogReceiptMatches(binding,receipt)&&
    receipt.state==='PUBLISHED'&&receipt.requestState==='PUBLISHED'&&Object.keys(receipt.components??{}).length===3&&
    Object.entries(consumerStates).every(([name,state])=>receipt.components[name]?.state===state&&receipt.components[name].catalogSha256===binding.catalogSHA256)&&
    journal?.planSha256===binding.planSHA256&&same(journal.observed,phases)&&journal.intent===null&&uuid(journal.catalogUID)&&
    same(journal.maintenance,{maintenanceID:admission.maintenanceID,deploymentUID:admission.deploymentUID,serviceUID:admission.serviceUID}));
  const body={schema:'kodex.provider-catalog-api-reopen/v1',authorityIdentitySHA256,publicationSHA256:fingerprint(receipt),catalogUID:journal.catalogUID,
    openPlanSHA256:admission.openPlanSHA256,openEvidenceSHA256:admission.openEvidenceSHA256,maintenanceID:admission.maintenanceID,
    closePlanSHA256:admission.planSHA256,trafficPlanSHA256:admission.trafficPlanSHA256,serviceUID:admission.serviceUID,
    targetSHA256:admission.targetSHA256,observedAt:new Date(now).toISOString()};
  return {...body,terminalSHA256:fingerprint(body)};
}

export function readProviderCatalogReopenJournal(binding,catalog){
  const journal=readAuthorityPrivateJSON(join(binding.stateDirectory,'operation.json'));
  const raw=catalog?.data?.['provider.json'];
  requireValue(catalog?.apiVersion==='v1'&&catalog.kind==='ConfigMap'&&catalog.metadata?.namespace==='kodex-system'&&
    catalog.metadata.name===binding.catalogName&&catalog.metadata.uid===journal.catalogUID&&!catalog.metadata.deletionTimestamp&&
    catalog.metadata.labels?.['app.kubernetes.io/part-of']==='kodex'&&catalog.immutable===true&&typeof raw==='string'&&digest(raw)===binding.catalogSHA256);
  return journal;
}

export function validateProviderCatalogReopenTerminal(proof,plan,now){
  const observed=Date.parse(proof?.observedAt),{terminalSHA256,...body}=proof??{};
  requireValue(proof?.schema==='kodex.provider-catalog-api-reopen/v1'&&proof.maintenanceID===plan.maintenanceID&&
    proof.closePlanSHA256===plan.closePlanSHA256&&proof.trafficPlanSHA256===plan.previousIsolationSHA256&&proof.serviceUID===plan.serviceUID&&
    proof.targetSHA256===fingerprint(plan.target)&&proof.authorityIdentitySHA256===plan.providerCatalogPublication.authorityIdentitySHA256&&
    [proof.openPlanSHA256,proof.openEvidenceSHA256,proof.publicationSHA256].every(sha)&&uuid(proof.catalogUID)&&
    observed<=now+5000&&now-observed<=30000&&terminalSHA256===fingerprint(body));
}
