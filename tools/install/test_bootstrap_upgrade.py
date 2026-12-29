"""Forward upgrade не повторяет historical effects и не подменяет наблюдение Job/Pod/schema флагом из payload."""
import copy
import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import yaml
import authority_registry as authority
import bootstrap_completion as completion
import bootstrap_upgrade as upgrade
import observability_profile
import release_materializer as materializer
from deployment_profile import Rejected
from test_bootstrap_completion import State, uuid, write
from test_authority_registry import fixture as authority_fixture


def pin_materializer(resources, source):
    upgrade.installation(resources)['release-lock.sha256'] = source[0] * 64
    job, _ = materializer.resolve(resources)
    container = job['spec']['template']['spec']['containers'][0]
    container['image'] = 'registry.example.invalid/materializer@sha256:' + source[0] * 64
    next(env for env in container['env'] if env['name'] == 'RELEASE_SOURCE_SHA')['value'] = source


def fixture(previous_version=20261030000100, target_version=20261105000100):
    heads = {'control-plane': previous_version, 'internal-rpc-authority': 20260912000200, 'email-bridge': 20260905000200}
    resources = [{'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'kodex-installation-profile', 'namespace': 'kodex-system',
                 'labels': {'app.kubernetes.io/part-of': 'kodex'}}, 'data': {'source.sha': 'a' * 40, 'schema-heads.json': json.dumps(heads)}}]
    for name in completion.JOBS:
        resources.append({'apiVersion': 'batch/v1', 'kind': 'Job', 'metadata': {'name': name, 'namespace': 'kodex-system',
                          'labels': {'app.kubernetes.io/part-of': 'kodex'}}, 'spec': {'backoffLimit': 2, 'activeDeadlineSeconds': 300,
                          'template': {'spec': {'serviceAccountName': 'control-plane-migrator', 'automountServiceAccountToken': False,
                          'restartPolicy': 'Never', 'containers': [{'name': 'migrate', 'image': 'registry.example.invalid/kodex/cli@sha256:' + 'a' * 64,
                          'command': ['/usr/local/bin/control-plane-cli'], 'args': ['up'], 'env': [{'name': 'CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE',
                          'value': '/var/run/secrets/kodex/control-plane/postgres-migration/dsn'}]}]}}}})
    target = copy.deepcopy(resources)
    target[0]['data'].update({'source.sha': 'b' * 40, 'schema-heads.json': json.dumps({**heads, 'control-plane': target_version})})
    for resource in target[1:]: resource['spec']['template']['spec']['containers'][0]['image'] = 'registry.example.invalid/kodex/cli@sha256:' + 'b' * 64
    authority = [resource for resource in authority_fixture() if resource['kind'] != 'Job']
    base = Path(__file__).resolve().parents[2] / 'deploy/k8s/base/image-supply-chain/release-artifact-materializer.yaml'
    job = next(resource for resource in yaml.safe_load_all(base.read_bytes()) if resource['kind'] == 'Job')
    job['metadata']['namespace'] = 'kodex-system'
    job['metadata']['labels']['app.kubernetes.io/part-of'] = 'kodex'
    script = {'apiVersion':'v1','kind':'ConfigMap','metadata':{'name':materializer.SCRIPT,'namespace':'kodex-system',
              'labels':{'app.kubernetes.io/part-of':'kodex'}},'data':{materializer.SCRIPT_FILE:'#!/bin/sh\nexit 0\n'}}
    preserved = [*authority, job, script]
    resources.extend(preserved)
    target.extend(copy.deepcopy(preserved))
    # Как в web-only Kustomize, метки есть и у ресурса, и у шаблона Pod.
    for render in (resources, target):
        for item in render:
            item['metadata'].setdefault('labels', {})['kodex.dev/profile'] = 'web-only'
            template = item.get('spec', {}).get('template')
            if template is not None:
                template.setdefault('metadata', {}).setdefault('labels', {})['kodex.dev/profile'] = 'web-only'
    pin_materializer(resources, 'a' * 40)
    pin_materializer(target, 'b' * 40)
    before, after = yaml.safe_dump_all(resources).encode(), yaml.safe_dump_all(target).encode()
    profile = {'schema': upgrade.SCHEMA, 'managed_by': 'git', 'previous_render_sha256': upgrade.sha(before), 'target_render_sha256': upgrade.sha(after),
               'previous_source_sha': 'a' * 40, 'target_source_sha': 'b' * 40, 'from_schema_heads': heads,
               'to_schema_heads': {**heads, 'control-plane': target_version}, 'schema_profile': 'backup'}
    return resources, target, before, after, profile


def controller_defaults(state):
    """Моделирует настоящие server-generated Job selectors без ослабления production verifier."""
    for value in state.current.values():
        if value['kind'] != 'Job': continue
        uid = value['metadata']['uid']
        value['spec']['selector'] = {'matchLabels': {'batch.kubernetes.io/controller-uid': uid}}
        value['spec']['template'].setdefault('metadata', {}).setdefault('labels', {}).update({
            'batch.kubernetes.io/controller-uid': uid, 'batch.kubernetes.io/job-name': value['metadata']['name']})


class MaterializerState(State):
    """Моделирует отбор всех старых и новых исполнителей по штатной метке."""
    def discover(self, resources):
        materializer.resolve(resources, versioned_required=True)

    def call(self, args):
        if args[:3] == ['-n','kodex-system','get'] and 'app.kubernetes.io/name=' + materializer.JOB in args:
            self.calls.append(args)
            rows = getattr(self, 'materializer_pods', []) if args[3] == 'pods' else [
                r for r in self.current.values() if r['kind'] == 'Job' and
                r['metadata'].get('labels', {}).get(materializer.NAME_LABEL) == materializer.JOB]
            return json.dumps({'items':rows}).encode()
        return super().call(args)


class UpgradeState(MaterializerState):
    def __init__(self, resources, previous):
        super().__init__(resources)
        for name in upgrade.PRESERVED: self.current[name] = copy.deepcopy(previous.current[name])
        # После миграции новая Job поставки ещё не создана. Все прежние остаются на месте.
        for item in materializer.resolve(resources):
            if item is not None:
                del self.current[item['metadata']['name']]
        for name, row in previous.current.items():
            if name in (materializer.JOB, materializer.SCRIPT) or name.startswith((materializer.JOB_PREFIX, materializer.SCRIPT_PREFIX)):
                self.current[name] = copy.deepcopy(row)
                if row['kind'] == 'Job':
                    self.current[name]['status'].setdefault('conditions', [{'type':'Complete','status':'True'}])
        number = 101 if previous.current[upgrade.MIGRATION]['metadata']['uid'] == uuid(99) else 99
        job = self.current[upgrade.MIGRATION]; job['metadata']['uid'] = uuid(number)
        job['status']['conditions'] = [{'type': 'Complete', 'status': 'True'}]
        controller_defaults(self)
        self.pod = {'metadata': {'name': 'synthetic-migrate', 'namespace': 'kodex-system', 'uid': uuid(number + 1),
                    'ownerReferences': [{'kind': 'Job', 'uid': uuid(number), 'controller': True}]},
                    'spec': {**copy.deepcopy(job['spec']['template']['spec']), 'nodeName': 'synthetic-node'},
                    'status': {'phase': 'Succeeded', 'containerStatuses': [{'name': 'migrate',
                               'imageID': job['spec']['template']['spec']['containers'][0]['image'], 'state': {'terminated': {'exitCode': 0}}}]}}

    def call(self, args):
        if 'job-name=' + upgrade.MIGRATION in args:
            self.calls.append(args)
            return json.dumps({'items': [self.pod]}).encode()
        return super().call(args)


class UpgradeTests(unittest.TestCase):
    def test_retained_materializer_is_not_replaced_and_only_the_selected_recipe_can_rejoin(self):
        old, target, inputs, receipt, previous = self.prepared(upgrade.CHAT_SHARING_IMAGE_SCHEMA,
                                                               upgrade.CURRENT_IMAGE_SCHEMA)
        state = UpgradeState(target, previous)
        original = copy.deepcopy(state.current)
        composite = self.capture(state, target, old, receipt, inputs)
        job, script = materializer.resolve(target, versioned_required=True)
        name, script_name = job['metadata']['name'], script['metadata']['name']
        self.assertEqual(name, materializer.JOB_PREFIX + 'b' * 40)
        self.assertEqual(materializer.script_volume(job)['name'], script_name)
        self.assertTrue(script['immutable'])
        self.assertEqual(composite['evidence']['prepared_render_sha256'], upgrade.sha(upgrade.render_bytes(target)))
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f'*64):
            upgrade.verify_apply(state, target, composite)
            self.assertEqual(state.current, original)
            with self.assertRaisesRegex(Rejected, 'MATERIALIZER_LIVE_SCRIPT_REQUIRED'):
                authority.existing_job(state, target, name)
            state.current[script_name] = copy.deepcopy(script)
            state.current[script_name]['metadata']['uid'] = uuid(700)
            self.assertFalse(authority.existing_job(state, target, name))
            state.current[name] = copy.deepcopy(job)
            state.current[name]['metadata']['uid'] = uuid(701)
            state.current[name]['status'] = {'active':1}
            controller_defaults(state)
            pinned = copy.deepcopy(state.current)
            for _ in range(2):
                upgrade.verify_apply(state, target, composite)
                self.assertTrue(authority.existing_job(state, target, name))
            self.assertEqual(state.current, pinned)
        for key in (materializer.JOB, materializer.SCRIPT):
            self.assertEqual(state.current[key], original[key])
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='a'*64), \
                self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PROOF_DRIFT'):
            upgrade.verify_apply(state, target, composite)
        for scenario in ('active', 'same-source', 'foreign-recipe', 'failed', 'deleting', 'missing-script', 'changed-script'):
            changed = copy.deepcopy(state)
            before = changed.current[materializer.JOB]
            if scenario == 'active':
                before['status']['active'] = 1
            elif scenario == 'same-source':
                env = before['spec']['template']['spec']['containers'][0]['env']
                next(e for e in env if e['name'] == 'RELEASE_SOURCE_SHA')['value'] = 'b' * 40
            elif scenario == 'foreign-recipe':
                changed.current[name]['metadata']['annotations'][materializer.RECIPE] = 'a' * 64
            elif scenario == 'failed':
                changed.current[name]['status'] = {'conditions':[{'type':'Failed','status':'True'}]}
            elif scenario == 'deleting':
                changed.current[name]['metadata']['deletionTimestamp'] = '2026-01-01T00:00:02Z'
            elif scenario == 'missing-script':
                del changed.current[script_name]
            else:
                changed.current[script_name]['data'][materializer.SCRIPT_FILE] += '# drift\n'
            with self.subTest(scenario=scenario), patch.object(upgrade, 'schema_proof') as proof, self.assertRaises(Rejected):
                upgrade.verify_apply(changed, target, composite)
            proof.assert_not_called()

    def test_capture_cli_binds_all_three_input_files_before_discovery(self):
        _, target, (before, after), receipt, previous = self.prepared()
        state = UpgradeState(target, previous)
        prepared = upgrade.render_bytes(target)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            predecessor = root / 'previous.json'
            sha = write(predecessor, receipt)
            files = {'previous':before, 'target':after, 'prepared':prepared}
            for name, value in files.items():
                upgrade.write_new(root / name, value)
            out = root / 'receipt'
            args = [upgrade.__file__, 'capture', '--context', 'synthetic', '--render', str(root / 'prepared'),
                    '--previous-render', str(root / 'previous'), '--previous-receipt', str(predecessor),
                    '--previous-receipt-sha256', sha, '--output', str(out), '--target-render', str(root / 'target')]
            for name in (*files, 'missing-target', 'changed-resource'):
                if name in files:
                    (root / name).write_bytes(files[name] + b'# drift\n')
                if name == 'changed-resource':
                    altered = copy.deepcopy(target)
                    upgrade.installation(altered)['unapproved'] = 'value'
                    (root / 'prepared').write_bytes(upgrade.render_bytes(altered))
                with self.subTest(name=name), patch.object(sys, 'argv', args[:-2] if name == 'missing-target' else args), \
                        patch.object(upgrade, 'State') as kube, self.assertRaises(SystemExit):
                    upgrade.main()
                kube.return_value.discover.assert_not_called()
                self.assertFalse(out.exists())
                for key, value in files.items():
                    (root / key).write_bytes(value)
            with patch.object(sys, 'argv', args), patch.object(state, 'discover', create=True) as discover, \
                    patch.object(upgrade, 'State', return_value=state), patch.object(upgrade, 'verify_schemas'), \
                    patch.object(upgrade, 'schema_proof', return_value='f'*64):
                upgrade.main()
            discover.assert_called_once_with(target)
            digest = upgrade.sha(out.read_bytes())
            loaded = completion.load(out, digest, True)
            self.assertEqual(loaded['evidence']['prepared_render_sha256'], upgrade.sha(prepared))
            self.assertEqual(loaded['evidence']['previous_receipt_sha256'], sha)
            self.assertEqual(loaded['evidence']['previous_render_sha256'], upgrade.sha(before))
            (root / 'prepared').write_bytes(prepared + b'# drift\n')
            apply = [upgrade.__file__, 'verify-apply', '--context', 'synthetic', '--render', str(root / 'prepared'),
                     '--bootstrap-completion-receipt', str(out), '--bootstrap-completion-sha256', digest,
                     '--allow-reconciled-bootstrap-completion']
            with patch.object(sys, 'argv', apply), patch.object(upgrade, 'State') as kube, self.assertRaises(SystemExit):
                upgrade.main()
            kube.assert_not_called()
            changed = copy.deepcopy(target)
            changed_script = materializer.resolve(changed)[1]
            changed_script['data'][materializer.SCRIPT_FILE] += '# drift\n'
            state.calls.clear()
            with self.assertRaisesRegex(Rejected, 'UPGRADE_PREPARED_RENDER_DRIFT'):
                upgrade.verify_apply(state, changed, loaded)
            self.assertEqual(state.calls, [])

    def test_postcondition_rechecks_cluster_migration_and_other_jobs_and_writer_inventory(self):
        old, target, inputs, receipt, previous = self.prepared()
        initial = UpgradeState(target, previous)
        composite = self.capture(initial, target, old, receipt, inputs)
        for phase, changes in (('capture', ('pod', 'status', 'job', 'namespace')),
                               ('apply', ('job', 'namespace', 'writer', 'pod-owner', 'authority'))):
            for change in changes:
                state = copy.deepcopy(initial)
                def drift(*_):
                    if change == 'pod':
                        state.pod['metadata']['uid'] = uuid(800)
                    elif change == 'status':
                        state.current[upgrade.MIGRATION]['status']['conditions'] = []
                    elif change == 'job':
                        state.current[upgrade.PRESERVED[0]]['metadata']['uid'] = uuid(801)
                    elif change == 'namespace':
                        state.namespace_uid = uuid(802)
                    elif change == 'writer':
                        state.current[materializer.JOB]['status']['active'] = 1
                    elif change == 'pod-owner':
                        state.materializer_pods = [{'kind':'Pod','metadata':{'uid':uuid(803),'namespace':'kodex-system',
                            'labels':{materializer.NAME_LABEL:materializer.JOB},
                            'ownerReferences':[{'kind':'Job','controller':True}]},'status':{'phase':'Running'}}]
                    else:
                        state.current[authority.REGISTRY]['metadata']['annotations'] = {'kodex.dev/rotation-operation':uuid(804)}
                    return 'f' * 64
                with self.subTest(phase=phase, change=change), patch.object(completion, 'verify_schemas'), \
                        patch.object(upgrade, 'verify_schemas'), patch.object(upgrade, 'schema_proof', side_effect=drift) as proof, \
                        self.assertRaises(Rejected):
                    if phase == 'capture':
                        upgrade.capture(state, target, old, receipt, 'e' * 64, image_render_inputs=inputs)
                    else:
                        upgrade.verify_apply(state, target, composite)
                proof.assert_called_once()

    def test_upgrade_apply_requires_real_composite_effects_and_fresh_schema_proof(self):
        old, target, inputs, receipt, previous = self.prepared()
        state = UpgradeState(target, previous)
        composite = self.capture(state, target, old, receipt, inputs)
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f'*64) as proof:
            result = upgrade.verify_apply(state, target, composite)
            self.assertEqual(result['status'], 'FORWARD_UPGRADE_APPLY_VERIFIED')
            proof.assert_called_once_with(state, 'backup', 20261105000100)
        for origin in ('LIVE_CAPTURE', 'RECONCILED_VERIFIED_PREFLIGHT'):
            with self.assertRaises(Rejected):upgrade.verify_apply(state, target, {**composite, 'origin':origin})
        state.current[upgrade.MIGRATION]['status']['conditions'] = [{'type':'Failed','status':'True'}]
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof') as proof, self.assertRaises(Rejected):
            upgrade.verify_apply(state, target, composite)
        proof.assert_not_called()

    def test_disabled_observability_profile_keeps_canonical_migration_contract(self):
        old, target, _, _, profile = fixture()
        old = observability_profile.transform(old, disabled=True)
        target = observability_profile.transform(target, disabled=True)
        before, after = yaml.safe_dump_all(old).encode(), yaml.safe_dump_all(target).encode()
        profile.update(previous_render_sha256=upgrade.sha(before), target_render_sha256=upgrade.sha(after))
        prepared = upgrade.prepare(before, after, profile)
        job = completion.desired_jobs(prepared)[upgrade.MIGRATION]
        upgrade.migration_contract(job)
        for value in ('false', '1'):
            changed = copy.deepcopy(job)
            changed['spec']['template']['spec']['containers'][0]['env'][-1]['value'] = value
            with self.assertRaises(Rejected): upgrade.migration_contract(changed)
        for entry in ({'name': 'FOREIGN', 'value': 'synthetic'}, {'name': 'OTEL_SDK_DISABLED', 'value': 'true'}):
            changed = copy.deepcopy(job)
            changed['spec']['template']['spec']['containers'][0]['env'].append(entry)
            with self.assertRaises(Rejected): upgrade.migration_contract(changed)

    def test_prepare_excludes_secret_seeds_without_replaying_or_copying_their_values(self):
        old, target, _, _, profile = fixture()
        seed = {'apiVersion': 'v1', 'kind': 'Secret', 'metadata': {'name': 'synthetic-projection',
                'namespace': 'kodex-system'}, 'type': 'Opaque', 'stringData': {'synthetic': 'synthetic-value'}}
        before = yaml.safe_dump_all(old + [seed]).encode()
        after = yaml.safe_dump_all(target + [{**seed, 'stringData': {'synthetic': 'synthetic-replacement'}}]).encode()
        profile.update(previous_render_sha256=upgrade.sha(before), target_render_sha256=upgrade.sha(after))
        prepared = upgrade.prepare(before, after, profile)
        self.assertFalse(any(r.get('kind') == 'Secret' for r in prepared))
        self.assertNotIn('synthetic-value', yaml.safe_dump_all(prepared))
        self.assertNotIn('synthetic-replacement', yaml.safe_dump_all(prepared))
        for name in upgrade.PRESERVED:
            self.assertEqual(completion.desired_jobs(prepared)[name], completion.desired_jobs(old)[name])

    def prepared(self, *versions):
        old, _, before, after, profile = fixture(*versions)
        target = upgrade.prepare(before, after, profile)
        previous = State(old)
        controller_defaults(previous)
        with patch.object(completion, 'verify_schemas'):
            receipt = completion.capture(previous, old)
        return old, target, (before, after), receipt, previous

    def capture(self, state, target, old, receipt, inputs):
        with patch.object(upgrade, 'verify_schemas') as heads, patch.object(upgrade, 'schema_proof', return_value='f' * 64) as proof:
            result = upgrade.capture(state, target, old, receipt, 'e' * 64, image_render_inputs=inputs)
        heads.assert_called_once_with(state, target)
        proof.assert_called_once_with(state, upgrade.render_profile(target)[0]['schema_profile'], upgrade.render_profile(target)[0]['to_schema_heads']['control-plane'])
        return result

    def next_release(self, old, *, image_only=False):
        _, target, _, _, _ = fixture(20261105000100, 20261106000100)
        before_heads = json.loads(upgrade.installation(old)['schema-heads.json'])
        after_heads = before_heads if image_only else {**before_heads, 'control-plane': 20261106000100}
        upgrade.installation(target).update({'source.sha': 'c' * 40, 'schema-heads.json': json.dumps(after_heads)})
        pin_materializer(target, 'c' * 40)
        for job in completion.desired_jobs(target).values():
            job['spec']['template']['spec']['containers'][0]['image'] = 'registry.example.invalid/kodex/cli@sha256:' + 'c' * 64
            job['spec']['backoffLimit'] = 2
        before, after = upgrade.render_bytes(old), yaml.safe_dump_all(target).encode()
        profile = {'schema': upgrade.SCHEMA, 'managed_by': 'git', 'previous_render_sha256': upgrade.sha(before),
                   'target_render_sha256': upgrade.sha(after), 'previous_source_sha': 'b' * 40, 'target_source_sha': 'c' * 40,
                   'from_schema_heads': before_heads, 'to_schema_heads': after_heads, 'schema_profile': 'backup'}
        if image_only:
            profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
        return upgrade.prepare(before, after, profile), profile, (before, after)

    def test_second_upgrade_preserves_completed033_jobs_and_requires034_catalog(self):
        initial, old, first_inputs, initial_receipt, initial_state = self.prepared()
        previous = UpgradeState(old, initial_state)
        receipt = self.capture(previous, old, initial, initial_receipt, first_inputs)
        for index, item in enumerate(materializer.resolve(old, versioned_required=True), 301):
            previous.current[item['metadata']['name']] = copy.deepcopy(item)
            previous.current[item['metadata']['name']]['metadata']['uid'] = uuid(index)
        previous.current[materializer.JOB_PREFIX + 'b' * 40]['status'] = {'conditions':[{'type':'Complete','status':'True'}]}
        controller_defaults(previous)
        prepared, profile, inputs = self.next_release(old)
        state = UpgradeState(prepared, previous)
        composite = self.capture(state, prepared, old, receipt, inputs)
        current, script = materializer.resolve(prepared, versioned_required=True)
        self.assertEqual(current['metadata']['name'], materializer.JOB_PREFIX + 'c' * 40)
        self.assertNotIn(script['metadata']['name'], state.current)
        self.assertIn(materializer.JOB, state.current)
        self.assertIn(materializer.JOB_PREFIX + 'b' * 40, state.current)
        self.assertEqual(composite['evidence']['migration_image_digest'], 'c' * 64)
        for name in upgrade.PRESERVED:
            self.assertEqual(completion.desired_jobs(prepared)[name], completion.desired_jobs(old)[name])
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f' * 64) as proof:
            upgrade.verify_apply(state, prepared, composite)
            proof.assert_called_once_with(state, 'backup', 20261106000100)
        for mutation in ('removed-pin', 'changed-pin', 'fresh', 'migration-digest'):
            altered = copy.deepcopy(receipt)
            if mutation == 'removed-pin':
                del altered['evidence']['prepared_render_sha256']
            elif mutation == 'changed-pin':
                altered['evidence']['prepared_render_sha256'] = 'f' * 64
            elif mutation == 'fresh':
                altered.update(origin='LIVE_CAPTURE', evidence={})
            else:
                altered['evidence']['migration_image_digest'] = 'c' * 64
            state.calls.clear()
            with self.subTest(mutation=mutation), self.assertRaises(Rejected):
                upgrade.capture(state, prepared, old, altered, 'e' * 64, image_render_inputs=inputs)
            self.assertEqual(state.calls, [])
        before_heads, after_heads = profile['from_schema_heads'], profile['to_schema_heads']
        for start, end in ((20261030000100, 20261106000100), (20261106000100, 20261105000100),
                           (20261105000100, 20261107000100)):
            with self.subTest(start=start, end=end), self.assertRaises(Rejected):
                upgrade.validate({**profile, 'from_schema_heads': {**before_heads, 'control-plane': start},
                                  'to_schema_heads': {**after_heads, 'control-plane': end}})

    def test_historical_forward_is_accepted_only_as_a_pinned_predecessor(self):
        initial, versioned, inputs, initial_receipt, initial_state = self.prepared()
        previous = UpgradeState(versioned, initial_state)
        archived = self.capture(previous, versioned, initial, initial_receipt, inputs)
        # Реконструкция формата прежней поставки. Меняются только исходные Job и ConfigMap materializer.
        del archived['evidence']['prepared_render_sha256']
        historical = copy.deepcopy(versioned)
        originals = {row['metadata']['name']:row for row in upgrade.decode_render(inputs[1])}
        for replacement, original in zip(materializer.resolve(historical), (materializer.JOB, materializer.SCRIPT)):
            historical[historical.index(replacement)] = originals[original]
        with tempfile.TemporaryDirectory() as work:
            path = Path(work) / 'archived.json'
            digest = write(path, archived)
            with self.assertRaisesRegex(Rejected, 'UPGRADE_COMPLETION_EVIDENCE_REJECTED'):
                completion.load(path, digest, True)
            receipt = completion.load(path, digest, True, previous_upgrade=True)
            with self.assertRaisesRegex(Rejected, 'COMPLETION_INPUT_DIGEST_MISMATCH'):
                completion.load(path, 'f' * 64, True, previous_upgrade=True)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_PREPARED_RENDER_DRIFT'):
            upgrade.verify_apply(previous, historical, receipt)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_PREPARED_RENDER_DRIFT'):
            completion.verify_jobs(previous, historical, receipt)
        for image_only in (False, True):
            prepared, _, pair = self.next_release(historical, image_only=image_only)
            state = previous if image_only else UpgradeState(prepared, previous)
            with self.subTest(image_only=image_only), patch.object(completion, 'verify_schemas'), \
                    patch.object(upgrade, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f'*64):
                result = upgrade.capture(state, prepared, historical, receipt, digest, image_render_inputs=pair)
                self.assertEqual(result['evidence']['previous_receipt_sha256'], digest)
                self.assertEqual(result['evidence']['prepared_render_sha256'], upgrade.sha(upgrade.render_bytes(prepared)))
                upgrade.verify_apply(state, prepared, result)
            for drift in ('profile', 'old-migration'):
                invalid = copy.deepcopy(receipt)
                if drift == 'profile':
                    invalid['evidence']['upgrade_profile_sha256'] = 'f' * 64
                else:
                    next(r for r in invalid['jobs'] if r['name'] == upgrade.MIGRATION)['desired_sha256'] = 'f' * 64
                state.calls.clear()
                with self.assertRaises(Rejected):
                    upgrade.capture(state, prepared, historical, invalid, digest, image_render_inputs=pair)
                self.assertEqual(state.calls, [])

    def test_forward_after_image_upgrade_requires_the_actual_previous_versioned_render(self):
        old, _, before, after, profile = fixture(20261105000100, 20261105000100)
        state = MaterializerState(old)
        controller_defaults(state)
        profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
        versioned = upgrade.prepare(before, after, profile)
        with patch.object(completion, 'verify_schemas'):
            initial = completion.capture(state, old)
            receipt = self.capture(state, versioned, old, initial, (before, after))
        prepared, _, inputs = self.next_release(versioned)
        current = UpgradeState(prepared, state)
        result = self.capture(current, prepared, versioned, receipt, inputs)
        self.assertEqual(result['origin'], upgrade.ORIGIN)
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f'*64):
            upgrade.verify_apply(current, prepared, result)
        altered = copy.deepcopy(versioned)
        materializer.resolve(altered)[1]['immutable'] = False
        with self.assertRaisesRegex(Rejected, 'MATERIALIZER_RECIPE_DRIFT'):
            self.next_release(altered)

    def test_schema_proof_selects_exact_version_and_profile_before_cluster_access(self):
        directory = Path(upgrade.__file__).resolve().parent.parent / 'release'
        state = SimpleNamespace(context='synthetic-context', kubeconfig=None)
        for version, prefix, validator in ((20261105000100, 'platform-oidc-identity-', 'validPlatformOIDCIdentity'),
                                           (20261106000100, 'personal-credentials-', 'validPersonalCredentials'),
                                           (20261107000100, 'jira-create-fields-', 'validJiraCreateFields'),
                                           (20261108000100, 'authority-proof-counter-', 'validAuthorityProofCounter'),
                                           (20261109000100, 'integration-resource-policies-', 'validIntegrationResourcePolicies')):
            for mode in ('plain', 'backup'):
                with self.subTest(version=version, mode=mode):
                    responses = [SimpleNamespace(returncode=0, stdout=b'{"synthetic":true}'), SimpleNamespace(returncode=0)]
                    with patch.object(upgrade.subprocess, 'run', side_effect=responses) as run:
                        self.assertEqual(upgrade.schema_proof(state, mode, version), upgrade.sha(responses[0].stdout))
                    query = (directory / (prefix + ('backup-' if mode == 'backup' else '') + 'migration-postcondition.sql')).read_bytes()
                    self.assertEqual(run.call_args_list[0].kwargs['input'], query)
                    expected = validator + ('Backup' if mode == 'backup' else '') + 'MigrationPostcondition'
                    self.assertIn(expected + ' as valid', run.call_args_list[1].args[0][-1])
                    for responses in ([SimpleNamespace(returncode=1, stdout=b'')],
                                      [SimpleNamespace(returncode=0, stdout=b'{}'), SimpleNamespace(returncode=1)]):
                        with patch.object(upgrade.subprocess, 'run', side_effect=responses), self.assertRaises(Rejected):
                            upgrade.schema_proof(state, mode, version)
        for mode, version in (('automatic', 20261106000100), ('plain', 20261110000100),
                              ('backup', '20261106000100'), ('plain', upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA)):
            with patch.object(upgrade.subprocess, 'run') as run, self.assertRaises(Rejected):
                upgrade.schema_proof(state, mode, version)
            run.assert_not_called()

    def test_exact034_to035_preserves_completed_bootstrap_and_requires_new_catalog(self):
        old, target, before, after, profile = fixture(20261106000100, 20261107000100)
        previous = State(old)
        controller_defaults(previous)
        with patch.object(completion, 'verify_schemas'):
            receipt = completion.capture(previous, old)
        prepared = upgrade.prepare(before, after, profile)
        state = UpgradeState(prepared, previous)
        composite = self.capture(state, prepared, old, receipt, (before, after))
        self.assertEqual(composite['evidence']['migration_image_digest'], 'b' * 64)
        for name in upgrade.PRESERVED:
            self.assertEqual(completion.desired_jobs(prepared)[name], completion.desired_jobs(old)[name])
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f' * 64) as proof:
            upgrade.verify_apply(state, prepared, composite)
            proof.assert_called_once_with(state, 'backup', 20261107000100)

    def test_exact036_to037_preserves_effects_and_checks_actual_schema_before_apply(self):
        for mode in ('plain','backup'):
            with self.subTest(mode=mode):
                old,target,before,after,profile=fixture(20261108000100,20261109000100)
                profile['schema_profile']=mode
                previous=State(old);controller_defaults(previous)
                with patch.object(completion,'verify_schemas'):
                    receipt=completion.capture(previous,old)
                prepared=upgrade.prepare(before,after,profile)
                state=UpgradeState(prepared,previous)
                composite=self.capture(state,prepared,old,receipt,(before,after))
                for name in upgrade.PRESERVED:self.assertEqual(completion.desired_jobs(prepared)[name],completion.desired_jobs(old)[name])
                with patch.object(completion,'verify_schemas'),patch.object(upgrade,'schema_proof',return_value='f'*64) as proof:
                    result=upgrade.verify_apply(state,prepared,composite)
                    self.assertEqual(result['status'],'FORWARD_UPGRADE_APPLY_VERIFIED')
                    proof.assert_called_once_with(state,mode,20261109000100)
                with patch.object(completion,'verify_schemas'),patch.object(upgrade,'schema_proof',side_effect=Rejected('SYNTHETIC_SCHEMA_FAILURE')):
                    with self.assertRaises(Rejected):upgrade.verify_apply(state,prepared,composite)

    def test_prepare_keeps_four_effects_and_changes_no_other_resources(self):
        old, target, before, after, profile = fixture()
        original = copy.deepcopy((old, target, profile))
        prepared = upgrade.prepare(before, after, profile)
        self.assertEqual((old, target, profile), original)
        old_jobs, new_jobs = completion.desired_jobs(old), completion.desired_jobs(prepared)
        for name in upgrade.PRESERVED: self.assertEqual(new_jobs[name], old_jobs[name])
        self.assertEqual(new_jobs[upgrade.MIGRATION]['spec']['backoffLimit'], 0)
        self.assertEqual(prepared[0], target[0])
        self.assertEqual(upgrade.render_profile(prepared)[0], profile)
        self.assertEqual(upgrade.prepare(before, after, profile), prepared)

    def test_drift_changed_effect_and_nonforward_schema_are_rejected(self):
        _, target, before, after, profile = fixture()
        for patch_value in ({'target_render_sha256': '0' * 64}, {'unknown': True}, {'schema_profile': 'automatic'},
                            {'to_schema_heads': profile['from_schema_heads']}):
            with self.assertRaises(Rejected): upgrade.prepare(before, after, {**profile, **patch_value})
        for name in (upgrade.PRESERVED[0], upgrade.MIGRATION):
            changed = copy.deepcopy(target)
            completion.desired_jobs(changed)[name]['spec']['template']['spec']['containers'][0]['args'] = ['check']
            raw = yaml.safe_dump_all(changed).encode()
            with self.assertRaises(Rejected): upgrade.prepare(before, raw, {**profile, 'target_render_sha256': upgrade.sha(raw)})

    def test_capture_joins_real_new_execution_and_preserves_ttl_history(self):
        old, target, inputs, receipt, previous = self.prepared()
        state = UpgradeState(target, previous)
        for name in upgrade.PRESERVED: state.current.pop(name)
        result = self.capture(state, target, old, receipt, inputs)
        self.assertEqual(result['origin'], upgrade.ORIGIN)
        rows = {r['name']: r for r in result['jobs']}
        for row in receipt['jobs']:
            if row['name'] in upgrade.PRESERVED: self.assertEqual(rows[row['name']], row)
        self.assertEqual(rows[upgrade.MIGRATION]['job_uid'], uuid(99))
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt.json'; digest = write(path, result)
            with self.assertRaises(Rejected): completion.load(path, digest)
            loaded = completion.load(path, digest, True)
        completion.verify_jobs(state, target, loaded)
        self.assertTrue(all(c[0] == 'get' or 'get' in c for c in state.calls))
        changed = copy.deepcopy(target)
        changed[-1]['data']['profile.json'] = '{}'
        with self.assertRaises(Rejected): completion.verify_jobs(state, changed, loaded)

    def test_successful_job_alone_never_substitutes_execution_or_schema(self):
        old, target, inputs, receipt, previous = self.prepared()
        for scenario in ('foreign-pod', 'failed-exit', 'wrong-image', 'injected-env', 'old-job-uid', 'not-terminal', 'previous-failure', 'schema'):
            state = UpgradeState(target, previous)
            if scenario == 'foreign-pod': state.pod['metadata']['ownerReferences'][0]['uid'] = uuid(101)
            elif scenario == 'failed-exit': state.pod['status']['containerStatuses'][0]['state']['terminated']['exitCode'] = 7
            elif scenario == 'wrong-image': state.pod['status']['containerStatuses'][0]['imageID'] = 'sha256:' + 'c' * 64
            elif scenario == 'injected-env': state.pod['spec']['containers'][0]['env'].append({'name': 'UNTRUSTED', 'value': 'synthetic'})
            elif scenario == 'old-job-uid': state.current[upgrade.MIGRATION]['metadata']['uid'] = previous.current[upgrade.MIGRATION]['metadata']['uid']
            elif scenario == 'not-terminal': state.current[upgrade.MIGRATION]['status']['conditions'] = []
            elif scenario == 'previous-failure': state.current[upgrade.MIGRATION]['status']['failed'] = 1
            with patch.object(upgrade, 'verify_schemas'), patch.object(upgrade, 'schema_proof', side_effect=Rejected('SYNTHETIC_SCHEMA_FAILURE') if scenario == 'schema' else None, return_value='f' * 64):
                with self.assertRaises(Rejected):
                    upgrade.capture(state, target, old, receipt, 'e' * 64, image_render_inputs=inputs)


if __name__ == '__main__':
    unittest.main()
