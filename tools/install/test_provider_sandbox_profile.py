"""Runtime sandbox — отдельная bounded проекция, без изменения image admission и исторических Jobs."""
import copy
from pathlib import Path
import subprocess
import unittest
import yaml
import provider_sandbox_profile as profile
from deployment_profile import Rejected


def fixture():
    labels={'app.kubernetes.io/part-of':'kodex'}
    data={'nodeReadbackImage':'images.example.invalid/kodex/runner@sha256:'+'a'*64,'roleRuntimeContractRevision':'3','providerAppArmorProfile':'',
          'policyRevision':'1','orchestrationRevision':'b'*40,'requiredTools':'synthetic'}
    data['policySHA256']=profile.digest({k:v for k,v in data.items()if k!='orchestrationRevision'})
    return [dict(apiVersion='v1',kind='ConfigMap',metadata=dict(name=profile.SOURCE,namespace='kodex-system',labels=copy.deepcopy(labels)),immutable=True,data=data),
      dict(apiVersion='apps/v1',kind='Deployment',metadata=dict(name='runtime-controller',namespace='kodex-system',labels=copy.deepcopy(labels)),
        spec=dict(replicas=2,template=dict(metadata=dict(annotations={'synthetic':'unchanged'}),spec=dict(containers=[dict(name='runtime-controller',image='images.example.invalid/controller@sha256:'+'c'*64,env=[dict(name=profile.ENV,valueFrom=dict(configMapKeyRef=dict(name=profile.SOURCE,key='providerAppArmorProfile'))),dict(name='UNCHANGED',value='true')]),dict(name='guard',image='images.example.invalid/guard@sha256:'+'d'*64)])))),
      dict(apiVersion='admissionregistration.k8s.io/v1',kind='ValidatingAdmissionPolicyBinding',metadata=dict(name=profile.BINDING,labels=copy.deepcopy(labels)),
        spec=dict(policyName=profile.BINDING,validationActions=['Deny'],paramRef=dict(name=profile.SOURCE,namespace='kodex-system',parameterNotFoundAction='Deny'),matchResources=dict(namespaceSelector=dict(matchLabels={'kubernetes.io/metadata.name':'kodex-runtime'})))),
      dict(apiVersion='batch/v1',kind='Job',metadata=dict(name='synthetic-completed',namespace='kodex-system',labels=copy.deepcopy(labels)),spec=dict(template=dict(spec=dict(containers=[dict(name='history',image='images.example.invalid/job@sha256:'+'e'*64)]))))]


class Tests(unittest.TestCase):
    def test_existing_projection_can_forward_to_exact_preparation_repository(self):
        resources = fixture()
        source = resources[0]
        source['data'][profile.PREPARATION_REPOSITORY] = 'node-registry.example.invalid/kodex/roles'
        source['data']['policySHA256'] = profile.digest({k: v for k, v in source['data'].items()
                                                        if k not in ('policySHA256', 'orchestrationRevision')})
        legacy = profile.projection(source, profile.PROFILE, legacy=True)
        deployment, binding, reference = profile.targets(resources)
        reference['name'] = binding['spec']['paramRef']['name'] = legacy['metadata']['name']
        deployment['spec']['template']['metadata']['annotations'][profile.DIGEST] = legacy['metadata']['annotations'][profile.DIGEST]
        resources.append(legacy)
        self.assertEqual(profile.active(resources), profile.PROFILE)
        updated = profile.transform(resources, profile.PROFILE)
        self.assertEqual(updated[-1]['data'][profile.PREPARATION_REPOSITORY], source['data'][profile.PREPARATION_REPOSITORY])
        self.assertNotEqual(updated[-1]['metadata']['name'], legacy['metadata']['name'])
        self.assertEqual(profile.transition(resources, updated)[0], updated[-1])

    def test_live_readback_uses_exact_projection_and_controller_contract(self):
        for configured_profile in ('', profile.PROFILE):
            values = profile.transform(fixture(), configured_profile)
            current = values[-1]
            current['metadata'].update(uid='synthetic', resourceVersion='12', creationTimestamp='synthetic', managedFields=[])
            current['metadata']['annotations']['kubectl.kubernetes.io/last-applied-configuration'] = 'synthetic'
            self.assertEqual(profile.validate_live(values), configured_profile)
            for change in ('data', 'binary', 'owner', 'binding', 'marker', 'env', 'source'):
                bad = copy.deepcopy(values)
                if change == 'data': bad[-1]['data']['extra'] = 'rejected'
                elif change == 'binary': bad[-1]['binaryData'] = {'extra': 'rejected'}
                elif change == 'owner': bad[-1]['metadata']['ownerReferences'] = [{'uid': 'foreign'}]
                elif change == 'binding': bad[2]['spec']['validationActions'] = ['Warn']
                elif change == 'marker': bad[1]['spec']['template']['metadata']['annotations'][profile.DIGEST] = 'f' * 64
                elif change == 'env': bad[1]['spec']['template']['spec']['containers'][0]['env'][0]['valueFrom']['configMapKeyRef']['name'] = 'foreign'
                else: bad[0]['data']['requiredTools'] = 'changed'
                with self.subTest(change=change), self.assertRaises(Rejected):
                    profile.validate_live(bad)

    def changed_policy(self, configured_profile, resources=None):
        values = profile.transform(fixture() if resources is None else resources, configured_profile)
        new = copy.deepcopy(values[0])
        new['data']['nodeReadbackImage'] = 'images.example.invalid/kodex/runner@sha256:' + 'f' * 64
        new['data']['policyRevision'] = '2'
        new['data']['policySHA256'] = profile.digest({k: v for k, v in new['data'].items() if k not in ('policySHA256', 'orchestrationRevision')})
        new['metadata']['name'] = profile.SOURCE + '-' + new['data']['policySHA256'][:32]
        values.extend([new, dict(apiVersion='apps/v1', kind='Deployment', metadata=dict(name='image-admission-controller', namespace='kodex-system', labels={'app.kubernetes.io/part-of': 'kodex'}), spec=dict(template=dict(spec=dict(containers=[dict(name='image-admission-controller', env=[dict(name='IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP', value=new['metadata']['name'])])]))))])
        return values, new

    def contract_transition(self, references):
        resources = fixture()
        old = resources[0]
        old['metadata']['labels']['kodex.dev/owner-intent'] = 'true'
        old['data'].update(policyRevision='25', roleRuntimeContractRevision='5', roleRuntimeContractSHA256='1'*64,
                           trustedRoleBaseDigest='sha256:'+'a'*64)

        def seal(policy):
            data = policy['data']
            data['policySHA256'] = profile.digest({k: v for k, v in data.items()
                                                   if k not in ('policySHA256', 'orchestrationRevision')})
            return profile.SOURCE + '-' + data['policySHA256'][:32]

        seal(old)
        previous, new = self.changed_policy(profile.PROFILE, resources)
        previous[0]['metadata']['name'] = seal(previous[0])
        new['data'].update(policyRevision='26', roleRuntimeContractSHA256='2'*64, trustedRoleBaseDigest='sha256:'+'f'*64)
        new['metadata']['name'] = seal(new)
        previous[-1]['spec']['template']['spec']['containers'][0]['env'][0]['value'] = new['metadata']['name']
        historical = copy.deepcopy(old)
        historical['data']['policyRevision'] = '1'
        seal(historical)
        historical['metadata']['name'] = profile.SOURCE
        previous.append(historical)
        app = previous[1]['spec']['template']['spec']['containers'][0]
        app['env'].extend([{'name': profile.IMAGE_PREPARATION_ENV, 'value': 'true'},
                           {'name': profile.DEFAULT_RUNNER_ENV, 'valueFrom': {'configMapKeyRef': {
                               'name': previous[0]['metadata']['name'], 'key': 'nodeReadbackImage'}}}])
        for suffix, key in [('REVISION', 'roleRuntimeContractRevision'), ('SHA256', 'roleRuntimeContractSHA256')]:
            entry = {'name': 'RUNTIME_CONTROLLER_ROLE_RUNTIME_CONTRACT_' + suffix}
            if references:
                entry['valueFrom'] = {'configMapKeyRef': {'name': historical['metadata']['name'], 'key': key}}
            else:
                entry['value'] = old['data'][key]
            app['env'].append(entry)
        return previous, new

    def test_runner_contract_moves_in_sandbox_without_changing_projection_or_history(self):
        for references in (True, False):
            with self.subTest(references=references):
                previous, new = self.contract_transition(references)
                initial = copy.deepcopy(previous)
                desired = profile.reconcile_policy(previous)
                projection, binding, controller = profile.transition(previous, desired, reconcile=True)
                self.assertEqual(previous, initial)
                self.assertEqual(profile.reconcile_policy(desired), desired)
                self.assertNotIn('roleRuntimeContractSHA256', projection['data'])
                self.assertEqual(binding['spec']['validationActions'], ['Deny'])
                self.assertEqual(controller['spec']['template']['spec']['containers'][0]['env'][-3]
                                 ['valueFrom']['configMapKeyRef']['name'], new['metadata']['name'])
                env = controller['spec']['template']['spec']['containers'][0]['env'][-2:]
                if references:
                    self.assertEqual([entry['valueFrom']['configMapKeyRef'] for entry in env],
                                     [{'name': new['metadata']['name'], 'key': key}
                                      for key in ('roleRuntimeContractRevision', 'roleRuntimeContractSHA256')])
                else:
                    self.assertEqual([entry['value'] for entry in env], ['5', '2'*64])
                self.assertIn(previous[-1], desired)
                env[-1]['name'] = 'UNRELATED'
                with self.assertRaises(Rejected):
                    profile.transition(previous, desired, reconcile=True)

    def test_runner_contract_rejects_ambiguous_mixed_or_forged_predecessors(self):
        for fault in ('missing', 'duplicate', 'optional', 'wrong-key', 'secret', 'mixed', 'foreign',
                      'mutable', 'owner', 'stale', 'literal', 'unrelated-image', 'wrong-revision'):
            with self.subTest(fault=fault), self.assertRaises(Rejected):
                previous, new = self.contract_transition(fault != 'literal')
                env = previous[1]['spec']['template']['spec']['containers'][0]['env']
                if fault == 'missing':
                    env.pop()
                elif fault == 'duplicate':
                    env.append(copy.deepcopy(env[-1]))
                elif fault == 'optional':
                    env[-1]['valueFrom']['configMapKeyRef']['optional'] = True
                elif fault == 'wrong-key':
                    env[-1]['valueFrom']['configMapKeyRef']['key'] = 'policySHA256'
                elif fault == 'secret':
                    env[-1]['valueFrom'] = {'secretKeyRef': {'name': 'foreign', 'key': 'digest'}}
                elif fault == 'mixed':
                    env[-1] = {'name': env[-1]['name'], 'value': '1'*64}
                elif fault == 'foreign':
                    env[-1]['valueFrom']['configMapKeyRef']['name'] = previous[0]['metadata']['name']
                elif fault == 'mutable':
                    previous[-1]['immutable'] = False
                elif fault == 'owner':
                    previous[-1]['metadata']['labels'].pop('kodex.dev/owner-intent')
                elif fault == 'stale':
                    previous[-1]['data']['roleRuntimeContractSHA256'] = '3'*64
                elif fault == 'literal':
                    env[-1]['value'] = '9'*64
                else:
                    if fault == 'unrelated-image':
                        new['data']['trustedRoleBaseDigest'] = 'sha256:'+'a'*64
                    else:
                        new['data']['roleRuntimeContractRevision'] = '6'
                    profile.align_runner_contract(previous, previous[1], previous[0], new)
                    continue
                profile.reconcile_policy(previous)

    def test_default_and_contract_move_together_for_enabled_and_disabled_preparation(self):
        for enabled in ('false', 'true'):
            for literal in (True, False):
                with self.subTest(enabled=enabled, literal=literal):
                    previous, new = self.contract_transition(not literal)
                    env = previous[1]['spec']['template']['spec']['containers'][0]['env']
                    env[-4]['value'] = enabled
                    if literal:
                        env[-3] = {'name': profile.DEFAULT_RUNNER_ENV, 'value': previous[0]['data']['nodeReadbackImage']}
                    desired = profile.reconcile_policy(previous)
                    _, _, controller = profile.transition(previous, desired, reconcile=True)
                    after = controller['spec']['template']['spec']['containers'][0]['env']
                    self.assertEqual(after[-4]['value'], enabled)
                    if literal:
                        self.assertEqual(after[-3]['value'], new['data']['nodeReadbackImage'])
                        self.assertEqual(after[-1]['value'], new['data']['roleRuntimeContractSHA256'])
                        env[-3]['value'] = new['data']['nodeReadbackImage']
                    else:
                        self.assertEqual([entry['valueFrom']['configMapKeyRef']['name'] for entry in after[-3:]],
                                         [new['metadata']['name']]*3)
                        env[-3]['valueFrom']['configMapKeyRef']['name'] = profile.SOURCE
                    with self.assertRaises(Rejected):
                        profile.reconcile_policy(previous)

    def test_policy_reconciliation_preserves_profile_and_all_unrelated_resources(self):
        for configured_profile in ('', profile.PROFILE):
            for binding_moved in (False, True):
                values, new = self.changed_policy(configured_profile)
                if binding_moved:
                    values[2]['spec']['paramRef']['name'] = new['metadata']['name']
                before = copy.deepcopy(values)
                with self.assertRaises(Rejected):
                    profile.validate_render(values)
                actual = profile.reconcile_policy(values)
                self.assertEqual(values, before)
                self.assertEqual(profile.active(actual), configured_profile)
                self.assertEqual(profile.reconcile_policy(actual), actual)
                changed = {(r['kind'], r['metadata']['name']) for r in actual if r not in before}
                self.assertEqual(changed, {('ConfigMap', actual[-1]['metadata']['name']), ('Deployment', profile.DEPLOYMENT), ('ValidatingAdmissionPolicyBinding', profile.BINDING)})
                self.assertEqual(actual[-1], profile.projection(new, configured_profile))
                self.assertIn(before[0], actual)
                self.assertIn(before[3], actual)

    def test_runtime_preparation_rebases_default_with_closed_binding(self):
        values, new = self.changed_policy(profile.PROFILE)
        env = values[1]['spec']['template']['spec']['containers'][0]['env']
        env += [dict(name=profile.IMAGE_PREPARATION_ENV, value='true'),
                dict(name=profile.DEFAULT_RUNNER_ENV, valueFrom=dict(configMapKeyRef=dict(
                    name=values[0]['metadata']['name'], key='nodeReadbackImage')))]
        before = copy.deepcopy(values)
        desired = profile.reconcile_policy(values)
        self.assertEqual(values, before)
        changes = profile.transition(before, desired, reconcile=True)
        self.assertEqual(changes[1]['spec']['validationActions'], ['Deny'])
        runtime = changes[2]['spec']['template']['spec']['containers'][0]['env']
        self.assertEqual(runtime[-1]['valueFrom']['configMapKeyRef']['name'], new['metadata']['name'])
        self.assertEqual(profile.active(desired), profile.PROFILE)
        for mutate in (
                lambda items: items[-1]['valueFrom']['configMapKeyRef'].update(optional=True),
                lambda items: items[-1]['valueFrom']['configMapKeyRef'].update(name='unknown'),
                lambda items: items.append(copy.deepcopy(items[-1]))):
            changed = copy.deepcopy(values)
            mutate(changed[1]['spec']['template']['spec']['containers'][0]['env'])
            with self.assertRaises(Rejected):
                profile.reconcile_policy(changed)

    def test_installed_kustomize_runtime_preparation_rebases_default_from_env_from(self):
        root = Path(__file__).resolve().parents[2]
        raw = subprocess.run(['kubectl', '--kubeconfig=/dev/null', 'kustomize',
                              str(root / 'deploy/k8s/profiles/web-only')],
                             check=True, capture_output=True, timeout=15).stdout
        rendered = [resource for resource in yaml.safe_load_all(raw) if resource]
        resources = fixture()
        resources[1] = profile.one(rendered, 'Deployment', profile.DEPLOYMENT)
        bindings = [r for r in rendered if r['kind'] == 'ValidatingAdmissionPolicyBinding' and
                    r['metadata']['name'] == profile.BINDING]
        self.assertEqual(len(bindings), 1)
        # Штатный release renderer убирает namespace у cluster-scoped объектов после Kustomize.
        bindings[0]['metadata'].pop('namespace', None)
        resources[2] = bindings[0]
        config = profile.one(rendered, 'ConfigMap', 'runtime-controller-runtime')
        resources.append(config)
        container = next(c for c in resources[1]['spec']['template']['spec']['containers'] if c['name'] == profile.DEPLOYMENT)
        self.assertNotIn(profile.IMAGE_PREPARATION_ENV, {entry['name'] for entry in container['env']})
        self.assertIn({'configMapRef': {'name': config['metadata']['name']}}, container['envFrom'])
        self.assertEqual(config['data'][profile.IMAGE_PREPARATION_ENV], 'true')

        for configured in ('', profile.PROFILE):
            with self.subTest(configured=configured):
                previous, new = self.changed_policy(configured, resources)
                desired = profile.reconcile_policy(previous)
                _, binding, deployment = profile.transition(previous, desired, reconcile=True)
                runtime = next(c for c in deployment['spec']['template']['spec']['containers'] if c['name'] == profile.DEPLOYMENT)
                default = next(entry for entry in runtime['env'] if entry['name'] == profile.DEFAULT_RUNNER_ENV)
                self.assertEqual(default['valueFrom']['configMapKeyRef'],
                                 {'name': new['metadata']['name'], 'key': 'nodeReadbackImage'})
                self.assertEqual(runtime['envFrom'], container['envFrom'])
                self.assertEqual(binding['spec']['validationActions'], ['Deny'])
                self.assertEqual(profile.active(desired), configured)
                self.assertIn(config, desired)
                self.assertEqual(profile.reconcile_policy(desired), desired)

    def test_runtime_preparation_honors_literal_precedence_and_exact_env_from_sources(self):
        values, new = self.changed_policy(profile.PROFILE)
        container = values[1]['spec']['template']['spec']['containers'][0]
        inherited = {'configMapRef': {'name': 'runtime-controller-runtime'}}
        config = {'apiVersion': 'v1', 'kind': 'ConfigMap',
                  'metadata': {'name': 'runtime-controller-runtime', 'namespace': 'kodex-system',
                               'labels': {'app.kubernetes.io/part-of': 'kodex'}},
                  'data': {profile.IMAGE_PREPARATION_ENV: 'true'}}
        container['envFrom'] = [inherited]
        values.append(config)

        def default_policy(resources):
            runtime = resources[1]['spec']['template']['spec']['containers'][0]
            entry = next(item for item in runtime['env'] if item['name'] == profile.DEFAULT_RUNNER_ENV)
            return entry['valueFrom']['configMapKeyRef']['name']

        container['env'].append(dict(name=profile.DEFAULT_RUNNER_ENV, valueFrom=dict(configMapKeyRef=dict(
            name=values[0]['metadata']['name'], key='nodeReadbackImage'))))
        for literal, fallback, expected in (
                ('true', 'false', new['metadata']['name']),
                ('false', 'true', values[0]['metadata']['name'])):
            with self.subTest(literal=literal):
                config['data'][profile.IMAGE_PREPARATION_ENV] = fallback
                container['env'].append({'name': profile.IMAGE_PREPARATION_ENV, 'value': literal})
                self.assertEqual(default_policy(profile.reconcile_policy(values)), expected)
                container['env'].pop()

        config['data'][profile.IMAGE_PREPARATION_ENV] = 'true'
        ordered = copy.deepcopy(values)
        override = copy.deepcopy(config)
        override['metadata']['name'] = 'runtime-controller-override'
        override['data'] = {'IMAGE_PREPARATION': 'false'}
        ordered.append(override)
        ordered[1]['spec']['template']['spec']['containers'][0]['envFrom'].append(
            {'prefix': 'RUNTIME_CONTROLLER_', 'configMapRef': {'name': override['metadata']['name']}})
        self.assertEqual(default_policy(profile.reconcile_policy(ordered)), values[0]['metadata']['name'])

        for issue in ('missing', 'foreign-namespace', 'foreign-owner', 'duplicate', 'optional', 'secret', 'invalid'):
            with self.subTest(issue=issue), self.assertRaises(Rejected):
                bad = copy.deepcopy(values)
                bad_config = bad[-1]
                sources = bad[1]['spec']['template']['spec']['containers'][0]['envFrom']
                if issue == 'missing':
                    bad.pop()
                elif issue == 'foreign-namespace':
                    bad_config['metadata']['namespace'] = 'other'
                elif issue == 'foreign-owner':
                    bad_config['metadata']['labels'] = {}
                elif issue == 'duplicate':
                    bad.append(copy.deepcopy(bad_config))
                elif issue == 'optional':
                    sources[0]['configMapRef']['optional'] = True
                elif issue == 'secret':
                    sources.append({'secretRef': {'name': 'unsupported'}})
                else:
                    bad_config['data'][profile.IMAGE_PREPARATION_ENV] = 'yes'
                profile.reconcile_policy(bad)

    def test_policy_reconciliation_rejects_unproven_previous_state(self):
        for change in ('unknown-binding', 'warn', 'namespace', 'old-policy', 'projection', 'marker', 'source-missing', 'duplicate'):
            values, new = self.changed_policy('')
            current = next(r for r in values if r['metadata']['name'].startswith(profile.PREFIX))
            if change == 'unknown-binding': values[2]['spec']['paramRef']['name'] = 'foreign'
            elif change == 'warn': values[2]['spec']['validationActions'] = ['Warn']
            elif change == 'namespace': values[2]['spec']['paramRef']['namespace'] = 'foreign'
            elif change == 'old-policy': values[0]['data']['requiredTools'] = 'tampered'
            elif change == 'projection': current['data']['providerAppArmorProfile'] = profile.PROFILE
            elif change == 'marker': values[1]['spec']['template']['metadata']['annotations'][profile.DIGEST] = 'f' * 64
            elif change == 'source-missing': values.remove(values[0])
            else: values.append(copy.deepcopy(current))
            with self.subTest(change=change), self.assertRaises(Rejected):
                profile.reconcile_policy(values)

    def test_reconciliation_transition_rejects_other_profile_or_unrelated_delta(self):
        before,_=self.changed_policy('')
        desired=profile.reconcile_policy(before)
        self.assertEqual(len(profile.transition(before,desired,reconcile=True)),3)
        with self.assertRaises(Rejected):profile.transition(before,desired)
        for change in ('profile','sidecar','history','admission'):
            bad=copy.deepcopy(desired)
            if change=='profile':bad=profile.transform(bad,profile.PROFILE)
            elif change=='sidecar':bad[1]['spec']['template']['spec']['containers'][1]['image']='images.example.invalid/untrusted:latest'
            elif change=='history':bad[3]['spec']['template']['spec']['containers'][0]['image']='images.example.invalid/changed:latest'
            else:bad[2]['spec']['validationActions']=['Warn']
            with self.subTest(change=change),self.assertRaises(Rejected):profile.transition(before,bad,reconcile=True)

    def test_default_is_unchanged_for_either_engine(self):
        for engine in ('codex','opencode'):
            values=fixture();values[0]['data']['nodeReadbackImage']=values[0]['data']['nodeReadbackImage'].replace('/runner@','/'+engine+'@')
            data=values[0]['data'];data['policySHA256']=profile.digest({k:v for k,v in data.items()if k not in ('orchestrationRevision','policySHA256')})
            self.assertEqual(profile.transform(values),values)
            actual=profile.transform(values,profile.PROFILE)
            self.assertEqual(actual[0],values[0]);self.assertEqual(actual[3],values[3])
            self.assertEqual(profile.active(actual),profile.PROFILE)

    def test_exact_delta_idempotence_and_disabled_forward_return(self):
        values=fixture();before=copy.deepcopy(values);actual=profile.transform(values,profile.PROFILE)
        self.assertEqual(values,before);self.assertEqual(profile.transform(actual,profile.PROFILE),actual)
        touched=profile.transition(before,actual);self.assertEqual([r['kind']for r in touched],['ConfigMap','ValidatingAdmissionPolicyBinding','Deployment'])
        self.assertEqual(set(actual[-1]['data']),set(profile.FIELDS));self.assertTrue(actual[-1]['immutable'])
        self.assertEqual(actual[1]['spec']['template']['spec']['containers'][1],before[1]['spec']['template']['spec']['containers'][1])
        disabled=profile.transform(actual,'');self.assertEqual(profile.active(disabled),'');self.assertEqual(len(disabled),len(actual))
        self.assertEqual(disabled[0],before[0]);self.assertEqual(disabled[3],before[3]);profile.transition(actual,disabled)

    def test_reject_source_owner_namespace_digest_and_unpinned_image(self):
        for change in ('owner','namespace','immutable','digest','image','revision','duplicate'):
            values=fixture();source=values[0]
            if change=='owner':source['metadata']['labels']={}
            elif change=='namespace':source['metadata']['namespace']='foreign'
            elif change=='immutable':source['immutable']=False
            elif change=='digest':source['data']['policySHA256']='f'*64
            elif change=='image':source['data']['nodeReadbackImage']='images.example.invalid/runner:latest'
            elif change=='revision':source['data']['roleRuntimeContractRevision']='0'
            else:values.append(copy.deepcopy(source))
            if change in ('image','revision'):source['data']['policySHA256']=profile.digest({k:v for k,v in source['data'].items()if k not in ('policySHA256','orchestrationRevision')})
            with self.subTest(change=change),self.assertRaises(Rejected):profile.transform(values,profile.PROFILE)

    def test_reject_unknown_profile_and_binding_env_weakening(self):
        for bad in ('owner-profile','Unconfined','RuntimeDefault',True,{}):
            with self.assertRaises(Rejected):profile.transform(fixture(),bad)
        for change in ('allow','namespace','env','key','literal','duplicate'):
            values=fixture();binding=values[2];container=values[1]['spec']['template']['spec']['containers'][0]
            if change=='allow':binding['spec']['validationActions']=['Warn']
            elif change=='namespace':binding['spec']['paramRef']['namespace']='foreign'
            elif change=='env':container['env'][0]['valueFrom']['configMapKeyRef']['name']='foreign'
            elif change=='key':container['env'][0]['valueFrom']['configMapKeyRef']['key']='arbitrary'
            elif change=='literal':container['env'][0]={'name':profile.ENV,'value':profile.PROFILE}
            else:container['env'].append(copy.deepcopy(container['env'][0]))
            with self.subTest(change=change),self.assertRaises(Rejected):profile.transform(values,profile.PROFILE)

    def test_reject_projection_unknown_fields_wrong_anchor_and_stale_markers(self):
        for change in ('data','anchor','source','name','marker','duplicate','unbind'):
            values=profile.transform(fixture(),profile.PROFILE);projection=values[-1]
            if change=='data':projection['data']['untrusted']='true'
            elif change=='anchor':projection['data']['nodeReadbackImage']='images.example.invalid/foreign@sha256:'+'f'*64
            elif change=='source':projection['metadata']['annotations'][profile.SOURCE_DIGEST]='f'*64
            elif change=='name':projection['metadata']['name']+='foreign'
            elif change=='marker':values[1]['spec']['template']['metadata']['annotations'][profile.DIGEST]='f'*64
            elif change=='duplicate':values.append(copy.deepcopy(projection))
            else:values[2]['spec']['paramRef']['name']=profile.SOURCE
            with self.subTest(change=change),self.assertRaises(Rejected):profile.active(values)

    def test_transition_refuses_changes_outside_runtime_projection(self):
        for change in ('job','image','sidecar','replicas','policy'):
            values=fixture();actual=profile.transform(values,profile.PROFILE)
            if change=='job':actual[3]['spec']['template']['spec']['containers'][0]['image']='images.example.invalid/other:latest'
            elif change=='image':actual[1]['spec']['template']['spec']['containers'][0]['image']='images.example.invalid/controller:latest'
            elif change=='sidecar':actual[1]['spec']['template']['spec']['containers'][1]['env']=[dict(name='UNTRUSTED',value='true')]
            elif change=='replicas':actual[1]['spec']['replicas']=0
            else:actual[0]['data']['requiredTools']='changed'
            with self.subTest(change=change),self.assertRaises(Rejected):profile.transition(values,actual)

    def test_registry_rebase_preserves_profile_and_new_content_bound_identity(self):
        previous=profile.transform(fixture(),profile.PROFILE);updated=copy.deepcopy(previous)
        data=updated[0]['data'];data['nodeReadbackImage']='internal.example.invalid/runner@sha256:'+'a'*64
        data['policySHA256']=profile.digest({k:v for k,v in data.items()if k not in ('policySHA256','orchestrationRevision')})
        with self.assertRaises(Rejected):profile.active(updated)
        current=profile.rebase(updated,previous)
        self.assertEqual(profile.active(current),profile.PROFILE)
        self.assertNotEqual(current[-1]['metadata']['name'],previous[-1]['metadata']['name'])
        self.assertEqual(current[-1]['data']['nodeReadbackImage'],data['nodeReadbackImage'])
        self.assertEqual(current[0],updated[0]);self.assertEqual(current[3],updated[3])


    def test_versioned_source_rebases_projection_and_preserves_historical_policy(self):
        previous=profile.transform(fixture(), '');updated=copy.deepcopy(previous)
        new=copy.deepcopy(updated[0]);new['data']['nodeReadbackImage']='images.example.invalid/kodex/runner@sha256:'+'f'*64
        new['data']['policyRevision']='2';new['data']['policySHA256']=profile.digest({k:v for k,v in new['data'].items()if k not in ('policySHA256','orchestrationRevision')})
        new['metadata']['name']=profile.SOURCE+'-'+new['data']['policySHA256'][:32]
        updated.append(new);updated.append(dict(apiVersion='apps/v1',kind='Deployment',metadata=dict(name='image-admission-controller',namespace='kodex-system',labels={'app.kubernetes.io/part-of':'kodex'}),spec=dict(template=dict(spec=dict(containers=[dict(name='image-admission-controller',env=[dict(name='IMAGE_ADMISSION_CONTROLLER_POLICY_CONFIG_MAP',value=new['metadata']['name'])])])))))
        current=profile.rebase(updated,previous)
        self.assertEqual(profile.active(current),'');self.assertEqual(current[0],previous[0])
        self.assertEqual(current[-1]['data']['nodeReadbackImage'],new['data']['nodeReadbackImage'])
        self.assertEqual(current[-1]['metadata']['annotations'][profile.SOURCE_DIGEST],new['data']['policySHA256'])
        stale=copy.deepcopy(current);stale[-1]=copy.deepcopy(previous[-1])
        with self.assertRaises(Rejected):profile.active(stale)
        wrong=copy.deepcopy(updated);wrong[-1]['spec']['template']['spec']['containers'][0]['env'][0]['value']=profile.SOURCE+'-'+'0'*32
        with self.assertRaises(Rejected):profile.source_policy(wrong)


if __name__=='__main__':unittest.main()
