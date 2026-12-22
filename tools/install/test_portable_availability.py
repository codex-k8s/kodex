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
