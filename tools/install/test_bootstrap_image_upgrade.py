"""Обновление images сохраняет пять настоящих effects и не повторяет DDL даже после TTL Jobs."""
import copy
import json
from pathlib import Path
import tempfile
import subprocess
import sys
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import yaml
import bootstrap_completion as completion
import bootstrap_upgrade as upgrade
import authority_registry as authority
import release_materializer as materializer
from deployment_profile import Rejected
from test_bootstrap_completion import uuid, write
from test_bootstrap_upgrade import MaterializerState, fixture, controller_defaults, pin_materializer


class ImageUpgradeTests(unittest.TestCase):
    def test_complete_web_profiles_preserve_every_bootstrap_job_and_unrelated_resource(self):
        root = Path(__file__).resolve().parents[2]
        heads = {'control-plane': 20261108000100, 'internal-rpc-authority': 20260912000200,
                 'email-bridge': 20260905000200}
        for name in ('web-only',):
            with self.subTest(profile=name):
                raw = subprocess.run(['kubectl', 'kustomize', str(root / 'deploy/k8s/profiles' / name)],
                                     capture_output=True, timeout=20, check=True).stdout
                old = [r for r in yaml.safe_load_all(raw) if r is not None and r.get('kind') != 'Secret']
                old.append({'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {
                    'name': 'kodex-installation-profile', 'namespace': 'kodex-system'},
                    'data': {'source.sha': 'a' * 40, 'schema-heads.json': json.dumps(heads)}})
                for job in completion.desired_jobs(old).values():
                    for field in ('containers', 'initContainers'):
                        for container in job['spec']['template']['spec'].get(field, []):
                            container['image'] = 'registry.example.invalid/bootstrap@sha256:' + 'a' * 64
                target = copy.deepcopy(old)
                upgrade.installation(target)['source.sha'] = 'b' * 40
                pin_materializer(old, 'a' * 40)
                pin_materializer(target, 'b' * 40)
                for job in completion.desired_jobs(target).values():
                    for field in ('containers', 'initContainers'):
                        for container in job['spec']['template']['spec'].get(field, []):
                            container['image'] = 'registry.example.invalid/bootstrap@sha256:' + 'b' * 64
                before, after = yaml.safe_dump_all(old).encode(), yaml.safe_dump_all(target).encode()
                profile = {'schema': upgrade.IMAGE_SCHEMA, 'upgrade_kind': upgrade.IMAGE_KIND, 'managed_by': 'git',
                    'previous_source_sha': 'a' * 40, 'target_source_sha': 'b' * 40, 'from_schema_heads': heads,
                    'to_schema_heads': heads, 'schema_profile': 'backup', 'previous_render_sha256': upgrade.sha(before),
                    'target_render_sha256': upgrade.sha(after)}
                prepared = upgrade.prepare(before, after, profile)
                self.assertEqual(completion.desired_jobs(prepared), completion.desired_jobs(old))
                expected = copy.deepcopy(target)
                job, script = materializer.resolve(prepared, versioned_required=True)
                original_job, _ = materializer.resolve(target)
                self.assertEqual(job['metadata']['name'], materializer.JOB_PREFIX + 'b' * 40)
                self.assertEqual(script['data'], next(r['data'] for r in target if r['kind'] == 'ConfigMap'
                                                      and r['metadata']['name'] == materializer.SCRIPT))
                self.assertEqual(job['spec']['template']['metadata'], original_job['spec']['template']['metadata'])
                for index, resource in enumerate(expected):
                    if resource.get('kind') == 'Job' and resource['metadata']['name'] in completion.JOBS:
                        expected[index] = copy.deepcopy(completion.desired_jobs(old)[resource['metadata']['name']])
                    elif resource['kind'] == 'Job' and resource['metadata']['name'] == materializer.JOB:
                        expected[index] = job
                    elif resource['kind'] == 'ConfigMap' and resource['metadata']['name'] == materializer.SCRIPT:
                        expected[index] = script
                self.assertEqual(prepared[:-1], expected)

    def test_target_profile_covers_scheduled_jobs_and_unrelated_resources(self):
        def labeled():
            return {'metadata': {'labels': {'kodex.dev/profile': 'web-only'}}}

        pod, job, cron, service = (labeled() for _ in range(4))
        job.update(spec={'template': pod})
        cron.update(kind='CronJob', spec={'jobTemplate': job})
        service.update(kind='Service')
        upgrade.require_web_only_target([cron, service])
        for parent, key in ((cron, 'spec'), (cron['spec'], 'jobTemplate'), (job['spec'], 'template'),
                            (pod, 'metadata'), (pod['metadata'], 'labels')):
            original = parent[key]
            parent[key] = None
            with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                upgrade.require_web_only_target([cron, service])
            parent[key] = original
        for item in (pod, job, cron, service):
            labels = item['metadata']['labels']
            labels['kodex.dev/profile'] = 'web-with-mattermost'
            with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                upgrade.require_web_only_target([cron, service])
            labels['kodex.dev/profile'] = 'web-only'

    def test_rejects_retired_profile_in_both_source_and_target(self):
        label = 'kodex.dev/profile'
        def mark(job, value):
            for obj in (job, job['spec']['template']):
                obj.setdefault('metadata', {}).setdefault('labels', {})[label] = value

        for same_schema in (True, False):
            with self.subTest(same_schema=same_schema):
                old, target, _, _, profile = fixture(20261108000100, 20261108000100) if same_schema else fixture()
                if same_schema:
                    profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
                previous, desired = completion.desired_jobs(old), completion.desired_jobs(target)
                for name, job in previous.items():
                    mark(job, 'web-with-mattermost')
                    mark(desired[name], 'web-only')

                def plan():
                    before, after = yaml.safe_dump_all(old).encode(), yaml.safe_dump_all(target).encode()
                    profile.update(previous_render_sha256=upgrade.sha(before), target_render_sha256=upgrade.sha(after))
                    return completion.desired_jobs(upgrade.prepare(before, after, profile))

                # Совпадение старой и целевой меток само по себе не разрешает
                # установку снятого с поставки профиля, даже с верными хешами.
                for job in desired.values():
                    mark(job, 'web-with-mattermost')
                with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                    plan()
                for job in desired.values():
                    mark(job, 'web-only')
                with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                    plan()
                for job in previous.values():
                    mark(job, 'web-only')
                deployment = next(item for item in target if item['kind'] == 'Deployment')
                for obj in (deployment, deployment['spec']['template']):
                    labels = obj['metadata']['labels']
                    del labels[label]
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                        plan()
                    labels[label] = 'web-with-mattermost'
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                        plan()
                    labels[label] = 'web-only'
                first = plan()
                self.assertEqual(first, plan())
                for name, job in previous.items():
                    if same_schema or name != upgrade.MIGRATION:
                        self.assertEqual(first[name], job)
                    else:
                        self.assertEqual(first[name]['metadata']['labels'][label], 'web-only')
                        self.assertEqual(first[name]['spec']['backoffLimit'], 0)
                if not same_schema:
                    job = desired[upgrade.MIGRATION]
                    image = job['spec']['template']['spec']['containers'][0]
                    original = image['image']
                    image['image'] = previous[upgrade.MIGRATION]['spec']['template']['spec']['containers'][0]['image']
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_NEW_MIGRATION_REQUIRED'):
                        plan()
                    image['image'] = original
                job = desired[upgrade.PRESERVED[0]]
                mark(job, 'web-with-mattermost')
                with self.assertRaisesRegex(Rejected, 'UPGRADE_TARGET_PROFILE_REJECTED'):
                    plan()
                mark(job, 'web-only')
                job['spec']['template']['metadata']['labels'][label] = 'web-with-mattermost'
                with self.assertRaises(Rejected):
                    plan()
                mark(job, 'web-only')
                job['metadata']['labels']['unexpected'] = 'drift'
                with self.assertRaises(Rejected):
                    plan()

    def prepared(self, version=20261108000100):
        old, target, before, after, profile = fixture(version, version)
        profile.update(schema=upgrade.IMAGE_SCHEMA, upgrade_kind=upgrade.IMAGE_KIND)
        state = MaterializerState(old)
        state.current[materializer.JOB]['status']['conditions'] = [{'type':'Complete','status':'True'}]
        controller_defaults(state)
        with patch.object(completion, 'verify_schemas'):
            receipt = completion.capture(state, old)
        return old, target, before, after, profile, state, receipt

    def capture(self, state, prepared, old, receipt, before, after):
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'verify_schemas'), \
                patch.object(upgrade, 'schema_proof', return_value='f' * 64) as proof:
            result = upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
        proof.assert_called_once_with(state, 'backup', 20261108000100)
        return result

    def test_preserves_every_effect_and_capture_never_executes_new_job(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        self.assertEqual(completion.desired_jobs(prepared), completion.desired_jobs(old))
        preimage = copy.deepcopy(state.current)
        result = self.capture(state, prepared, old, receipt, before, after)
        self.assertEqual(result['origin'], upgrade.IMAGE_ORIGIN)
        self.assertEqual(result['jobs'], receipt['jobs'])
        self.assertEqual(result['evidence']['prepared_render_sha256'], upgrade.sha(upgrade.render_bytes(prepared)))
        self.assertNotIn('migration_job_uid', result['evidence'])
        self.assertEqual(state.current, preimage)
        self.assertTrue(all(call[0] == 'get' for call in state.calls))
        self.assertFalse(any('pods' in call for call in state.calls))
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='1' * 64):
            self.assertEqual(upgrade.verify_apply(state, prepared, result)['status'], 'SAME_SCHEMA_UPGRADE_APPLY_VERIFIED')

    def test_changed_non_job_resource_is_rejected_at_capture_and_apply(self):
        old, target, before, _, profile, state, receipt = self.prepared()
        target.append({'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {
            'name': 'synthetic-workload', 'namespace': 'kodex-system'}, 'data': {'setting': 'approved'}})
        after = yaml.safe_dump_all(target).encode()
        profile['target_render_sha256'] = upgrade.sha(after)
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        changed = copy.deepcopy(prepared)
        next(r for r in changed if r['metadata']['name'] == 'synthetic-workload')['data']['setting'] = 'unapproved'
        for stage in ('capture', 'apply'):
            state.calls.clear()
            with self.subTest(stage=stage), patch.object(completion, 'verify_schemas'), \
                    patch.object(upgrade, 'verify_schemas'), patch.object(upgrade, 'schema_proof') as proof, \
                    self.assertRaisesRegex(Rejected, 'UPGRADE_PREPARED_RENDER_DRIFT'):
                if stage == 'capture':
                    upgrade.capture(state, changed, old, receipt, 'e' * 64, image_render_inputs=(before, after))
                else:
                    upgrade.verify_apply(state, changed, result)
            self.assertEqual(state.calls, [])
            proof.assert_not_called()

    def test_apply_checks_materializer_conflict_before_native_sql_and_allows_absence(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        job, script = materializer.resolve(prepared)
        name = job['metadata']['name']
        state.current[name] = copy.deepcopy(job)
        state.current[name]['metadata']['uid'] = uuid(99)
        state.current[script['metadata']['name']] = copy.deepcopy(script)
        state.current[name]['spec']['template']['spec']['containers'][0]['image'] = 'registry.example.invalid/changed:latest'
        controller_defaults(state)
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof') as proof:
            with self.assertRaises(Rejected):
                upgrade.verify_apply(state, prepared, result)
            proof.assert_not_called()
            del state.current[name]
            upgrade.verify_apply(state, prepared, result)
            proof.assert_called_once()

    def test_materializer_source_slot_binds_the_full_recipe_and_preserves_original_job(self):
        old, target, before, after, profile, state, _ = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        expected_job, expected_script = materializer.resolve(prepared)
        changed = copy.deepcopy(target)
        next(row for row in changed if row['metadata']['name'] == materializer.SCRIPT)['data'][materializer.SCRIPT_FILE] += '# next\n'
        changed_raw = upgrade.render_bytes(changed)
        other = upgrade.prepare(before, changed_raw, {**profile,'target_render_sha256':upgrade.sha(changed_raw)})
        other_job, other_script = materializer.resolve(other)
        self.assertEqual(other_job['metadata']['name'], expected_job['metadata']['name'])
        self.assertNotEqual(other_script['metadata']['name'], expected_script['metadata']['name'])
        self.assertEqual(expected_job['metadata']['annotations'][materializer.RECIPE],
                         expected_script['metadata']['annotations'][materializer.RECIPE])
        self.assertTrue(expected_script['immutable'])
        self.assertEqual(materializer.resolve(old)[0]['metadata']['name'], materializer.JOB)
        expected_script['data'][materializer.SCRIPT_FILE] += 'changed\n'
        with self.assertRaisesRegex(Rejected,'MATERIALIZER_RECIPE_DRIFT'):
            materializer.resolve(prepared)

    def test_materializer_does_not_allow_automatic_job_expiration(self):
        _, target, before, _, profile, _, _ = self.prepared()
        next(row for row in target if row['metadata']['name'] == materializer.JOB)['spec']['ttlSecondsAfterFinished'] = 3600
        raw = upgrade.render_bytes(target)
        with self.assertRaisesRegex(Rejected, 'MATERIALIZER_JOB_RETENTION_REQUIRED'):
            upgrade.prepare(before, raw, {**profile, 'target_render_sha256': upgrade.sha(raw)})

    def test_materializer_resumes_selected_exact_job_and_refuses_same_source_or_unjoined_predecessor(self):
        _, _, before, after, profile, state, _ = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        job, script = materializer.resolve(prepared)
        name = job['metadata']['name']
        old = state.current[materializer.JOB]
        state.current[script['metadata']['name']] = copy.deepcopy(script)
        self.assertFalse(authority.existing_job(state, prepared, name))
        changed = copy.deepcopy(state)
        instance = changed.current[materializer.JOB]
        instance['status']['active'] = 1
        with self.assertRaisesRegex(Rejected,'MATERIALIZER_PREVIOUS_JOB_NOT_TERMINAL'):
            authority.existing_job(changed, prepared, name)
        instance['status'].pop('active')
        for env in instance['spec']['template']['spec']['containers'][0]['env']:
            if env['name'] == 'RELEASE_SOURCE_SHA':
                env['value'] = 'b' * 40
        with self.assertRaisesRegex(Rejected,'MATERIALIZER_SOURCE_ALREADY_USED'):
            authority.existing_job(changed, prepared, name)
        changed = copy.deepcopy(state)
        changed.materializer_pods = [{'kind':'Pod','metadata':{'uid':uuid(90),'namespace':'kodex-system',
            'labels':{materializer.NAME_LABEL:materializer.JOB},
            'ownerReferences':[{'kind':'Job','uid':old['metadata']['uid'],'controller':True}]},
            'spec':{'nodeName':'synthetic'},'status':{'phase':'Running'}}]
        with self.assertRaisesRegex(Rejected,'MATERIALIZER_PREVIOUS_POD_NOT_JOINED'):
            authority.existing_job(changed, prepared, name)
        state.current[name] = copy.deepcopy(job)
        state.current[name]['metadata']['uid'] = uuid(99)
        state.current[name]['status'] = {'active':1}
        controller_defaults(state)
        preimage = copy.deepcopy(state.current)
        self.assertTrue(authority.existing_job(state, prepared, name))
        self.assertEqual(state.current, preimage)
        del state.current[script['metadata']['name']]
        with self.assertRaisesRegex(Rejected,'MATERIALIZER_LIVE_SCRIPT_REQUIRED'):
            authority.existing_job(state, prepared, name)

    def test_apply_rejects_current_rotation_or_publisher_drift_before_native_sql(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        for resource, field in ((authority.REGISTRY, 'registry'), ('internal-rpc-authority-publisher', 'publisher')):
            changed = copy.deepcopy(state)
            if field == 'registry':
                changed.current[resource]['metadata']['annotations'] = {'kodex.dev/rotation-operation': uuid(77)}
            else:
                changed.current[resource]['spec']['template']['metadata'] = {'annotations': {
                    'kodex.dev/authority-rotation-operation': uuid(77)}}
            with self.subTest(field=field), patch.object(completion, 'verify_schemas'), \
                    patch.object(upgrade, 'schema_proof') as proof, self.assertRaises(Rejected):
                upgrade.verify_apply(changed, prepared, result)
            proof.assert_not_called()

    def test_verify_apply_rejects_changed_file_bytes_before_discovery(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        with tempfile.TemporaryDirectory() as directory:
            receipt_path = Path(directory) / 'receipt'
            digest = write(receipt_path, result)
            render = Path(directory) / 'upgrade.yaml'
            upgrade.write_new(render, upgrade.render_bytes(prepared) + b'# changed bytes\n')
            args = [upgrade.__file__, 'verify-apply', '--context', 'synthetic', '--render', str(render),
                    '--bootstrap-completion-receipt', str(receipt_path), '--bootstrap-completion-sha256', digest,
                    '--allow-reconciled-bootstrap-completion']
            with patch.object(sys, 'argv', args), patch.object(upgrade, 'State') as kube, self.assertRaises(SystemExit):
                upgrade.main()
            kube.assert_not_called()

    def test_capture_cli_uses_original_target_and_records_exact_output_bytes(self):
        _, _, before, after, profile, state, receipt = self.prepared()
        raw = upgrade.render_bytes(upgrade.prepare(before, after, profile))
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for name, value in (('before.yaml', before), ('target.yaml', after), ('prepared.yaml', raw)):
                upgrade.write_new(root / name, value)
            previous = root / 'previous.json'
            previous_digest = write(previous, receipt)
            out = root / 'receipt.json'
            args = [upgrade.__file__, 'capture', '--context', 'synthetic',
                    '--render', str(root / 'prepared.yaml'), '--previous-render', str(root / 'before.yaml'),
                    '--target-render', str(root / 'target.yaml'), '--previous-receipt', str(previous),
                    '--previous-receipt-sha256', previous_digest, '--output', str(out)]
            with patch.object(sys, 'argv', args), patch.object(state, 'discover', create=True), \
                    patch.object(upgrade, 'State', return_value=state), patch.object(completion, 'verify_schemas'), \
                    patch.object(upgrade, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f' * 64):
                upgrade.main()
            result = completion.load(out, upgrade.sha(out.read_bytes()), True)
            self.assertEqual(result['jobs'], receipt['jobs'])
            self.assertEqual(result['evidence']['prepared_render_sha256'], upgrade.sha(raw))

    def test_capture_requires_original_target_and_rejects_changed_target_pin(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        state.calls.clear()
        with self.assertRaisesRegex(Rejected, 'UPGRADE_IMAGE_RENDER_INPUTS_REQUIRED'):
            upgrade.capture(state, prepared, old, receipt, 'e' * 64)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_RENDER_PIN_MISMATCH'):
            upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after + b'\n'))
        self.assertEqual(state.calls, [])

    def test_ttl_absence_uses_exact_previous_receipt_without_synthesizing_completion(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        state.current = {}
        result = self.capture(state, upgrade.prepare(before, after, profile), old, receipt, before, after)
        self.assertEqual(result['jobs'], receipt['jobs'])
        self.assertEqual(state.current, {})
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt'
            digest = write(path, result)
            with self.assertRaises(Rejected): completion.load(path, digest)
            self.assertEqual(completion.load(path, digest, True), result)

    def test_receipt_from_reconciled_history_keeps_unobserved_timestamps(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        receipt['origin'] = completion.ORIGINS[1]
        for row in receipt['jobs']: row['completion_time'] = None
        receipt['evidence'] = {name: 'd' * (40 if name == 'verification_source_sha' else 64) for name in
            ('inventory_sha256', 'namespace_inventory_sha256', 'verification_sha256',
             'verification_source_sha', 'verification_archive_sha256')}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'previous'
            receipt = completion.load(path, write(path, receipt), True)
        state.current = {}
        result = self.capture(state, upgrade.prepare(before, after, profile), old, receipt, before, after)
        self.assertTrue(all(row['completion_time'] is None for row in result['jobs']))
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'receipt'
            self.assertEqual(completion.load(path, write(path, result), True), result)

    def test_profiles_are_distinct_and_reject_schema_source_and_unknown_field_drift(self):
        _, _, _, _, profile, _, _ = self.prepared()
        for field, value in (('schema', upgrade.SCHEMA), ('upgrade_kind', 'FORWARD_MIGRATION'),
                             ('target_source_sha', profile['previous_source_sha']), ('unknown', 'synthetic'),
                             ('from_schema_heads', {**profile['from_schema_heads'], 'control-plane': 20261107000100}),
                             ('to_schema_heads', {**profile['to_schema_heads'], 'email-bridge': 20260905000300})):
            with self.subTest(field=field), self.assertRaises(Rejected): upgrade.validate({**profile, field: value})
        forward = {k: v for k, v in profile.items() if k != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        with self.assertRaises(Rejected): upgrade.validate(forward)

    def test_changed_bootstrap_effect_is_rejected_for_all_five_jobs(self):
        _, target, before, _, profile, _, _ = self.prepared()
        for name in completion.JOBS:
            for field, value in (('args', ['status']), ('command', ['/bin/false']),
                                 ('env', [{'name': 'FOREIGN', 'value': 'synthetic'}]),
                                 ('image', 'registry.example.invalid/unpinned:latest')):
                changed = copy.deepcopy(target)
                completion.desired_jobs(changed)[name]['spec']['template']['spec']['containers'][0][field] = value
                after = yaml.safe_dump_all(changed).encode()
                with self.subTest(name=name, field=field), self.assertRaises(Rejected):
                    upgrade.prepare(before, after, {**profile, 'target_render_sha256': upgrade.sha(after)})
            for field, value in (('serviceAccountName', 'foreign'), ('volumes', [{'name': 'foreign', 'emptyDir': {}}])):
                changed = copy.deepcopy(target)
                completion.desired_jobs(changed)[name]['spec']['template']['spec'][field] = value
                after = yaml.safe_dump_all(changed).encode()
                with self.subTest(name=name, field=field), self.assertRaises(Rejected):
                    upgrade.prepare(before, after, {**profile, 'target_render_sha256': upgrade.sha(after)})

    def test_replacement_failed_job_receipt_or_cluster_drift_stops_before_native_proof(self):
        for change in ('uid', 'failed', 'receipt', 'cluster', 'namespace', 'target_spec'):
            old, _, before, after, profile, state, receipt = self.prepared()
            prepared = upgrade.prepare(before, after, profile)
            if change == 'uid': state.current[upgrade.MIGRATION]['metadata']['uid'] = uuid(900)
            elif change == 'failed': state.current[upgrade.MIGRATION]['status']['active'] = 1
            elif change == 'receipt': receipt['jobs'][0]['desired_sha256'] = '0' * 64
            elif change == 'cluster': state.cluster_uid = uuid(901)
            elif change == 'namespace': state.namespace_uid = uuid(902)
            else: completion.desired_jobs(prepared)[upgrade.MIGRATION]['spec']['backoffLimit'] = 1
            with self.subTest(change=change), patch.object(completion, 'verify_schemas'), \
                    patch.object(upgrade, 'schema_proof') as proof, self.assertRaises(Rejected):
                upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
            proof.assert_not_called()

    def test_native_schema_failure_and_late_job_replacement_fail_closed(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'verify_schemas'), \
                patch.object(upgrade, 'schema_proof', side_effect=Rejected('NATIVE_SCHEMA_FAILED')), self.assertRaises(Rejected):
            upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
        def replaced(*args):
            state.current[upgrade.MIGRATION]['metadata']['uid'] = uuid(903)
            return 'f' * 64
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'verify_schemas'), \
                patch.object(upgrade, 'schema_proof', side_effect=replaced) as proof, self.assertRaises(Rejected):
            upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
        proof.assert_called_once()

    def test_apply_rechecks_job_identity_after_native_proof_before_returning_success(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        def replaced(*args):
            state.current[upgrade.MIGRATION]['metadata']['uid'] = uuid(905)
            return 'f' * 64
        with patch.object(completion, 'verify_schemas'), \
                patch.object(upgrade, 'schema_proof', side_effect=replaced) as proof, self.assertRaises(Rejected):
            upgrade.verify_apply(state, prepared, result)
        proof.assert_called_once()

    def test_render_pins_and_profile_materialization_are_verified_before_cluster_access(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        for changed_before, changed_after in ((before + b'\n', after), (before, after + b'\n')):
            with self.assertRaises(Rejected): upgrade.prepare(changed_before, changed_after, profile)
        prepared = upgrade.prepare(before, after, profile)
        profile_resource = next(r for r in prepared if r['metadata']['name'].startswith('kodex-bootstrap-upgrade-'))
        profile_resource['immutable'] = False
        state.calls.clear()
        with self.assertRaises(Rejected): upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
        self.assertEqual(state.calls, [])

    def test_current_catalog_capture_and_apply_preserve_completion_for_both_acl_profiles(self):
        version = upgrade.CURRENT_IMAGE_SCHEMA
        old, _, before, after, profile, state, receipt = self.prepared(version)
        state.kubeconfig = Path('/operator.example.invalid/kubeconfig')
        for mode, digest in upgrade.CURRENT_IMAGE_CATALOG_SHA256.items():
            with self.subTest(mode=mode):
                prepared = upgrade.prepare(before, after, profile | {'schema_profile': mode})
                actual = {'database': 'control_plane', 'readOnly': 'on', 'serverVersionNum': 180003,
                          'gooseVersion': version, 'historySHA256': upgrade.CURRENT_IMAGE_HISTORY_SHA256,
                          'catalogSHA256': digest, 'publicSequenceSafe': True}
                raw = json.dumps(actual).encode()
                with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'verify_schemas'), \
                        patch.object(upgrade.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=raw)) as native:
                    captured = upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
                    verified = upgrade.verify_apply(state, prepared, captured)
                    self.assertEqual(captured['jobs'], receipt['jobs'])
                    self.assertEqual(verified['schema_proof_sha256'], upgrade.sha(raw))
                    self.assertEqual(native.call_count, 2)
                    for call in native.call_args_list:
                        self.assertEqual(call.args[0][:5], ['kubectl', '--kubeconfig', str(state.kubeconfig),
                                                          '--context', state.context])
                        query = call.kwargs['input']
                        self.assertIn(b'BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;', query)
                        self.assertIn(b'-- name: managed_kubernetes_catalog :one', query)
                        self.assertNotIn(b'KODEX_MANAGED_KUBERNETES_CATALOG', query)
                    captured['evidence']['schema_proof_sha256'] = '0' * 64
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PROOF_DRIFT'):
                        upgrade.verify_apply(state, prepared, captured)

    def test_current_catalog_rejects_history_acl_server_or_sequence_drift(self):
        _, _, _, _, profile, state, _ = self.prepared(upgrade.CURRENT_IMAGE_SCHEMA)
        state.kubeconfig = None
        plain = {'database': 'control_plane', 'readOnly': 'on', 'serverVersionNum': 180003,
                 'gooseVersion': upgrade.CURRENT_IMAGE_SCHEMA, 'historySHA256': upgrade.CURRENT_IMAGE_HISTORY_SHA256,
                 'catalogSHA256': upgrade.CURRENT_IMAGE_CATALOG_SHA256['plain'], 'publicSequenceSafe': True}
        for delta in ({'database': 'other'}, {'readOnly': 'off'}, {'serverVersionNum': 180004},
                      {'gooseVersion': upgrade.CURRENT_IMAGE_SCHEMA + 1}, {'historySHA256': '0' * 64},
                      {'catalogSHA256': upgrade.CURRENT_IMAGE_CATALOG_SHA256['backup']},
                      {'publicSequenceSafe': False}, {'publicSequenceSafe': 1}, {'unexpected': 'extra'}):
            with self.subTest(delta=delta), patch.object(upgrade.subprocess, 'run', return_value=SimpleNamespace(
                    returncode=0, stdout=json.dumps(plain | delta).encode())), \
                    self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_CATALOG_REJECTED'):
                upgrade.schema_proof(state, 'plain', upgrade.CURRENT_IMAGE_SCHEMA)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(profile | {'to_schema_heads': profile['to_schema_heads'] | {'control-plane': upgrade.CURRENT_IMAGE_SCHEMA + 1}})
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward | {'schema': upgrade.SCHEMA})

    def test_workspace_snapshot_forward_accepts_its_published_predecessors(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for predecessor in (upgrade.RUNTIME_IMAGE_PURGE_SCHEMA, upgrade.WORKFLOW_CONFLUENCE_IMAGE_SCHEMA,
                            upgrade.CHAT_PINS_IMAGE_SCHEMA, upgrade.WORK_MESSAGE_CANCEL_IMAGE_SCHEMA,
                            upgrade.RUNTIME_INSPECTION_IMAGE_SCHEMA, upgrade.MODEL_PROBE_IMAGE_SCHEMA,
                            upgrade.WORKFLOW_CALLBACK_FILE_PIN_IMAGE_SCHEMA,
                            upgrade.WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA):
            with self.subTest(predecessor=predecessor):
                forward['from_schema_heads'] = forward['from_schema_heads'] | {'control-plane': predecessor}
                self.assertEqual(upgrade.validate(forward), forward)
        for invalid in (upgrade.RUNTIME_IMAGE_PREPARATION_SCHEMA, upgrade.CHAT_RESUME_IMAGE_SCHEMA,
                        upgrade.WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA):
            with self.subTest(invalid=invalid), self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                upgrade.validate(forward | {'from_schema_heads': forward['from_schema_heads'] | {'control-plane': invalid}})

    def test_room_bundle_matches_all_independent_catalog_measurements(self):
        directory = Path(__file__).resolve().parents[2] / 'services/internal/control-plane/internal/repository/postgres/platform/testdata'
        previous = None
        for name in ('chat_shares', 'chat_overview', 'private_files', 'chat_rooms', 'support_views',
                     'chat_room_outputs', 'local_model_providers', 'workflow_gate_pause', 'chat_text_review',
                     'jira_description', 'continuation_revision', 'workflow_journal_effect', 'model_choice', 'github_review_url', 'git_workspace', 'application_release', 'git_workflow', 'automations', 'git_transfer', 'coordinator_retry'):
            with self.subTest(name=name):
                measured = json.loads((directory / f'{name}_catalog.json').read_bytes())
                version = measured['version']
                self.assertEqual(upgrade.EXACT_CATALOG_PROOFS[version], (measured['historyDigest'], {
                    'plain': measured['catalogDigest'], 'backup': measured['backupCatalogDigest'],
                }))
                if previous:
                    self.assertEqual(upgrade.EXACT_CATALOG_FORWARD[version], (previous,))
                previous = version
        self.assertEqual(upgrade.combined_predecessor(upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA), upgrade.CHAT_SHARING_IMAGE_SCHEMA)
        self.assertEqual(previous, upgrade.CURRENT_IMAGE_SCHEMA)

    def test_each_schema_requires_its_proved_predecessor(self):
        for target, predecessor, skipped in (
            (upgrade.COORDINATOR_RETRY_SCHEMA, upgrade.GIT_TRANSFER_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.COORDINATOR_RETRY_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GIT_TRANSFER_SCHEMA, upgrade.AUTOMATIONS_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GIT_TRANSFER_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.AUTOMATIONS_SCHEMA, upgrade.GIT_WORKFLOW_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.AUTOMATIONS_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GIT_WORKFLOW_SCHEMA, upgrade.APPLICATION_RELEASE_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GIT_WORKFLOW_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.APPLICATION_RELEASE_SCHEMA, upgrade.GIT_WORKSPACE_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.APPLICATION_RELEASE_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GIT_WORKSPACE_SCHEMA, upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA),
            (upgrade.GITHUB_REVIEW_URL_SCHEMA, upgrade.MODEL_CHOICE_SCHEMA, upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA),
            (upgrade.MODEL_CHOICE_SCHEMA, upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA, upgrade.CONTINUATION_REVISION_SCHEMA),
            (upgrade.MODEL_CHOICE_SCHEMA, upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA),
            (upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA, upgrade.CONTINUATION_REVISION_SCHEMA, upgrade.JIRA_DESCRIPTION_SCHEMA),
            (upgrade.WORKFLOW_JOURNAL_EFFECT_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.CONTINUATION_REVISION_SCHEMA, upgrade.JIRA_DESCRIPTION_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.CONTINUATION_REVISION_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.JIRA_DESCRIPTION_SCHEMA, upgrade.CHAT_TEXT_REVIEW_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.JIRA_DESCRIPTION_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.CHAT_TEXT_REVIEW_SCHEMA, upgrade.GATE_PAUSE_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.CHAT_TEXT_REVIEW_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.GATE_PAUSE_SCHEMA, upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA),
            (upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_ROOM_OUTPUTS_SCHEMA, upgrade.SUPPORT_VIEWS_SCHEMA),
            (upgrade.LOCAL_MODEL_PROVIDERS_SCHEMA, upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROBE_IMAGE_SCHEMA),
            (upgrade.CHAT_ROOM_OUTPUTS_SCHEMA, upgrade.SUPPORT_VIEWS_SCHEMA, upgrade.CHAT_ROOMS_SCHEMA),
            (upgrade.CHAT_ROOM_OUTPUTS_SCHEMA, upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROBE_IMAGE_SCHEMA),
            (upgrade.SUPPORT_VIEWS_SCHEMA, upgrade.CHAT_ROOMS_SCHEMA, upgrade.PRIVATE_FILES_SCHEMA),
            (upgrade.SUPPORT_VIEWS_SCHEMA, upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROJECT_FILES_IMAGE_SCHEMA),
            (upgrade.CHAT_ROOMS_SCHEMA, upgrade.PRIVATE_FILES_SCHEMA, upgrade.CHAT_OVERVIEW_SCHEMA),
            (upgrade.PRIVATE_FILES_SCHEMA, upgrade.CHAT_OVERVIEW_SCHEMA, upgrade.CHAT_SHARING_IMAGE_SCHEMA),
            (upgrade.CHAT_OVERVIEW_SCHEMA, upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROBE_IMAGE_SCHEMA),
            (upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROBE_IMAGE_SCHEMA, upgrade.RUN_VISIBILITY_SCHEMA),
            (upgrade.CHAT_SHARING_IMAGE_SCHEMA, upgrade.PROJECT_FILES_IMAGE_SCHEMA, upgrade.RUN_VISIBILITY_SCHEMA),
            (upgrade.PROBE_IMAGE_SCHEMA, upgrade.PROJECT_FILES_IMAGE_SCHEMA, upgrade.RUN_VISIBILITY_SCHEMA),
            (upgrade.PROJECT_FILES_IMAGE_SCHEMA, upgrade.RUN_VISIBILITY_SCHEMA, upgrade.AVAILABILITY_IMAGE_SCHEMA),
            (upgrade.RUN_VISIBILITY_SCHEMA, upgrade.AVAILABILITY_IMAGE_SCHEMA, upgrade.REHEARSAL_IMAGE_SCHEMA),
            (upgrade.AVAILABILITY_IMAGE_SCHEMA, upgrade.REHEARSAL_IMAGE_SCHEMA, upgrade.SKILL_FILE_IMAGE_SCHEMA),
            (upgrade.REHEARSAL_IMAGE_SCHEMA, upgrade.SKILL_FILE_IMAGE_SCHEMA, upgrade.INSTALLATION_BACKUP_IMAGE_SCHEMA),
            (upgrade.SKILL_FILE_IMAGE_SCHEMA, upgrade.INSTALLATION_BACKUP_IMAGE_SCHEMA, upgrade.ROUTE_DECISION_IMAGE_SCHEMA),
            (upgrade.INSTALLATION_BACKUP_IMAGE_SCHEMA, upgrade.ROUTE_DECISION_IMAGE_SCHEMA, upgrade.PRIVATE_CHAT_IMAGE_SCHEMA),
            (upgrade.ROUTE_DECISION_IMAGE_SCHEMA, upgrade.PRIVATE_CHAT_IMAGE_SCHEMA, upgrade.DELIVERY_LIMITS_IMAGE_SCHEMA),
        ):
            _, _, _, _, profile, _, _ = self.prepared(target)
            forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
            forward['schema'] = upgrade.SCHEMA
            for mode in ('plain', 'backup'):
                with self.subTest(target=target, mode=mode):
                    forward['schema_profile'] = mode
                    forward['from_schema_heads']['control-plane'] = predecessor
                    self.assertEqual(upgrade.validate(forward), forward)
                    forward['from_schema_heads']['control-plane'] = skipped
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                        upgrade.validate(forward)

    def test_private_chat_requires_the_proved_session_delivery_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.PRIVATE_CHAT_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.DELIVERY_LIMITS_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.AGENT_FILE_LIMITS_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_session_delivery_requires_the_proved_agent_limits_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.DELIVERY_LIMITS_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.AGENT_FILE_LIMITS_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.VFS_RESULT_PURGE_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_agent_file_limits_require_the_proved_folder_purge_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.AGENT_FILE_LIMITS_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.VFS_RESULT_PURGE_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.VFS_RESULT_FILES_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_result_folder_purge_requires_the_proved_result_folders_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.VFS_RESULT_PURGE_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.VFS_RESULT_FILES_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.CAPACITY_PAUSE_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_result_folders_require_the_proved_capacity_pause_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.VFS_RESULT_FILES_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.CAPACITY_PAUSE_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.ROUTE_REGISTRATION_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_capacity_pause_requires_the_proved_provider_route_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.CAPACITY_PAUSE_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.ROUTE_REGISTRATION_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_provider_route_registration_requires_the_proved_workspace_snapshot_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.ROUTE_REGISTRATION_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        for mode in ('plain', 'backup'):
            with self.subTest(mode=mode):
                forward['schema_profile'] = mode
                forward['from_schema_heads']['control-plane'] = upgrade.WORKSPACE_SNAPSHOT_FAILED_IMAGE_SCHEMA
                self.assertEqual(upgrade.validate(forward), forward)
                forward['from_schema_heads']['control-plane'] = upgrade.WORKFLOW_QUEUED_INITIAL_STEP_IMAGE_SCHEMA
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
                    upgrade.validate(forward)

    def test_chat_pins_schema_is_still_available_with_its_original_proofs(self):
        version = upgrade.CHAT_PINS_IMAGE_SCHEMA
        _, _, _, _, profile, state, _ = self.prepared(version)
        state.kubeconfig = None
        self.assertEqual(upgrade.validate(profile), profile)
        expected = {
            'plain': '5864f7d8c177ac567031ba10190d58829dfdbc33346a85927476c4c6aec4833c',
            'backup': '1a4d7f632c65cfd71aba1750a9685e77c45774ad591b99f46732aa061358624c',
        }
        for mode, digest in expected.items():
            raw = json.dumps({
                'database': 'control_plane', 'readOnly': 'on', 'serverVersionNum': 180003,
                'gooseVersion': version, 'historySHA256': '5a040d2ddd6c93924e6a946a5542af6c70b0ba910a5262cb5d9f4871ec1f20c9',
                'catalogSHA256': digest, 'publicSequenceSafe': True,
            }).encode()
            with self.subTest(mode=mode), patch.object(upgrade.subprocess, 'run', return_value=SimpleNamespace(
                    returncode=0, stdout=raw)):
                self.assertEqual(upgrade.schema_proof(state, mode, version), upgrade.sha(raw))
                with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_CATALOG_REJECTED'):
                    upgrade.schema_proof(state, mode, upgrade.CURRENT_IMAGE_SCHEMA)

    def test_operation_approval_schema_admits_only_the_proved_forward_edge(self):
        _, _, _, _, profile, state, _ = self.prepared(upgrade.GIT_PREVIEW_IMAGE_SCHEMA)
        state.kubeconfig = None
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        forward['from_schema_heads'] = forward['from_schema_heads'] | {
            'control-plane': upgrade.OPERATION_APPROVAL_IMAGE_SCHEMA,
        }
        self.assertEqual(upgrade.validate(forward), forward)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward | {'from_schema_heads': forward['from_schema_heads'] | {
                'control-plane': upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA,
            }})
        previous = upgrade.OPERATION_APPROVAL_IMAGE_SCHEMA
        history, catalogs = upgrade.EXACT_CATALOG_PROOFS[previous]
        for mode, digest in catalogs.items():
            with self.subTest(mode=mode):
                raw = json.dumps({
                    'database': 'control_plane', 'readOnly': 'on', 'serverVersionNum': 180003,
                    'gooseVersion': previous, 'historySHA256': history, 'catalogSHA256': digest,
                    'publicSequenceSafe': True,
                }).encode()
                with patch.object(upgrade.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=raw)):
                    self.assertEqual(upgrade.schema_proof(state, mode, previous), upgrade.sha(raw))
                    with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_CATALOG_REJECTED'):
                        upgrade.schema_proof(state, mode, upgrade.GIT_PREVIEW_IMAGE_SCHEMA)

    def test_project_purge_schema_requires_the_git_preview_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.GIT_PREVIEW_PURGE_IMAGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        forward['from_schema_heads'] = forward['from_schema_heads'] | {
            'control-plane': upgrade.GIT_PREVIEW_IMAGE_SCHEMA,
        }
        self.assertEqual(upgrade.validate(forward), forward)
        forward['from_schema_heads']['control-plane'] = upgrade.OPERATION_APPROVAL_IMAGE_SCHEMA
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward)

    def test_runtime_image_preparation_requires_the_project_purge_schema(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.RUNTIME_IMAGE_PREPARATION_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        forward['from_schema_heads'] = forward['from_schema_heads'] | {
            'control-plane': upgrade.GIT_PREVIEW_PURGE_IMAGE_SCHEMA,
        }
        self.assertEqual(upgrade.validate(forward), forward)
        forward['from_schema_heads']['control-plane'] = upgrade.GIT_PREVIEW_IMAGE_SCHEMA
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward)

    def test_project_purge_image_preparation_requires_the_exact_predecessor(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.RUNTIME_IMAGE_PURGE_SCHEMA)
        forward = {key: value for key, value in profile.items() if key != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        forward['from_schema_heads'] = forward['from_schema_heads'] | {
            'control-plane': upgrade.RUNTIME_IMAGE_PREPARATION_SCHEMA,
        }
        self.assertEqual(upgrade.validate(forward), forward)
        forward['from_schema_heads']['control-plane'] = upgrade.GIT_PREVIEW_PURGE_IMAGE_SCHEMA
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward)

    def test_composed_051_capture_and_apply_use_the_release_sql_and_exact_verifier(self):
        version = upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA
        old, _, before, after, profile, state, receipt = self.prepared(version)
        state.kubeconfig = Path('/operator.example.invalid/kubeconfig')
        directory = Path(upgrade.__file__).resolve().parent.parent / 'release'
        query = (directory / 'workflow-file-provenance-backup-migration.sql').read_bytes()
        composed_digest = '31d4205868c2e96b508f8c1ce3572a55477407580486053a23c16044227d80ad'
        proof = {'profile': 'WORKFLOW_FILE_PROVENANCE_BACKUP_051', 'database': 'control_plane',
                 'readOnly': 'on', 'gooseVersion': version, 'serverVersionNum': 180003,
                 'backupQualification': 'CANONICAL_BACKUP', 'publicSequenceSafe': True, 'historyMatches': True,
                 'schemaMatches': True, 'artifactPredecessorApplied': True,
                 'schemaCatalog': {'catalogDigest': composed_digest}}
        run = subprocess.run

        def fake_kubectl(args, **kwargs):
            if args[0] == 'node':
                return run(args, **kwargs)
            self.assertEqual(args, ['kubectl', '--kubeconfig', str(state.kubeconfig), '--context', state.context,
                                    '--request-timeout=15s', '-n', 'kodex-system', 'exec', '-i',
                                    'kodex-postgresql-0', '--', 'psql', '-XqAt', '-U', 'postgres', '-d',
                                    'control_plane', '-v', 'ON_ERROR_STOP=1'])
            self.assertEqual(kwargs['input'], query)
            return SimpleNamespace(returncode=0, stdout=json.dumps(proof).encode())

        prepared = upgrade.prepare(before, after, profile)
        self.assertEqual(completion.desired_jobs(prepared), completion.desired_jobs(old))
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'verify_schemas'), \
                patch.object(upgrade.subprocess, 'run', side_effect=fake_kubectl):
            result = upgrade.capture(state, prepared, old, receipt, 'e' * 64, image_render_inputs=(before, after))
            self.assertEqual(result['jobs'], receipt['jobs'])
            self.assertEqual(upgrade.verify_apply(state, prepared, result)['status'], 'SAME_SCHEMA_UPGRADE_APPLY_VERIFIED')

            for change in ({'readOnly': 'off'}, {'backupQualification': 'CUSTOM_BACKUP'},
                           {'gooseVersion': version - 100}, {'schemaMatches': False},
                           {'schemaCatalog': {'catalogDigest': '0' * 64}},
                           {'artifactPredecessorApplied': False,
                            'schemaCatalog': {'catalogDigest': 'f5116ee01372580ef4b06106afa3cdbb1a79c3f424740711d281aaf8879e4788'}}):
                with self.subTest(change=change), patch.dict(proof, change), \
                        self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_CATALOG_REJECTED'):
                    upgrade.verify_apply(state, prepared, result)

    def test_051_profile_cannot_select_plain_catalog_or_forward_migration(self):
        _, _, _, _, profile, _, _ = self.prepared(upgrade.WORKFLOW_FILE_PROVENANCE_SCHEMA)
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate({**profile, 'schema_profile': 'plain'})
        forward = {k: v for k, v in profile.items() if k != 'upgrade_kind'}
        forward['schema'] = upgrade.SCHEMA
        forward['from_schema_heads'] = {**profile['from_schema_heads'], 'control-plane': 20261121000100}
        with self.assertRaisesRegex(Rejected, 'UPGRADE_SCHEMA_PATH_REJECTED'):
            upgrade.validate(forward)

    def test_new_origin_does_not_accept_forward_receipt_or_fabricated_migration_evidence(self):
        old, _, before, after, profile, state, receipt = self.prepared()
        prepared = upgrade.prepare(before, after, profile)
        result = self.capture(state, prepared, old, receipt, before, after)
        with patch.object(completion, 'verify_schemas'), self.assertRaises(Rejected):
            upgrade.verify_apply(state, prepared, {**result, 'origin': upgrade.ORIGIN})
        for changes in ({'migration_job_uid': uuid(904)}, {'schema_proof_sha256': 'invalid'}, {'unknown': 'synthetic'},
                        {'prepared_render_sha256': ''}, {'prepared_render_sha256': None}):
            altered = copy.deepcopy(result)
            altered['evidence'].update(changes)
            if changes == {'prepared_render_sha256': None}:
                del altered['evidence']['prepared_render_sha256']
            with tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / 'receipt'
                with self.assertRaises(Rejected): completion.load(path, write(path, altered), True)

    def test_second_image_upgrade_preserves_original_uids_and_can_be_verified_again(self):
        old, target, before, after, profile, state, receipt = self.prepared()
        first = upgrade.prepare(before, after, profile)
        first_receipt = self.capture(state, first, old, receipt, before, after)
        upgrade.installation(target)['source.sha'] = 'c' * 40
        pin_materializer(target, 'c' * 40)
        for job in completion.desired_jobs(target).values():
            job['spec']['template']['spec']['containers'][0]['image'] = 'registry.example.invalid/kodex/cli@sha256:' + 'c' * 64
        before2, after2 = upgrade.render_bytes(first), yaml.safe_dump_all(target).encode()
        profile2 = {**profile, 'previous_source_sha': 'b' * 40, 'target_source_sha': 'c' * 40,
                    'previous_render_sha256': upgrade.sha(before2), 'target_render_sha256': upgrade.sha(after2)}
        second = upgrade.prepare(before2, after2, profile2)
        final = self.capture(state, second, first, first_receipt, before2, after2)
        self.assertEqual(final['jobs'], receipt['jobs'])
        for _ in range(2):
            with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof', return_value='f' * 64):
                upgrade.verify_apply(state, second, final)
        with patch.object(completion, 'verify_schemas'), patch.object(upgrade, 'schema_proof') as proof, \
                self.assertRaisesRegex(Rejected, 'UPGRADE_PREPARED_RENDER_DRIFT'):
            upgrade.verify_apply(state, second, first_receipt)
        proof.assert_not_called()


if __name__ == '__main__': unittest.main()
