"""Проверяет недопуск пробы со старым или неподтверждённым составом Pod."""
import copy
import json
import unittest
from unittest.mock import patch
import uuid

import provider_probe_rollout as rollout
from deployment_profile import Rejected


def fixture(names):
    """Строит API readback с точной цепочкой Deployment → ReplicaSet → Pod."""
    def owned(name, number, parents=()):
        return {'name': name, 'namespace': rollout.NAMESPACE, 'uid': str(uuid.UUID(int=number)),
                'resourceVersion': '1', 'labels': {rollout.LABEL: name, 'app.kubernetes.io/part-of': 'kodex'},
                **({'ownerReferences': [{'apiVersion': 'apps/v1', 'kind': kind, 'uid': parent['uid'],
                                          'name': parent['name'], 'controller': True} for kind, parent in parents]}
                   if parents else {})}

    desired, deployments, replica_sets, pods = {}, {}, [], []
    for index, name in enumerate(names, 1):
        digest = 'sha256:' + 'a' * 64
        image = f'fixture.invalid/{name}@{digest}'
        deploy = {'apiVersion': 'apps/v1', 'kind': 'Deployment', 'metadata': owned(name, index),
                  'spec': {'replicas': 1, 'selector': {'matchLabels': {rollout.LABEL: name}},
                           'template': {'spec': {'containers': [{'name': name, 'image': image}]}}}}
        desired[name] = copy.deepcopy(deploy)
        deploy['metadata']['generation'] = 1
        deploy['status'] = {field: 1 for field in ('observedGeneration', 'replicas', 'updatedReplicas',
                                                  'readyReplicas', 'availableReplicas')}
        deployments[name] = deploy
        rs = owned(name + '-new', 100 + index, [('Deployment', deploy['metadata'])])
        rs['labels'][rollout.LABEL] = name
        replica_sets.append({'metadata': rs, 'spec': {'replicas': 1}})
        pod = owned(name + '-new-one', 200 + index, [('ReplicaSet', rs)])
        pod['labels'][rollout.LABEL] = name
        pods.append({'metadata': pod, 'spec': {'nodeName': 'worker', 'containers': [{'name': name, 'image': image}]},
                     'status': {'phase': 'Running', 'conditions': [{'type': 'Ready', 'status': 'True'}],
                                'containerStatuses': [{'name': name, 'imageID': 'containerd://' + digest, 'ready': True}]}})
    return desired, deployments, replica_sets, pods


class State:
    """Подставляет только scoped read-only Kubernetes GET из fixture."""
    context = 'synthetic'

    def __init__(self, deployments, replica_sets, pods):
        self.deployments, self.replica_sets, self.pods = deployments, replica_sets, pods

    def call(self, args):
        if args[:3] != ['-n', rollout.NAMESPACE, 'get'] or args[-2:] != ['-o', 'json']:
            raise AssertionError('unexpected Kubernetes operation')
        if args[3].startswith('deployment.apps/') and len(args) == 6:
            return json.dumps(self.deployments[args[3].split('/', 1)[1]])
        if args[3] == 'replicasets.apps' and len(args) == 6:
            return json.dumps({'items': self.replica_sets})
        if args[3] != 'pods' or len(args) != 6:
            raise AssertionError('unexpected Kubernetes scope')
        return json.dumps({'items': self.pods})


class Tests(unittest.TestCase):
    def test_reads_exact_cohort_again_on_partial_retry(self):
        desired, *resources = fixture((*rollout.OWNER_NAMES, rollout.GATEWAY))
        state = State(*resources)
        owner_render = rollout.desired_deployments(desired.values(), 'owners')
        self.assertEqual(tuple(owner_render), rollout.OWNER_NAMES)
        gateway_render = rollout.desired_deployments(desired.values(), 'gateway')
        self.assertEqual(tuple(gateway_render), (*rollout.OWNER_NAMES, rollout.GATEWAY))
        # Возобновление после apply старых шагов получает только свежий состав, без прежней квитанции.
        with patch.object(rollout, 'broker_ready', return_value=True) as ready:
            rollout.wait_cohort(state, gateway_render, timeout=1)
        ready.assert_called_once_with('synthetic', 'secret-broker-new-one')

    def test_healthy_deployment_counters_do_not_hide_wrong_or_terminating_pods(self):
        for fail in ('extra-old', 'terminating', 'wrong-image', 'wrong-uid', 'wrong-executable', 'unready'):
            with self.subTest(fail=fail):
                desired, deployments, replica_sets, pods = fixture(rollout.OWNER_NAMES)
                old = pods[0]
                if fail == 'extra-old':
                    extra = copy.deepcopy(old)
                    extra['metadata'].update(name='control-plane-old-two', uid=str(uuid.UUID(int=500)), deletionTimestamp='soon')
                    pods.append(extra)
                if fail == 'terminating':
                    old['metadata']['deletionTimestamp'] = 'soon'
                if fail == 'wrong-image':
                    old['status']['containerStatuses'][0]['imageID'] = 'sha256:' + 'b' * 64
                if fail == 'wrong-uid':
                    old['metadata']['ownerReferences'][0]['uid'] = str(uuid.UUID(int=500))
                if fail == 'wrong-executable':
                    old['spec']['containers'][0]['command'] = ['fixture-extra']
                if fail == 'unready':
                    old['status']['conditions'][0]['status'] = 'False'
                with self.assertRaises(Rejected):
                    rollout.read_cohort(State(deployments, replica_sets, pods), desired)

    def test_terminal_pods_allow_zero_old_replicas_only(self):
        desired, deployments, replica_sets, pods = fixture(rollout.OWNER_NAMES)
        old_set = copy.deepcopy(replica_sets[0])
        old_set['metadata'].update(name='control-plane-old', uid=str(uuid.UUID(int=500)))
        old_set['metadata'].pop('labels')
        old_set['spec']['replicas'] = 0
        old_set['status'] = {'replicas': 0}
        replica_sets.append(old_set)
        terminal = copy.deepcopy(pods[0])
        terminal['metadata'].update(name='control-plane-old-one', uid=str(uuid.UUID(int=501)))
        terminal['metadata'].pop('labels')
        terminal['metadata']['ownerReferences'][0].update(name='control-plane-old', uid=str(uuid.UUID(int=500)))
        terminal['status']['phase'] = 'Failed'
        terminal['status']['containerStatuses'][0] = {'name': 'control-plane', 'state': {'terminated': {'exitCode': 1}}}
        pods.append(terminal)
        state = State(deployments, replica_sets, pods)
        rollout.read_cohort(state, desired)
        old_set['spec']['replicas'] = 1
        with self.assertRaises(Rejected):
            rollout.read_cohort(state, desired)
        old_set['spec']['replicas'] = 0
        terminal['status']['containerStatuses'][0]['state'] = {'running': {}}
        with self.assertRaises(Rejected):
            rollout.read_cohort(state, desired)

    def test_rejects_replaced_pod_after_successful_broker_readiness(self):
        desired, deployments, replica_sets, pods = fixture(rollout.OWNER_NAMES)
        def healthy_broker_replaced(_context, _pod):
            pods[1]['metadata']['uid'] = str(uuid.UUID(int=500))
            return True
        with patch.object(rollout, 'broker_ready', side_effect=healthy_broker_replaced), \
             patch.object(rollout.time, 'monotonic', side_effect=[0, 0, 1]), \
             patch.object(rollout.time, 'sleep'), self.assertRaises(Rejected):
            rollout.wait_cohort(State(deployments, replica_sets, pods), desired, timeout=1)


if __name__ == '__main__':
    unittest.main()
