"""Optional ClamAV не подменяет scanner verdict и не требует AV PVC при disabled."""
import copy
import unittest
import subprocess
import sys
import tempfile
from pathlib import Path
import yaml
import json
from unittest.mock import patch
from deployment_profile import Rejected
import clamav_profile as profile


def fixture():
    def resource(kind,name,spec):
        return {'apiVersion':'apps/v1'if kind=='Deployment'else'batch/v1'if kind=='CronJob'else'v1', 'kind':kind,
                'metadata':{'name':name,'namespace':'kodex-system','labels':{'app.kubernetes.io/part-of':'kodex'}},'spec':spec}
    volumes=[{'name':'skill-scanner-config','configMap':{'name':'control-plane-skill-scanner'}},
             {'name':'skill-scanner-socket','emptyDir':{}},{'name':'skill-scanner-tmp','emptyDir':{}},
             {'name':'skill-scanner-database','persistentVolumeClaim':{'claimName':'clamav-database','readOnly':True}},
             {'name':'server-tls','secret':{'secretName':'synthetic-tls'}}]
    main={'name':'control-plane','image':'registry.example.invalid/app@sha256:'+'b'*64,
          'env':[{'name':'CONTROL_PLANE_SKILL_SCANNER_SOCKET','value':'/run/kodex-skill-scanner/clamd.sock'}],
          'volumeMounts':[{'name':'skill-scanner-socket','mountPath':'/run/kodex-skill-scanner'},{'name':'server-tls','mountPath':'/tls','readOnly':True}]}
    scanner={'name':'skill-scanner','image':'docker.io/clamav/clamav@sha256:'+'a'*64,'command':['/usr/sbin/clamd']}
    control=resource('Deployment','control-plane',{'replicas':3,'template':{'metadata':{},'spec':{'containers':[main,scanner],'volumes':volumes}}})
    gateway=resource('Deployment','clamav-egress-gateway',{'replicas':2,'template':{'spec':{'containers':[{'name':'gateway','image':'registry.example.invalid/gateway@sha256:'+'c'*64}]}}})
    updater=resource('CronJob','clamav-db-updater',{'schedule':'7 * * * *','jobTemplate':{'spec':{'template':{'spec':{'containers':[{'name':'freshclam','image':scanner['image']}],'restartPolicy':'Never'}}}}})
    return [control,gateway,updater,resource('PersistentVolumeClaim','clamav-database',{'accessModes':['ReadWriteMany']}),
            resource('PersistentVolumeClaim','unrelated-data',{'accessModes':['ReadWriteOnce']})]


class ClamAVProfile(unittest.TestCase):
    def test_supervised_render_and_bootstrap_are_stable_across_profiles(self):
        base = Path(__file__).resolve().parents[2] / 'deploy/k8s/base'
        resources = fixture()
        for index, file in [(0, 'control-plane/deployment.yaml'), (2, 'clamav-db-updater/cronjob.yaml')]:
            resources[index]['spec'] = yaml.safe_load((base / file).read_text())['spec']
        self.assertEqual(profile.transform(resources), resources)
        local = profile.transform(resources, storage_profile='node-local-rwo')
        self.assertEqual(profile.transform(local, storage_profile='node-local-rwo'), local)
        self.assertEqual(local[-1]['spec']['template']['spec']['containers'][0]['env'],
                         [{'name': 'KODEX_CLAMAV_BOOTSTRAP', 'value': 'true'}])
        self.assertNotIn('env', resources[2]['spec']['jobTemplate']['spec']['template']['spec']['containers'][0])
        disabled = profile.transform(resources, 'disabled')
        self.assertEqual(profile.transform(disabled, 'disabled'), disabled)
        pod = disabled[0]['spec']['template']['spec']
        self.assertFalse(any(m['name'] in profile.VOLUMES for c in pod['containers'] for m in c.get('volumeMounts', [])))
        for key in ['command', 'args', 'startupProbe', 'livenessProbe', 'readinessProbe', 'control-plane', 'skill-scanner']:
            broken = copy.deepcopy(resources)
            pod = broken[0]['spec']['template']['spec']
            if key in ['control-plane', 'skill-scanner']:
                container = next(c for c in pod['containers'] if c['name'] == key)
                next(m for m in container['volumeMounts'] if m['name'] == 'skill-scanner-database')['readOnly'] = False
            else:
                next(c for c in pod['containers'] if c['name'] == 'skill-scanner')[key] = ['false']
            with self.subTest(key=key), self.assertRaises(Rejected):
                profile.transform(broken)

    def test_update_persists_only_closed_status_and_separates_bootstrap_from_cron(self):
        source = Path(__file__).resolve().parents[2] / 'deploy/k8s/base/clamav-db-updater/update.sh'
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            script = source.read_text().replace('db=/var/lib/clamav', 'db="$TEST_ROOT"')
            (root/'update.sh').write_text(script)
            (root/'freshclam').write_text('''#!/bin/sh
case "$*" in
  *--version*) printf 'ClamAV 1.5.4/%s/%s\\n' "$(cat "$TEST_ROOT/version")" "$STAMP" ;;
  *) echo "$NEXT" > "$TEST_ROOT/version"; echo "$MESSAGE"; exit "$RC" ;;
esac
''')
            (root/'date').write_text('''#!/bin/sh
if [ "$2" = -D ]; then
  case "$5" in cooldown) echo 1800060000 ;; '') exit 1 ;; *) echo "$5" ;; esac
else
  echo 1800000000
fi
''')
            for name in ['date','freshclam']:
                (root/name).chmod(0o700)
            status = root/'.kodex-update'
            (root/'version').write_text('100')
            status.write_text('unknown input never copied')
            def attempt(expected, number, rc=0, message='', age=0, bootstrap=False, success=1800000000):
                env = dict(PATH=folder + ':/usr/bin:/bin', TEST_ROOT=folder, NEXT=str(number), STAMP=str(1800000000-age),
                           MESSAGE=message + ' private-marker', RC=str(rc), KODEX_CLAMAV_BOOTSTRAP=str(bootstrap).lower())
                result = subprocess.run(['sh',str(root/'update.sh')],env=env,capture_output=True,text=True,timeout=5)
                self.assertEqual(result.returncode, int(expected not in ['CURRENT','UPDATED'] and not bootstrap), result.stderr)
                self.assertNotIn('private-marker', result.stdout+result.stderr+status.read_text())
                next_time = 1800060000 if 'cool-down' in message else 1800000000
                next_time = ((next_time - 420)//21600 + 1)*21600 + 420
                self.assertEqual(status.read_text(), f'{expected} 1800000000 {success} {next_time} {number}\n')
            attempt('CURRENT', 100, success=0)
            attempt('UPDATED', 101)
            attempt('CURRENT', 101, age=604800)
            attempt('STALE', 101, age=604801)
            attempt('CURRENT', 101, age=-86400)
            attempt('STALE', 101, age=-86401)
            attempt('FAILED', 101, rc=2)
            attempt('CDN_BLOCKED', 101, rc=1, message='HTTP/1.1 403 Forbidden')
            attempt('CDN_BLOCKED', 101, message='You are still on cool-down until after: cooldown\n')
            attempt('CDN_BLOCKED', 101, rc=1, message='HTTP/2 429', bootstrap=True)
            attempt('FAILED', 101, rc=2, bootstrap=True)
            attempt('UPDATED', 102, message='Cool-down expired, ok to try again.')

    def test_cli_check_never_materializes_or_ignores_disabled_mode_for_other_operations(self):
        from test_authority_registry import fixture as authority_fixture
        with tempfile.TemporaryDirectory()as directory:
            render=Path(directory)/'synthetic.yaml';raw=yaml.safe_dump_all(authority_fixture()+fixture()).encode();render.write_bytes(raw)
            tool=Path(profile.__file__)
            checked=subprocess.run([sys.executable,str(tool),'--check','--render',str(render),'--mode','disabled'],capture_output=True)
            self.assertNotEqual(checked.returncode,0);self.assertEqual(render.read_bytes(),raw)
            configuration=Path(directory)/'configuration.json';configuration.write_text(json.dumps({'schema':'kodex.authority-registry/v1','source_revision':1}))
            command=[sys.executable,str(tool.parent/'authority_registry.py'),'render','--render',str(render),'--configuration',str(configuration),'--clamav-mode','disabled']
            rejected=subprocess.run(command,capture_output=True)
            self.assertNotEqual(rejected.returncode,0);self.assertIn(b'Authority registry profile rejected',rejected.stderr)
            self.assertEqual(render.read_bytes(),raw)
            accepted=subprocess.run(command[:-1]+['enabled'],capture_output=True)
            self.assertEqual(accepted.returncode,0);self.assertNotEqual(render.read_bytes(),raw)
        broken=fixture();broken[0]['spec']['template']['spec']['containers'].pop()
        with self.assertRaises(Rejected):profile.transform(broken,'enabled')

    def test_default_preserves_resources_and_disabled_removes_only_scanner_dependencies(self):
        before=fixture();original=copy.deepcopy(before);self.assertEqual(profile.transform(before),before)
        desired=profile.transform(before,'disabled');self.assertEqual(before,original);self.assertEqual(profile.transform(desired,'disabled'),desired)
        cp=profile.one(desired,'Deployment','control-plane');pod=cp['spec']['template']['spec']
        self.assertEqual([c['name']for c in pod['containers']],['control-plane'])
        self.assertEqual(pod['containers'][0]['env'],before[0]['spec']['template']['spec']['containers'][0]['env'])
        self.assertEqual(pod['containers'][0]['volumeMounts'],[{'name':'server-tls','mountPath':'/tls','readOnly':True}])
        self.assertEqual(pod['volumes'],[{'name':'server-tls','secret':{'secretName':'synthetic-tls'}}])
        self.assertTrue(profile.one(desired,'CronJob','clamav-db-updater')['spec']['suspend'])
        self.assertEqual(profile.one(desired,'Deployment','clamav-egress-gateway')['spec']['replicas'],0)
        self.assertFalse(any(r['kind']=='PersistentVolumeClaim'and r['metadata']['name']=='clamav-database'for r in desired))
        self.assertIn(before[-1],desired)
        with self.assertRaises(Rejected):profile.transform(desired,'enabled')

    def test_mirror_profile_pins_exact_hosts_and_keeps_owner_payload_out_of_git(self):
        path = Path(__file__).resolve().parents[2] / 'deploy/k8s/base/clamav-db-updater'
        before = fixture()
        for name, file_name in [('clamav-db-updater-config', 'freshclam.conf'), ('clamav-egress-policy', 'policy.json')]:
            before.append({'kind': 'ConfigMap', 'metadata': {'name': name, 'namespace': 'kodex-system'},
                           'data': {file_name:(path/file_name).read_text()}})
        updater_pod = profile.one(before, 'CronJob', 'clamav-db-updater')['spec']['jobTemplate']['spec']['template']['spec']
        updater_pod['volumes'] = [{'name':'database','persistentVolumeClaim':{'claimName':'clamav-database'}}]
        mirror = 'https://mirror.example.invalid/clamav'
        urls = mirror + ',https://database.clamav.net'
        result = profile.transform(before, storage_profile='node-local-rwo', mirrors=urls)
        self.assertEqual(profile.transform(result, storage_profile='node-local-rwo', mirrors=urls), result)
        policy = json.loads(profile.one(result, 'ConfigMap', 'clamav-egress-policy')['data']['policy.json'])
        self.assertEqual(policy['spec']['destinations'], [{'hostname':'database.clamav.net','port':443},
                                                       {'hostname':'mirror.example.invalid','port':443}])
        updater = profile.one(result, 'ConfigMap', 'clamav-db-updater-config')['data']['freshclam.conf']
        self.assertIn('PrivateMirror ' + mirror + '\n', updater)
        self.assertIn('TestDatabases yes\n', updater)
        job = next(item for item in result if item['kind'] == 'Job')
        self.assertNotIn('KODEX_CLAMAV_UI_MIRRORS', {e['name'] for e in job['spec']['template']['spec']['containers'][0]['env']})
        with self.assertRaises(Rejected):
            profile.transform(before, mode='disabled', mirrors=urls)
        with self.assertRaises(Rejected):
            profile.transform(before, artifact_mode='disabled', mirrors=urls)
        for candidate in ('https://127.0.0.1', 'https://mirror.example.invalid:443',
                          'https://mirror.example.invalid/../outside', urls+','+mirror):
            with self.subTest(candidate=candidate), self.assertRaises(Rejected):
                profile.transform(before, mirrors=candidate)

    def test_artifact_exception_is_explicit_and_does_not_reenable_scanner(self):
        before=fixture()
        required=profile.transform(before,'disabled')
        optional=profile.transform(before,'disabled','disabled')
        self.assertEqual(profile.transform(optional,'disabled','disabled'),optional)
        cp=profile.one(optional,'Deployment','control-plane')
        pod=cp['spec']['template']['spec']
        self.assertEqual([c['name'] for c in pod['containers']],['control-plane'])
        modes=[e for e in pod['containers'][0]['env'] if e['name']=='CONTROL_PLANE_ARTIFACT_ANTIVIRUS_MODE']
        self.assertEqual(modes,[{'name':'CONTROL_PLANE_ARTIFACT_ANTIVIRUS_MODE','value':'disabled'}])
        self.assertNotEqual(optional,required)
        self.assertEqual(profile.transform(before),before)
        with self.assertRaises(Rejected):profile.transform(optional,'disabled')
        with self.assertRaises(Rejected):profile.transform(before,'disabled','auto')
        duplicate=copy.deepcopy(optional)
        profile.one(duplicate,'Deployment','control-plane')['spec']['template']['spec']['containers'][0]['env'].append(modes[0])
        with self.assertRaises(Rejected):profile.transform(duplicate,'disabled','disabled')

    def test_foreign_scanner_claim_namespace_and_volume_consumer_are_rejected(self):
        for mode in ['image','claim','namespace','consumer','missing','duplicate','invalid-mode']:
            value=fixture();pod=value[0]['spec']['template']['spec']
            if mode=='image':pod['containers'][1]['image']='registry.example.invalid/unpinned'
            elif mode=='claim':pod['volumes'][3]['persistentVolumeClaim']['claimName']='foreign-data'
            elif mode=='namespace':value[0]['metadata']['namespace']='another-project'
            elif mode=='consumer':pod['containers'].append({'name':'another-worker','volumeMounts':[{'name':'skill-scanner-database','mountPath':'/data'}]})
            elif mode=='missing':pod['containers'].pop()
            elif mode=='duplicate':value.append(copy.deepcopy(value[0]))
            with self.subTest(mode=mode),self.assertRaises(Rejected):profile.transform(value,'unknown'if mode=='invalid-mode'else'disabled')

    def test_marked_disabled_profile_does_not_accept_active_updater_or_foreign_dependency(self):
        for mode in ['updater','gateway','volume','mount']:
            value=profile.transform(fixture(),'disabled');pod=value[0]['spec']['template']['spec']
            if mode=='updater':profile.one(value,'CronJob','clamav-db-updater')['spec']['suspend']=False
            elif mode=='gateway':profile.one(value,'Deployment','clamav-egress-gateway')['spec']['replicas']=1
            elif mode=='volume':pod['volumes'].append({'name':'skill-scanner-database','emptyDir':{}})
            else:pod['containers'][0]['volumeMounts'].append({'name':'skill-scanner-socket','mountPath':'/scanner'})
            with self.subTest(mode=mode),self.assertRaises(Rejected):profile.transform(value,'disabled')

    def test_resume_requires_explicit_disabled_mode_and_preserves_history_and_runtime_fences(self):
        import authority_registry as registry
        from test_authority_registry import fixture as authority_fixture,FakeState
        before=registry.observability_profile.transform(registry.transform(authority_fixture(),{'schema':'kodex.authority-registry/v1','source_revision':1})+fixture(),True)
        desired=profile.transform(before,'disabled');state=FakeState(before)
        state.current['internal-rpc-authority-publisher']['spec']['replicas']=2
        state.published_state=dict(rotation_count=1,snapshot_count=1,fence_allows=True,matching_count=1)
        state.live_deployments=[r for r in before if r['kind']=='Deployment']
        with patch.object(registry,'verify_schemas'):
            with self.assertRaisesRegex(Rejected,'EXACT_BOOTSTRAP_PROFILE_DELTA_REQUIRED'):registry.verify_workload_resume(state,desired,before)
            self.assertEqual(registry.verify_workload_resume(state,desired,before,clamav_mode='disabled')['deployments'],3)
            state.runtime_pods=[{'metadata':{'name':'active-runtime'}}]
            with self.assertRaisesRegex(Rejected,'UNSTARTED_INSTALLATION_WARM_REQUIRED'):registry.verify_workload_resume(state,desired,before,clamav_mode='disabled')

    def test_local_storage_preserves_scanning_and_rejects_unpinned_consumers(self):
        before=fixture();before[2]['spec']['jobTemplate']['spec']['template']['spec']['volumes']=[{'name':'database','persistentVolumeClaim':{'claimName':'clamav-database'}}]
        original=copy.deepcopy(before)
        desired=profile.transform(before,storage_profile='node-local-rwo')
        self.assertEqual(before,original)
        self.assertEqual(profile.transform(desired,storage_profile='node-local-rwo'),desired)
        self.assertEqual(desired[0]['spec']['template']['spec']['containers'],before[0]['spec']['template']['spec']['containers'])
        self.assertEqual(desired[2]['spec']['schedule'],before[2]['spec']['schedule'])
        jobs=[r for r in desired if r['kind']=='Job'];self.assertEqual(len(jobs),1)
        self.assertEqual(jobs[0]['spec'],desired[2]['spec']['jobTemplate']['spec'])
        corrupt=copy.deepcopy(desired);corrupt[-1]['spec']['template']['spec']['containers'][0]['image']='foreign.invalid:latest'
        with self.assertRaisesRegex(Rejected,'EXACT_CLAMAV_BOOTSTRAP'):profile.transform(corrupt,storage_profile='node-local-rwo')
        self.assertNotIn('suspend',desired[2]['spec'])
        self.assertEqual(profile.one(desired,'PersistentVolumeClaim',profile.LOCAL_CLAIM)['spec']['accessModes'],['ReadWriteOnce'])
        self.assertIn(before[-1],desired)
        with self.assertRaises(Rejected):profile.transform(desired)
        with self.assertRaises(Rejected):profile.transform(before,mode='disabled',storage_profile='node-local-rwo')
        for mode in ['foreign','collision','readwrite','provenance','access']:
            value=copy.deepcopy(before)
            if mode=='foreign':value[1]['spec']['template']['spec']['volumes']=[{'name':'foreign','persistentVolumeClaim':{'claimName':'clamav-database'}}]
            elif mode=='collision':value.append({'kind':'PersistentVolumeClaim','metadata':{'name':profile.LOCAL_CLAIM},'spec':{}})
            elif mode=='readwrite':value[0]['spec']['template']['spec']['volumes'][3]['persistentVolumeClaim']['readOnly']=False
            elif mode=='provenance':value[2]['metadata']['annotations']={profile.STORAGE_ANNOTATION:'node-local-rwo'}
            else:value[3]['spec']['accessModes']=['ReadOnlyMany']
            with self.subTest(mode=mode),self.assertRaises(Rejected):profile.transform(value,storage_profile='node-local-rwo')

    def test_local_storage_resume_keeps_authority_and_requires_explicit_profile(self):
        import authority_registry as registry
        from test_authority_registry import fixture as authority_fixture,FakeState
        assets=fixture();assets[2]['spec']['jobTemplate']['spec']['template']['spec']['volumes']=[{'name':'database','persistentVolumeClaim':{'claimName':'clamav-database'}}]
        before=registry.observability_profile.transform(registry.transform(authority_fixture(),{'schema':'kodex.authority-registry/v1','source_revision':1})+assets,True)
        desired=profile.transform(before,storage_profile='node-local-rwo');state=FakeState(before)
        state.current['internal-rpc-authority-publisher']['spec']['replicas']=2
        state.published_state=dict(rotation_count=1,snapshot_count=1,fence_allows=True,matching_count=1)
        state.live_deployments=[r for r in before if r['kind']=='Deployment']
        with patch.object(registry,'verify_schemas'):
            with self.assertRaisesRegex(Rejected,'EXACT_BOOTSTRAP_PROFILE_DELTA_REQUIRED'):registry.verify_workload_resume(state,desired,before)
            self.assertEqual(registry.verify_workload_resume(state,desired,before,clamav_storage_profile='node-local-rwo')['deployments'],3)
            self.assertEqual(registry.verify_workload_resume(state,desired,before,clamav_storage_profile='node-local-rwo',preserve_observability_profile=True)['deployments'],3)
            drift=copy.deepcopy(desired);drift[0]['metadata']['labels']['foreign-observability']='changed'
            with self.assertRaisesRegex(Rejected,'EXACT_BOOTSTRAP_PROFILE_DELTA_REQUIRED'):registry.verify_workload_resume(state,drift,before,clamav_storage_profile='node-local-rwo',preserve_observability_profile=True)
            state.runtime_pods=[{'metadata':{'name':'active-runtime'}}]
            with self.assertRaisesRegex(Rejected,'UNSTARTED_INSTALLATION_WARM_REQUIRED'):registry.verify_workload_resume(state,desired,before,clamav_storage_profile='node-local-rwo')


if __name__=='__main__':unittest.main()
