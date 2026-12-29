"""Проверки изменения времени готовности без замены шаблона и без повтора неизвестной записи."""

from copy import deepcopy
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import portable_availability as monitor
import portable_wizard as wizard


class AvailabilityTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.directory = Path(work.name)
        name = monitor.COMPONENTS[0]
        self.live = dict(
            apiVersion='apps/v1',
            kind='Deployment',
            metadata=dict(
                name=name,
                namespace=monitor.rollout.NAMESPACE,
                generation=12,
                uid='e9401530-fb01-4b9c-b6dd-e6add0a5acac',
                resourceVersion='96',
            ),
            spec=dict(
                replicas=3,
                selector=dict(matchLabels={'app.kubernetes.io/name': name}),
                strategy=dict(type='RollingUpdate', rollingUpdate=dict(maxUnavailable=0, maxSurge=1)),
                template={'stamp': 'not-in-journal'},
            ),
            status=dict(
                readyReplicas=3, updatedReplicas=3, availableReplicas=3, replicas=3, observedGeneration=12
            ),
        )
        self.plan = dict(
            context='fixture',
            target={'clusterUID': 'cluster'},
            installation='uid',
            services=[monitor.describe(self.live, name)],
        )
        self.review = monitor.preview(self.plan)
        self.writes = 0
        self.mode = 'lost'
        for method, result in [('read', self.live), ('target', self.plan['target'])]:
            mock = patch.object(monitor.rollout, method, return_value=result)
            mock.start()
            self.addCleanup(mock.stop)

    def call(self, args):
        changes = json.loads(args[args.index('--patch') + 1])
        self.assertEqual(
            changes[:-1],
            [
                dict(op='test', path='/metadata/' + key, value=self.live['metadata'][key])
                for key in ('uid', 'resourceVersion', 'generation')
            ],
        )
        self.assertEqual(changes[-1], dict(op='add', path='/spec/minReadySeconds', value=10))
        candidate = deepcopy(self.live)
        candidate['spec']['minReadySeconds'] = 10
        candidate['metadata']['generation'] += 1
        candidate['status']['observedGeneration'] += 1
        if self.mode == 'admission':
            candidate['spec']['replicas'] = 0
        if '--dry-run=server' not in args:
            self.writes += 1
            if self.mode != 'denied':
                self.live.update(candidate)
            raise OSError('no reply')
        return json.dumps(candidate).encode()

    def apply(self):
        monitor.apply(self, self.plan, self.directory, self.review)

    def test_observed_generation_waits_for_available_replicas_without_retrying_patch(self):
        def read(*_):
            result = deepcopy(self.live)
            if self.writes and not pause.called:
                result['status']['availableReplicas'] = 1
            return result

        with patch.object(monitor.time, 'sleep') as pause, patch.object(monitor.rollout, 'read', read):
            self.apply()
        pause.assert_called_once_with(1)
        self.assertEqual(self.writes, 1)
        self.assertEqual(wizard.read_json(next(self.directory.glob('*.json')))['observed'], [monitor.COMPONENTS[0]])

    def test_loss_of_ready_pod_or_replacement_stops_immediately(self):
        def read(*_):
            result = deepcopy(self.live)
            if self.writes:
                result['status']['readyReplicas'] = 2
            return result

        with patch.object(monitor.time, 'sleep') as pause, patch.object(monitor.rollout, 'read', read):
            with self.assertRaisesRegex(wizard.Rejected, 'NOT_READY'):
                self.apply()
        pause.assert_not_called()
        self.assertEqual(self.writes, 1)
        self.assertEqual(wizard.read_json(next(self.directory.glob('*.json')))['observed'], [])

    def test_partial_plan_checks_identity_and_all_generations(self):
        plan = deepcopy(self.plan)
        first = plan['services'][0]
        second = first | dict(name='second', uid='other')
        plan['services'].append(second)
        current = plan | dict(services=[first | dict(original=first['expected'], generation=13), second])
        self.assertTrue(monitor.matches_intermediate(plan, current, {'second'}))
        self.assertFalse(monitor.matches_intermediate(plan, current | dict(installation='changed'), {'second'}))
        self.assertFalse(monitor.matches_intermediate(plan, current | dict(services=[
            current['services'][0], second | dict(generation=14)]), {'second'}))

    def test_loss_observed_exactly_once(self):
        self.apply()
        self.assertEqual(self.writes, 1)
        self.assertNotIn('not-in-journal', next(self.directory.glob('*.json')).read_text())
        self.plan['services'][0] = monitor.describe(self.live, monitor.COMPONENTS[0])
        self.assertFalse(monitor.preview(self.plan).changes)
        with self.assertRaises(wizard.Rejected):
            self.apply()
        self.assertEqual(self.writes, 1)

    def test_changed_admission(self):
        self.mode = 'admission'
        with self.assertRaisesRegex(wizard.Rejected, 'TARGET_CHANGED'):
            self.apply()
        self.assertEqual(self.writes, 0)

    def test_no_retry_after_missing_confirmation(self):
        self.mode = 'denied'
        with self.assertRaisesRegex(wizard.Rejected, 'UNCONFIRMED'):
            self.apply()
        self.assertEqual(self.writes, 1)
        self.assertEqual(wizard.read_json(next(self.directory.glob('*.json')))['intent'], monitor.COMPONENTS[0])

    def test_drift_or_unavailable(self):
        self.plan['context'] = 'other'
        with self.assertRaisesRegex(wizard.Rejected, 'TARGET_CHANGED'):
            self.apply()
        self.live['status']['availableReplicas'] = 1
        with self.assertRaisesRegex(wizard.Rejected, 'NOT_READY'):
            monitor.describe(self.live, monitor.COMPONENTS[0])
        self.assertEqual(self.writes, 0)

    def test_keep_stronger_setting_and_reject_strategy(self):
        self.live['spec']['minReadySeconds'] = 35
        entry = monitor.describe(self.live, monitor.COMPONENTS[0])
        self.assertEqual(entry['after'], 35)
        self.live['spec']['strategy']['rollingUpdate']['maxUnavailable'] = 1
        with self.assertRaisesRegex(monitor.rollout.Rejected, 'STRATEGY_REQUIRED'):
            monitor.describe(self.live, monitor.COMPONENTS[0])

    def test_readiness_requires_positive_offer_receipt(self):
        import maintenance_availability_queue as queue

        binding = dict(backend=dict(system='1', database=2), statefulSetUID='uid')
        plan = dict(self.plan, connection='local')
        plan['services'].extend(
            dict(name=name, replicas=2, before=12, after=12, uid=name, original='same', expected='same', generation=1)
            for name in monitor.COMPONENTS[1:]
        )
        target = queue.identity(plan, binding, self.directory)
        with patch.object(monitor, 'snapshot', return_value=plan), patch.object(queue.database, 'execute') as execute:
            for receipt in ({}, {'offered': False}, {'offered': 1}, None):
                execute.side_effect = [{}, receipt]
                with self.assertRaisesRegex(wizard.Rejected, queue.UNKNOWN):
                    queue.cycle(self, {}, self.directory, target, binding)
            execute.side_effect = [{}, {'offered': True}]
            self.assertEqual(queue.cycle(self, {}, self.directory, target, binding), 'READY')
            self.assertEqual(execute.call_count, 10)
            self.assertEqual(self.writes, 0)

    def test_owner_plan(self):
        import maintenance_availability_queue as queue

        self.plan['services'].extend(
            dict(name=name, replicas=2, before=12, after=12, uid=name, original='same', expected='same', generation=1)
            for name in monitor.COMPONENTS[1:]
        )
        self.review = monitor.preview(self.plan)
        offer = dict(operation='1'*64, version=2, verified=0, step='REQUESTED', checking=False, expired=False,
                     intervals=queue.intervals(self.plan), plan=self.review.digest)
        calls = []

        def snapshot(*_):
            result = deepcopy(self.plan)
            result['services'][0] = monitor.describe(self.live, monitor.COMPONENTS[0])
            return result

        def run(template, **args):
            self.assertEqual(template, queue.TRANSITION)
            calls.append((args['version'], args['verified'], args['checking']))
            return dict(changed=True)

        with patch.object(monitor, 'snapshot', snapshot):
            expired = offer | dict(expired=True)
            queue.process(self, {}, self.directory, run, expired)
            self.assertEqual(expired['step'], 'FAILED')
            other = offer | dict(plan='2'*64)
            queue.process(self, {}, self.directory, run, other)
            self.assertEqual(other['step'], 'FAILED')
            denied = dict(offer)
            queue.process(self, {}, self.directory, lambda _, **kw: dict(changed=kw['checking'] != 'true'), denied)
            self.assertEqual(denied['step'], 'FAILED')
            self.assertEqual(self.writes, 0)
            calls.clear()
            request = dict(offer)
            queue.process(self, {}, self.directory, run, request)
            self.assertEqual(request['step'], 'SUCCEEDED')
            self.assertEqual(calls, [(2, 0, 'false'), (3, 0, 'true'), (4, 1, 'false'), (5, 1, 'false')])
            self.assertEqual(self.writes, 1)
            # Утерян ответ после изменения. Наблюдаем без второго patch.
            pending = offer | dict(step='APPLYING', version=4, checking=True)
            queue.process(self, {}, self.directory, run, pending)
            self.assertEqual(pending['step'], 'SUCCEEDED')
            self.live['metadata']['generation'] += 1
            self.live['status']['observedGeneration'] += 1
            pending = offer | dict(step='APPLYING', version=4, checking=True)
            queue.process(self, {}, self.directory, run, pending)
            self.assertEqual(pending['step'], 'FAILED')
            self.assertEqual(self.writes, 1)
