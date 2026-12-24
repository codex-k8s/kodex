"""Maintenance guards, fenced CAS, durable readback/resume и отсутствие повторного create."""
import copy
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

from deployment_profile import Rejected
from portable_state import State, key
import provider_sandbox_profile as profile
import provider_sandbox_transition as delivery
from test_provider_sandbox_profile import fixture
import test_provider_sandbox_profile as profile_fixtures

HEADS={'control-plane':1,'internal-rpc-authority':2,'email-bridge':3}


def resources():
    values=fixture()
    values.append(dict(apiVersion='v1',kind='ConfigMap',metadata=dict(name='kodex-installation-profile',namespace='kodex-system',labels={'app.kubernetes.io/part-of':'kodex'}),data={'schema-heads.json':json.dumps(HEADS)}))
    return values


def retained_initialization_pod():
    ref='lea_'+'a'*24
    identity=hashlib.sha256(ref.encode()).hexdigest()[:16]
    apps=('role-runtime','provider-runtime','provider-credential-relay')
    inits=('workspace-prepare','workspace-init')
    def waiting(name):
        return {'name':name,'state':{'waiting':{'reason':'PodInitializing'}},'started':False,
                'ready':False,'restartCount':0,'lastState':{}}
    prepared=waiting(inits[0])
    prepared['containerID']='containerd://fixture'
    prepared['state']={'terminated':{'exitCode':0,'finishedAt':'2026-10-28T15:00:00Z','containerID':'containerd://fixture'}}
    return {
        'metadata':{'name':'runtime-turn-'+identity,'uid':'1146e91b-c5d6-4b2d-90fd-421216ae5c17',
                    'namespace':'kodex-runtime','deletionTimestamp':'2026-10-28T15:01:00Z',
                    'annotations':{'runtime.kodex.dev/lease-ref':ref},
                    'labels':{'runtime.kodex.dev/managed':'true','runtime.kodex.dev/mode':'turn',
                              'runtime.kodex.dev/execution-hash':identity}},
        'spec':{'serviceAccountName':'runtime-sa-'+identity,'restartPolicy':'Never',
                'containers':[{'name':name} for name in apps],'initContainers':[{'name':name} for name in inits]},
        'status':{'phase':'Failed','conditions':[{'type':name,'status':'True' if name=='PodScheduled' else 'False'}
                    for name in ('PodScheduled','Initialized','PodReadyToStartContainers','Ready','ContainersReady')],
                  'containerStatuses':[waiting(name) for name in apps],'initContainerStatuses':[prepared,waiting(inits[1])]},
    }


class FakeState(State):
    def __init__(self, values):
        super().__init__('synthetic-context')
        self.values={};self.writes=[];self.fenced=False;self.lost=None;self.uid_counter=0;self.foreign_runtime=False
        self.runtime_history=[]
        self.closed_leases=set()
        for value in values:self.store(value)
        self.namespaces={name:'synthetic-'+name for name in ('kube-system','kodex-system','kodex-runtime')}

    def store(self, value):
        value=copy.deepcopy(value);metadata=value['metadata'];self.uid_counter+=1
        metadata.setdefault('uid','synthetic-'+str(self.uid_counter));metadata.setdefault('resourceVersion','1')
        if value['kind']=='Job':
            value['spec'].setdefault('selector',{'matchLabels':{'batch.kubernetes.io/controller-uid':metadata['uid']}})
        if value['kind']=='Deployment':
            metadata['generation']=metadata.get('generation',1)
            desired=value['spec'].get('replicas',1)
            value['status']={name:desired for name in ('replicas','updatedReplicas','readyReplicas','availableReplicas')}
            value['status']['observedGeneration']=metadata['generation']
        self.values[key(value)]=value

    def discover(self, _):pass

    def get(self, resource):return copy.deepcopy(self.values.get(key(resource)))

    def call(self, args, value=None):
        if args[:2]==['get','nodes']:
            return json.dumps({'items':[{'metadata':{'name':name,'uid':uid}} for name,uid in self.nodes.items()]}).encode()
        if args[:2]==['get','namespace']:
            name=args[2];return json.dumps({'metadata':{'name':name,'uid':self.namespaces[name]}}).encode()
        if 'exec'in args:
            database=args[args.index('-d')+1]
            return str({'control_plane':1,'internal_rpc_authority':2,'email_bridge':3}[database]).encode()
        if 'get'in args and 'pods'in args:
            if 'kodex-runtime'in args:
                items=copy.deepcopy(self.runtime_history)
                if self.foreign_runtime:items.append({'metadata':{'name':'foreign'},'spec':{'containers':[]}})
                return json.dumps({'items':items}).encode()
            deployment=next(v for v in self.values.values()if v['kind']=='Deployment')
            annotation=deployment['spec']['template']['metadata'].get('annotations',{})
            return json.dumps({'items':[{'metadata':{'annotations':annotation},'status':{'phase':'Running'}}]}).encode()
        if '--dry-run=server'in args:return b'{}'
        if args[0]=='create':
            assert self.fenced
            identity=key(value);assert identity not in self.values
            self.store(value);self.writes.append(identity)
        elif 'patch'in args:
            assert self.fenced
            name=args[args.index('patch')+2]
            current=next(copy.deepcopy(v)for v in self.values.values()if v['metadata']['name']==name)
            for operation in value:
                parts=operation['path'].split('/')[1:];target=current
                for part in parts[:-1]:target=target[part]
                field=parts[-1]
                if operation['op']=='test':assert target[field]==operation['value']
                elif operation['op']=='remove':target.pop(field)
                else:target[field]=copy.deepcopy(operation['value'])
            current['metadata']['resourceVersion']=str(int(current['metadata']['resourceVersion'])+1)
            if current['kind']=='Deployment':current['metadata']['generation']+=1
            self.store(current);self.writes.append(key(current))
        else:raise AssertionError(args)
        if self.lost == self.writes[-1]:self.lost=None;raise Rejected('SYNTHETIC_LOST_ACK')
        if args[0]=='create':return json.dumps(self.values[key(value)]).encode()
        return b'{}'


class FakeFence:
    def __init__(self,state,refuse=False,lose=False):self.state=state;self.refuse=refuse;self.lose=lose;self.pid=12345
    def __enter__(self):
        if self.refuse:raise Rejected('ACTIVE_RUNTIME_REJECTED')
        self.state.fenced=True;return self
    def ping(self):
        if self.lose:raise Rejected('PROVIDER_PROFILE_FENCE_LOST')
    def before_write(self):self.ping()
    def verify_preparations(self,entries):
        assert self.state.fenced
        delivery.verify_preparations(entries,json.dumps(self.state.preparations))
    def verify_retained_leases(self,refs):
        if not self.state.fenced or set(refs) != self.state.closed_leases:
            raise Rejected('RETAINED_RUNTIME_OWNER_STATE_REQUIRED')
    def __exit__(self,*_):self.state.fenced=False


class Tests(unittest.TestCase):
    def test_controller_stop_waits_for_observation_before_exact_pod_readback(self):
        before,_=self.reconciliation()
        state=FakeState(before)
        expected=state.get(before[1])
        expected['spec']['replicas']=0
        state.store(expected)
        current=state.values[key(expected)]
        observed=current['metadata']['generation']
        with patch.object(delivery,'controller_serving_readback',side_effect=[False,True]) as bridge:
            for change in ({'observedGeneration':observed-1},{'replicas':1},{'terminatingReplicas':1}):
                current['status']={'observedGeneration':observed,**change}
                self.assertFalse(delivery.controller_stopped(state,expected))
                bridge.assert_not_called()
            # В кластерах без счётчика завершающихся Pod проверка остаётся обязательной.
            current['status']={'observedGeneration':observed}
            self.assertFalse(delivery.controller_stopped(state,expected))
            current['status']['terminatingReplicas']=0
            self.assertTrue(delivery.controller_stopped(state,expected))
            self.assertEqual(bridge.call_count,2)
            bridge.assert_called_with(state,current,'stopped')

    def test_controller_replacement_before_bridge_rejects_old_lineage_loss(self):
        before,target=self.reconciliation();state=FakeState(before)
        expected=state.get(before[1])
        for mode in ('ready','stopped'):
            with self.subTest(mode=mode):
                expected['spec']['replicas']=0 if mode=='stopped' else 2
                state.store(expected)
                state.values[key(expected)]['metadata']['uid']='replacement'
                with patch.object(delivery,'controller_serving_readback') as bridge:
                    with self.assertRaisesRegex(Rejected,'PROVIDER_PROFILE_RESOURCE_UID_DRIFT'):
                        getattr(delivery,'controller_'+mode)(state,expected)
                    bridge.assert_not_called()

    def test_controller_replacement_after_stop_ack_never_changes_binding(self):
        before,target=self.reconciliation();state=FakeState(before)
        original=state.call
        def replace_after_write(args,value=None):
            result=original(args,value)
            if 'patch' in args and '--dry-run=server' not in args:
                state.values[key(before[1])]['metadata']['uid']='replacement'
            return result
        state.call=replace_after_write
        with tempfile.TemporaryDirectory() as directory:
            self.execute(state,before,target,directory,'plan',reconcile=True)
            with self.assertRaisesRegex(Rejected,'WRITE_READBACK_UID_DRIFT'):
                self.execute(state,before,target,directory,reconcile=True)
            self.assertEqual(state.writes,[key(before[1])])
            self.assertEqual(state.get(before[2])['spec'],before[2]['spec'])
            receipt=json.loads((Path(directory)/'operation.json').read_text())
            self.assertEqual(receipt['phase'],'PROVIDER_PROFILE_RECONCILIATION_REQUIRED')
            self.assertNotEqual(receipt['inventory'][key(before[1])]['uid'],'replacement')

    def test_explicit_kubeconfig_is_used_by_each_state_call_and_database_transport(self):
        with tempfile.TemporaryDirectory()as directory:
            kubeconfig=Path(directory)/'kubeconfig';kubeconfig.write_text('synthetic')
            state=State('selected',kubeconfig)
            with patch('portable_state.subprocess.run',return_value=SimpleNamespace(returncode=0,stdout=b'{}')) as run:
                state.call(['get','namespace','kodex-system'])
                self.assertEqual(run.call_args.args[0][:5],['kubectl','--kubeconfig',str(kubeconfig),'--context','selected'])
            command=delivery.postgres_command(state)
            self.assertEqual(command[:5],['kubectl','--kubeconfig',str(kubeconfig),'--context','selected'])
            self.assertIn('env',command);self.assertIn('-i',command);self.assertIn('--no-password',command)
            self.assertIn('postgresql',command)

    def test_explicit_forward_schema_pins_preserve_base_profile_and_reject_drift(self):
        before,target=self.reconciliation()
        for values in (before,target):
            next(r for r in values if r['metadata']['name']=='kodex-installation-profile')['data']['schema-heads.json']=json.dumps({**HEADS,'control-plane':99})
        state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,'plan',reconcile=True)
            self.execute(state,before,target,directory,'plan',reconcile=True,schema_heads=HEADS)
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,reconcile=True,schema_heads={**HEADS,'control-plane':3})
            self.assertFalse(state.writes)
            self.execute(state,before,target,directory,reconcile=True,schema_heads=HEADS,joined_checker=lambda *_:True)
            self.assertFalse(any('kodex-installation-profile' in name for name in state.writes))

    def reconciliation(self):
        before,_=profile_fixtures.Tests().changed_policy('')
        before.append(resources()[-1])
        return before,profile.reconcile_policy(before)

    def test_policy_reconciliation_joins_before_binding_and_preserves_history(self):
        before,target=self.reconciliation();state=FakeState(before)
        initial=state.get(before[0]);joins=[]
        def joined(state,stopped):
            self.assertTrue(state.fenced)
            self.assertEqual(state.get(stopped)['spec']['replicas'],0)
            self.assertEqual(state.get(before[2])['spec'],before[2]['spec'])
            joins.append(True);return True
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan',reconcile=True)
            result=self.execute(state,before,target,directory,reconcile=True,joined_checker=joined)
            self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED')
            self.assertEqual(joins,[True]);self.assertEqual(len(state.writes),5)
            self.assertEqual(state.get(before[0]),initial)
            self.assertEqual(state.get(target[-1])['data'],target[-1]['data'])
            count=len(state.writes)
            self.execute(state,before,target,directory,reconcile=True,joined_checker=joined)
            self.assertEqual(len(state.writes),count)

    def test_resume_after_kubernetes_updates_revision_of_stopped_template(self):
        before, target = self.reconciliation()
        source = before[1]
        desired = target[1]
        annotation = 'deployment.kubernetes.io/revision'
        for deployment in (source, desired):
            deployment['metadata'].setdefault('annotations', {})[annotation] = '24'
        state = FakeState(before)
        deployment_key = key(source)
        original_call = state.call

        def update_revision_after_template_write(args, value=None):
            result = original_call(args, value)
            if 'patch' in args and '--dry-run=server' not in args and state.writes[-1] == deployment_key:
                live = state.values[deployment_key]
                if live['spec']['replicas'] == 0 and live['spec']['template'] == desired['spec']['template']:
                    live['metadata']['annotations'][annotation] = '25'
                    live['metadata']['resourceVersion'] = str(int(live['metadata']['resourceVersion']) + 1)
                    raise Rejected('SYNTHETIC_LOST_ACK')
            return result

        state.call = update_revision_after_template_write
        with tempfile.TemporaryDirectory() as directory:
            self.execute(state, before, target, directory, 'plan', reconcile=True)
            with self.assertRaisesRegex(Rejected, 'SYNTHETIC_LOST_ACK'):
                self.execute(state, before, target, directory, reconcile=True, joined_checker=lambda *_: True)
            self.assertEqual(len(state.writes), 4)
            self.assertEqual(state.get(source)['metadata']['annotations'][annotation], '25')
            observed = self.execute(state, before, target, directory, 'readback', reconcile=True)
            self.assertEqual(observed['phase'], 'PROVIDER_PROFILE_NOT_READY_RECONCILIATION_REQUIRED')
            result = self.execute(state, before, target, directory, reconcile=True, resume=True, joined_checker=lambda *_: True)
            self.assertEqual(result['phase'], 'PROVIDER_PROFILE_APPLIED')
            self.assertEqual(state.writes[4:], [deployment_key])
            self.assertEqual(state.get(source)['spec']['replicas'], source['spec']['replicas'])
            self.assertEqual(state.get(source)['metadata']['annotations'][annotation], '25')

    def test_policy_reconciliation_stop_lost_ack_requires_readback_and_join(self):
        before,target=self.reconciliation();state=FakeState(before)
        controller=key(before[1])
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan',reconcile=True)
            state.lost=controller
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,reconcile=True,joined_checker=lambda *_:True)
            self.assertEqual(state.writes,[controller]);self.assertEqual(state.get(before[1])['spec']['replicas'],0)
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,reconcile=True,resume=True,joined_checker=lambda *_:True)
            self.execute(state,before,target,directory,'readback',reconcile=True)
            result=self.execute(state,before,target,directory,reconcile=True,resume=True,joined_checker=lambda *_:True)
            self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED')
            self.assertEqual(state.writes.count(key(target[-1])),1)

    def test_policy_reconciliation_unknown_join_never_changes_binding(self):
        before,target=self.reconciliation();state=FakeState(before)
        def unknown(*_):raise Rejected('SYNTHETIC_NODE_UNKNOWN')
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan',reconcile=True)
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,reconcile=True,joined_checker=unknown)
            self.assertEqual(state.writes,[key(before[1])])
            self.assertEqual(state.get(before[2])['spec'],before[2]['spec'])

    def test_stopped_runtime_requires_all_containers_and_exact_generated_identity(self):
        names=['role-runtime','provider-runtime','provider-credential-relay']
        pod={'metadata':{'name':'runtime-turn-'+'a'*16,'uid':'synthetic','namespace':'kodex-runtime',
            'labels':{'runtime.kodex.dev/managed':'true','runtime.kodex.dev/mode':'turn'},
            'annotations':{'runtime.kodex.dev/lease-ref':'lea_'+'b'*24}},
            'spec':{'serviceAccountName':'runtime-sa-'+'a'*16,'containers':[{'name':n} for n in names]},
            'status':{'phase':'Succeeded','containerStatuses':[{'name':n,'state':{'terminated':{'exitCode':0}}} for n in names]}}
        self.assertTrue(delivery.stopped_runtime_history(pod))
        for change in ('running','missing','unknown','foreign','ephemeral'):
            bad=copy.deepcopy(pod)
            if change=='running':bad['status']['containerStatuses'][0]['state']={'running':{}}
            elif change=='missing':bad['status']['containerStatuses'].pop()
            elif change=='unknown':bad['status']['reason']='NodeLost'
            elif change=='foreign':bad['spec']['serviceAccountName']='foreign'
            else:bad['spec']['ephemeralContainers']=[{'name':'debug'}]
            with self.subTest(change=change):self.assertFalse(delivery.stopped_runtime_history(bad))

    def test_retained_initialization_requires_complete_safe_physical_status(self):
        pod=retained_initialization_pod()
        ref=pod['metadata']['annotations']['runtime.kodex.dev/lease-ref']
        self.assertEqual(delivery.retained_initialization_lease(pod),ref)
        for change in ('name','hash','foreign-sa','unknown','running','sandbox','init-running',
                       'previous-start','missing','ephemeral','init-order','restart'):
            with self.subTest(change=change):
                bad=copy.deepcopy(pod)
                status=bad['status']
                if change=='name':bad['metadata']['name']='runtime-turn-'+'b'*16
                elif change=='hash':bad['metadata']['labels']['runtime.kodex.dev/execution-hash']='wrong'
                elif change=='foreign-sa':bad['spec']['serviceAccountName']='agent-runner'
                elif change=='unknown':status['reason']='NodeLost'
                elif change=='running':status['containerStatuses'][0]['state']={'running':{}}
                elif change=='sandbox':status['conditions'][2]['status']='True'
                elif change=='init-running':status['initContainerStatuses'][0]['state']={'running':{}}
                elif change=='previous-start':status['containerStatuses'][0]['lastState']={'terminated':{'exitCode':1}}
                elif change=='missing':status['initContainerStatuses'].pop()
                elif change=='ephemeral':bad['spec']['ephemeralContainers']=[{'name':'debug'}]
                elif change=='init-order':bad['spec']['initContainers'].reverse()
                else:bad['spec']['restartPolicy']='Always'
                self.assertIsNone(delivery.retained_initialization_lease(bad))

    def test_retained_initialization_uses_sandbox_teardown_after_failed_first_init(self):
        pod = retained_initialization_pod()
        expected = pod['metadata']['annotations']['runtime.kodex.dev/lease-ref']
        pod['spec']['nodeName'] = 'synthetic-node'
        status = pod['status']
        status.update(podIP='192.0.2.23', podIPs=[{'ip': '192.0.2.23'}])
        sandbox = next(c for c in status['conditions'] if c['type'] == 'PodReadyToStartContainers')
        failed = status['initContainerStatuses'][0]['state']['terminated']
        failed['exitCode'] = 1
        sandbox['lastTransitionTime'] = '2026-10-28T15:00:02Z'
        self.assertEqual(delivery.retained_initialization_lease(pod), expected)

        for change in ('initial-condition', 'no-transition', 'not-deleting', 'init-succeeded', 'both-started'):
            with self.subTest(change=change):
                candidate = copy.deepcopy(pod)
                current = candidate['status']
                sandbox = next(c for c in current['conditions'] if c['type'] == 'PodReadyToStartContainers')
                if change == 'initial-condition':
                    sandbox['lastTransitionTime'] = '2026-10-28T14:59:59Z'
                elif change == 'no-transition':
                    sandbox.pop('lastTransitionTime')
                elif change == 'not-deleting':
                    candidate['metadata'].pop('deletionTimestamp')
                elif change == 'init-succeeded':
                    current['initContainerStatuses'][0]['state']['terminated']['exitCode'] = 0
                else:
                    first, second = current['initContainerStatuses']
                    second['containerID'] = first['containerID']
                    second['state'] = copy.deepcopy(first['state'])
                self.assertIsNone(delivery.retained_initialization_lease(candidate))

    def test_retained_initialization_is_verified_before_plan_and_during_fenced_apply(self):
        self.check_retained_pod(retained_initialization_pod())

    def test_workspace_executor_requires_full_join_identity_and_closed_lease(self):
        pod = retained_initialization_pod()
        for field in ('annotations', 'labels'):
            pod['metadata'][field]['runtime.kodex.dev/workspace-storage-profile'] = 'SESSION_WORKSPACE_V2'
        pod['spec']['containers'].append({'name': 'workspace-executor'})
        for spec, status in (('initContainers', 'initContainerStatuses'), ('containers', 'containerStatuses')):
            pod['status'][status] = [
                {'name': c['name'], 'state': {'terminated': {'exitCode': int(c['name'] == 'role-runtime')}}}
                for c in pod['spec'][spec]]
        self.assertTrue(delivery.stopped_runtime_history(pod))
        self.check_retained_pod(pod)
        for change in ('running', 'missing', 'wrong-profile', 'lease', 'unknown', 'init', 'restart'):
            bad = copy.deepcopy(pod)
            statuses = bad['status']['containerStatuses']
            if change == 'running':
                statuses[-1]['state'] = {'running': {}}
            elif change == 'missing':
                statuses.pop()
            elif change == 'wrong-profile':
                bad['metadata']['labels'].pop('runtime.kodex.dev/workspace-storage-profile')
            elif change == 'lease':
                bad['metadata']['annotations']['runtime.kodex.dev/lease-ref'] = 'lea_'+'c'*24
            elif change == 'unknown':
                bad['spec']['containers'][-1]['name'] = statuses[-1]['name'] = 'other'
            elif change == 'init':
                bad['status']['initContainerStatuses'].pop()
            else:
                bad['spec']['restartPolicy'] = 'Always'
            with self.subTest(change=change):
                self.assertFalse(delivery.stopped_runtime_history(bad))

    def test_completed_preparation_requires_exact_handoff_and_recheck_under_fence(self):
        uid = '329d573e-25b8-4032-98f2-a005d23147e5'
        node = '509d573e-25b8-4032-98f2-a005d23147e5'
        digest, name, image = 'e'*64, 'runtime-image-preparation-'+'a'*16+'-2', 'local/runner@sha256:'+'1'*64
        pod = {
            'metadata': {'namespace':'kodex-runtime','uid':uid,'name':name,
                         'labels':{'runtime.kodex.dev/managed':'true','runtime.kodex.dev/mode':'image-preparation',
                                   'app.kubernetes.io/part-of':'kodex','app.kubernetes.io/component':'image-preparation'},
                         'annotations':{'runtime.kodex.dev/image-preparation-until':'800',
                                        'runtime.kodex.dev/image-preparation-input-digest':digest}},
            'spec': {'nodeName':'local','serviceAccountName':'agent-runner','restartPolicy':'Never',
                     'automountServiceAccountToken':False,'enableServiceLinks':False,
                     'volumes':[{'name':'prepare-role-scratch','emptyDir':{'medium':'Memory','sizeLimit':'8Mi'}}],
                     'containers':[{'name':'prepare-role','image':image,'args':['runtime-prepare-workspace'],
                                    'volumeMounts':[{'name':'prepare-role-scratch','mountPath':'/workspace'}]}]},
            'status': {'phase':'Succeeded','conditions':[{'type':k,'status':'False'} for k in
                        ('Ready','ContainersReady','PodReadyToStartContainers')],
                       'containerStatuses':[{'name':'prepare-role','ready':False,'started':False,'restartCount':0,
                            'imageID':image,'containerID':'cid','state':{'terminated':{'reason':'Completed',
                            'containerID':'cid','exitCode':0,'finishedAt':'2026-01-01T10:00:00Z'}}}]}}
        expected = [digest,uid,'local',node,name,'800',hashlib.sha256(image.encode()).hexdigest(),hashlib.sha256(image.encode()).hexdigest()]
        before,target=self.reconciliation()
        for change in ('success','expired','added','running','failed','token','mount','unknown','missing','fenced','uid','duplicate'):
            state=FakeState(before)
            state.nodes={'local':node}
            current=copy.deepcopy(pod)
            state.runtime_history=[current]
            state.preparations=[expected] if change!='fenced' else []
            if change=='running':current['status']['phase']='Running'
            if change=='failed':current['status']['containerStatuses'][0]['state']['terminated']['exitCode']=1
            if change=='token':current['spec']['automountServiceAccountToken']=True
            if change=='mount':current['spec']['volumes'][0]['hostPath']={'path':'/'}
            if change=='unknown':current['status']['conditions'][0]['status']='Unknown'
            if change=='duplicate':state.runtime_history.append(current)
            receipt=json.dumps([] if change=='missing' else [expected])
            with self.subTest(change=change),tempfile.TemporaryDirectory() as directory, \
                    patch.object(delivery,'read_owner_state',return_value=receipt):
                if change=='added':
                    state.runtime_history=[]
                    self.execute(state,before,target,directory,'plan',reconcile=True)
                    state.runtime_history=[current]
                    with self.assertRaisesRegex(Rejected,'RETAINED_RUNTIME_INVENTORY_DRIFT'):
                        self.execute(state,before,target,directory,reconcile=True)
                    self.assertFalse(state.writes)
                elif change not in ('success','expired','fenced','uid'):
                    with self.assertRaises(Rejected):self.execute(state,before,target,directory,'plan',reconcile=True)
                else:
                    self.execute(state,before,target,directory,'plan',reconcile=True)
                    if change in ('success','expired'):
                        if change=='expired':
                            state.runtime_history=[]
                        result=self.execute(state,before,target,directory,reconcile=True,joined_checker=lambda *_:True)
                        self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED')
                        self.assertEqual(state.runtime_history,[] if change=='expired' else [pod])
                        continue
                    if change=='uid':current['metadata']['uid']=node
                    with self.assertRaises(Rejected):self.execute(state,before,target,directory,reconcile=True)
                self.assertFalse(state.writes)

        # UID аренды и квитанции подготовки сохраняются в одном инвентаре.
        state=FakeState(before)
        state.nodes={'local':node}
        history=retained_initialization_pod()
        lease=history['metadata']['annotations']['runtime.kodex.dev/lease-ref']
        state.runtime_history=[history]
        entries={}
        for i in range(17):
            row=copy.deepcopy(pod)
            d=f'{i:064x}'
            row['metadata']['annotations']['runtime.kodex.dev/image-preparation-input-digest']=d
            row['metadata']['uid']=f'{i:08x}'+uid[8:]
            row['metadata']['name']=f'runtime-image-preparation-{i:016x}-2'
            entries[d]=[row['metadata']['uid'],'local',node,row['metadata']['name'],*expected[5:]]
            state.runtime_history.append(row)
        counts=[]
        def check(batch):
            counts.append(len(batch))
            delivery.preparation_sql(batch)
            delivery.verify_preparations(batch,json.dumps([[d,*entries[d]] for d in sorted(batch)]))
        observed=delivery.runtime_guard(state,before,True,lambda refs:self.assertEqual(refs,[lease]),check)
        self.assertEqual(counts,[8,8,1])
        self.assertEqual(observed,{lease:history['metadata']['uid'],**entries})
        known=json.loads(json.dumps(observed))
        delivery.check_retained_inventory(observed,known)
        known[d][-1]='wrong'
        with self.assertRaises(Rejected):delivery.check_retained_inventory(observed,known)

    def check_retained_pod(self, pod):
        before,target=self.reconciliation()
        ref=pod['metadata']['annotations']['runtime.kodex.dev/lease-ref']
        binding=next(row for row in target if row['kind']=='ValidatingAdmissionPolicyBinding')
        for change in ('none','unknown-owner','new-uid','fenced-owner-change','lost-binding-ack','retired-after-ack'):
            state=FakeState(before)
            state.closed_leases={ref}
            state.runtime_history=[copy.deepcopy(pod)]
            def read_owner(_state,_postgres,refs):
                self.assertFalse(state.fenced)
                self.assertEqual(refs,[ref])
                if change=='unknown-owner':
                    raise Rejected('RETAINED_RUNTIME_OWNER_STATE_REQUIRED')
            with self.subTest(change=change),tempfile.TemporaryDirectory() as directory, \
                    patch.object(delivery,'read_retained_leases',side_effect=read_owner):
                if change=='unknown-owner':
                    with self.assertRaisesRegex(Rejected,'RETAINED_RUNTIME_OWNER_STATE_REQUIRED'):
                        self.execute(state,before,target,directory,'plan',reconcile=True)
                    self.assertFalse(state.writes)
                    continue
                self.execute(state,before,target,directory,'plan',reconcile=True)
                snapshot=json.loads((Path(directory)/'plan.json').read_text())
                self.assertEqual(snapshot['retained_runtime'],{ref:pod['metadata']['uid']})
                if change=='new-uid':
                    state.runtime_history[0]['metadata']['uid']='329d573e-25b8-4032-98f2-a005d23147e5'
                if change=='fenced-owner-change':state.closed_leases.clear()
                lost_ack=change in ('lost-binding-ack','retired-after-ack')
                if lost_ack:state.lost=key(binding)
                if change!='none':
                    with self.assertRaises(Rejected):
                        self.execute(state,before,target,directory,reconcile=True,joined_checker=lambda *_:True)
                    if not lost_ack:
                        self.assertFalse(state.writes)
                        continue
                    self.execute(state,before,target,directory,'readback',reconcile=True)
                    if change=='retired-after-ack':state.runtime_history.clear()
                result=self.execute(state,before,target,directory,reconcile=True,joined_checker=lambda *_:True,resume=lost_ack)
                self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED')
                self.assertEqual(state.runtime_history,[] if change=='retired-after-ack' else [pod])

    def test_fence_loss_between_read_and_write_prevents_mutation(self):
        before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan')
            fence=FakeFence(state);original=state.get
            def get(resource):
                result=original(resource)
                if state.fenced and key(resource)==key(target[-1]):fence.lose=True
                return result
            state.get=get
            with self.assertRaises(Rejected):
                delivery.execute(state,before,target,Path(directory),'apply',{'context':'synthetic-context','previous_render_sha256':'a'*64,'render_sha256':'b'*64},maintenance=True,fence_factory=lambda:fence)
            self.assertFalse(state.writes)
            self.assertFalse(state.fenced)
            receipt=json.loads((Path(directory)/'operation.json').read_text())
            self.assertEqual(receipt['phase'],'PROVIDER_PROFILE_RECONCILIATION_REQUIRED')

    def execute(self,state,before,target,directory,mode='apply',**kwargs):
        return delivery.execute(state,before,target,Path(directory),mode,{'context':'synthetic-context','previous_render_sha256':'a'*64,'render_sha256':'b'*64},
            maintenance=True,fence_factory=lambda:FakeFence(state),ready_checker=lambda *_:True,**kwargs)

    def test_plan_then_fenced_apply_and_repeat_without_effect(self):
        before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            with self.assertRaises(Rejected):self.execute(state,before,target,directory)
            self.assertFalse(state.writes)
            self.assertEqual(self.execute(state,before,target,directory,'plan')['phase'],'PROVIDER_PROFILE_PLAN')
            result=self.execute(state,before,target,directory)
            self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED');self.assertEqual(len(state.writes),3)
            self.assertFalse(state.fenced)
            repeated=self.execute(state,before,target,directory)
            self.assertEqual(repeated['phase'],'PROVIDER_PROFILE_APPLIED');self.assertEqual(len(state.writes),3)
            receipt=json.loads((Path(directory)/'operation.json').read_text())
            self.assertEqual(receipt['attempts'][0]['fence'],'VERIFIED')
            self.assertEqual((Path(directory)/'operation.json').stat().st_mode&0o777,0o600)
            self.assertEqual(state.get(before[0])['data'],before[0]['data'])

    def test_disabled_forward_return_preserves_prior_projection_and_history(self):
        before=resources();enabled=profile.transform(before,profile.PROFILE);state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            first=Path(directory)/'enable';first.mkdir(mode=0o700)
            self.execute(state,before,enabled,first,'plan');self.execute(state,before,enabled,first)
            old_projection=state.get(enabled[-1])
            disabled=profile.transform(enabled,'');second=Path(directory)/'disable';second.mkdir(mode=0o700)
            self.execute(state,enabled,disabled,second,'plan')
            self.execute(state,enabled,disabled,second)
            self.assertEqual(profile.active(disabled),'')
            self.assertEqual(state.get(enabled[-1]),old_projection)
            self.assertEqual(state.get(before[0])['data'],before[0]['data'])

    def test_lost_create_ack_requires_readback_and_explicit_resume_without_second_create(self):
        before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan')
            created=key(target[-1]);state.lost=created
            with self.assertRaises(Rejected):self.execute(state,before,target,directory)
            self.assertEqual(state.writes,[created]);self.assertFalse(state.fenced)
            with self.assertRaises(Rejected):self.execute(state,before,target,directory,resume=True)
            observed=self.execute(state,before,target,directory,'readback')
            self.assertIn('RECONCILIATION_REQUIRED',observed['phase']);self.assertEqual(state.writes,[created])
            result=self.execute(state,before,target,directory,resume=True)
            self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED');self.assertEqual(state.writes.count(created),1)
            history=json.loads((Path(directory)/'operation.json').read_text())['attempts']
            self.assertEqual([x['phase']for x in history],['RECONCILIATION_REQUIRED','APPLIED'])

    def test_unknown_after_final_write_is_not_silently_replayed_or_called_verified(self):
        before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
        with tempfile.TemporaryDirectory()as directory:
            self.execute(state,before,target,directory,'plan');state.lost=key(target[1])
            with self.assertRaises(Rejected):self.execute(state,before,target,directory)
            observed=self.execute(state,before,target,directory,'readback')
            self.assertIn('RECONCILIATION_REQUIRED',observed['phase']);count=len(state.writes)
            result=self.execute(state,before,target,directory,resume=True)
            self.assertEqual(result['phase'],'PROVIDER_PROFILE_APPLIED');self.assertEqual(len(state.writes),count)

    def test_active_runtime_fence_loss_source_uid_and_plan_drift_refuse_before_write(self):
        for change in ('foreign-runtime','active-fence','lost-fence','source-uid','namespace','executable'):
            before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
            with self.subTest(change=change),tempfile.TemporaryDirectory()as directory:
                self.execute(state,before,target,directory,'plan')
                factory=lambda:FakeFence(state,refuse=change=='active-fence',lose=change=='lost-fence')
                if change=='foreign-runtime':state.foreign_runtime=True
                elif change=='source-uid':state.values[key(before[0])]['metadata']['uid']='foreign-policy'
                elif change=='namespace':state.namespaces['kodex-runtime']='foreign-namespace'
                elif change=='executable':state.values[key(before[1])]['spec']['template']['spec']['containers'][0]['image']='images.example.invalid/foreign:latest'
                with self.assertRaises(Rejected):delivery.execute(state,before,target,Path(directory),'apply',{'context':'synthetic-context','previous_render_sha256':'a'*64,'render_sha256':'b'*64},maintenance=True,fence_factory=factory)
                self.assertFalse(state.writes);self.assertFalse(state.fenced)

    def test_resume_rejects_replaced_resource_uid_and_drift_after_readback(self):
        for change in ('uid','data'):
            before=resources();target=profile.transform(before,profile.PROFILE);state=FakeState(before)
            with self.subTest(change=change),tempfile.TemporaryDirectory()as directory:
                self.execute(state,before,target,directory,'plan');state.lost=key(target[-1])
                with self.assertRaises(Rejected):self.execute(state,before,target,directory)
                self.execute(state,before,target,directory,'readback')
                if change=='uid':state.values[key(before[1])]['metadata']['uid']='foreign-controller'
                else:state.values[key(target[-1])]['data']['providerAppArmorProfile']='foreign'
                count=len(state.writes)
                with self.assertRaises(Rejected):self.execute(state,before,target,directory,resume=True)
                self.assertEqual(len(state.writes),count)

    def test_state_lock_private_mode_and_single_writer(self):
        with tempfile.TemporaryDirectory()as directory:
            root=Path(directory)/'operation'
            with delivery.state_lock(root):
                with self.assertRaises(BlockingIOError):
                    with delivery.state_lock(root):self.fail('second writer entered')
                delivery.private_json(root/'receipt.json',{'state':'INTENT'})
                delivery.private_json(root/'receipt.json',{'state':'OBSERVED'})
                self.assertEqual(json.loads((root/'receipt.json').read_text())['state'],'OBSERVED')
            (root/'receipt.json').chmod(0o644)
            with self.assertRaises(Rejected):delivery.private_json(root/'receipt.json',{})


if __name__=='__main__':unittest.main()
