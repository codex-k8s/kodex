"""Проверяет полный состав Pod перед открытием платной пробы модели."""
import argparse
import json
from pathlib import Path
import re
import signal
import subprocess
import tempfile
import time
import urllib.request
import uuid

import yaml
from assistant_readback import NoRedirect
from deployment_profile import Rejected, require
from portable_state import State, normalized_pod, verify_resource, verify_workload_ready


NAMESPACE = 'kodex-system'
OWNER_NAMES = ('control-plane', 'secret-broker')
GATEWAY = 'control-api-gateway'
LABEL = 'app.kubernetes.io/name'
STATUS_FIELDS = {'containers': 'containerStatuses', 'initContainers': 'initContainerStatuses'}
NOT_READY = 'PROVIDER_PROBE_WORKLOAD_NOT_READY'
POD_DNS = r'[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?'


def desired_deployments(resources, stage):
    """Выбирает единственные exact Deployment из уже проверенного installer render."""
    names = OWNER_NAMES if stage == 'owners' else (*OWNER_NAMES, GATEWAY)
    desired = {}
    for resource in resources:
        if not resource or resource.get('kind') != 'Deployment':
            continue
        metadata = resource['metadata']
        name = metadata['name']
        if metadata.get('namespace') == NAMESPACE and name in names:
            require(name not in desired and resource['apiVersion'] == 'apps/v1' and
                    resource['spec']['selector']['matchLabels'][LABEL] == name,
                    'PROVIDER_PROBE_ROLLOUT_RENDER_REJECTED')
            desired[name] = resource
    require(set(desired) == set(names), 'PROVIDER_PROBE_ROLLOUT_RENDER_REJECTED')
    return desired


def valid_uid(value):
    """Проверяет каноническую identity объекта перед сравнением owner reference."""
    return isinstance(value, str) and str(uuid.UUID(value)) == value


def controller(value, kind):
    """Связывает Pod/ReplicaSet с ровно одним Kubernetes controller-владельцем."""
    owners = [item for item in value['metadata'].get('ownerReferences', []) if item.get('controller') is True]
    require(len(owners) == 1 and owners[0].get('apiVersion') == 'apps/v1' and owners[0].get('kind') == kind and
            valid_uid(owners[0].get('uid')), NOT_READY)
    return owners[0]['name'], owners[0]['uid']


def metadata(value):
    """Отклоняет terminating, подменённый namespace и пустую identity ресурса."""
    result = value['metadata']
    require(result.get('namespace') == NAMESPACE and not result.get('deletionTimestamp') and
            valid_uid(result.get('uid')) and re.fullmatch(POD_DNS, result['name']) and
            isinstance(result.get('resourceVersion'), str) and bool(result['resourceVersion']), NOT_READY)
    return result


def pod_current(pod, template):
    """Сверяет точный executable Pod, нормализуя только допускаемые server defaults."""
    spec = dict(pod['spec'])
    spec.pop('nodeName', None)
    if 'priority' not in template and spec.get('priority') == 0:
        spec.pop('priority')
    tolerations = spec.get('tolerations', [])
    wanted_tolerations = template.get('tolerations', [])
    defaults = [dict(key=key, operator='Exists', effect='NoExecute', tolerationSeconds=300)
                for key in ('node.kubernetes.io/not-ready', 'node.kubernetes.io/unreachable')]
    if tolerations == wanted_tolerations + [item for item in defaults if item not in wanted_tolerations]:
        if 'tolerations' in template:
            spec['tolerations'] = wanted_tolerations
        else:
            spec.pop('tolerations', None)
    status = pod.get('status', {})
    require(status.get('phase') == 'Running' and any(item.get('type') == 'Ready' and item.get('status') == 'True'
            for item in status.get('conditions', [])) and normalized_pod(template, spec) == template and
            not spec.get('ephemeralContainers') and not status.get('ephemeralContainerStatuses'), NOT_READY)
    for field, status_field in STATUS_FIELDS.items():
        expected = template.get(field, [])
        observed = {item['name']: item for item in status.get(status_field, [])}
        require(len(expected) == len(observed) == len(status.get(status_field, [])), NOT_READY)
        for container in expected:
            item = observed.get(container['name'], {})
            digest = container['image'].rsplit('@', maxsplit=1)[-1]
            image_id = item.get('imageID', '')
            ready = item.get('ready') is True if field == 'containers' or container.get('restartPolicy') == 'Always' else (
                item.get('state', {}).get('terminated', {}).get('exitCode') == 0)
            require(re.fullmatch(r'sha256:[a-f0-9]{64}', digest) and
                    (image_id in (digest, 'containerd://' + digest) or image_id.endswith('@' + digest)) and ready, NOT_READY)


def pod_stopped(pod):
    """Исторический Pod исключается только при терминальной фазе без запущенных контейнеров."""
    status = pod.get('status', {})
    return status.get('phase') in ('Failed', 'Succeeded') and not any(
        item.get('state', {}).get('running') is not None
        for field in (*STATUS_FIELDS.values(), 'ephemeralContainerStatuses') for item in status.get(field, []))


def read_cohort(state, desired):
    """Читает все журналы lineage для exact workloads, включая завершаемые Pod прежней версии."""
    def read(resources):
        return json.loads(state.call(['-n', NAMESPACE, 'get', resources, '-o', 'json']))

    replicasets = read('replicasets.apps')['items']
    pods = read('pods')['items']
    result = {}
    for name, target in desired.items():
        deploy = read('deployment.apps/' + name)
        deploy_meta = metadata(deploy)
        verify_resource(target, deploy)
        verify_workload_ready(deploy)
        expected = deploy['spec'].get('replicas', 1)
        owned = [rs for rs in replicasets if any(owner.get('controller') is True and owner.get('uid') == deploy_meta['uid']
                 for owner in rs['metadata'].get('ownerReferences', []))]
        sets = {(rs['metadata']['name'], rs['metadata']['uid']): rs for rs in owned}
        require(len(sets) == len(owned), NOT_READY)
        owned_uids = {uid for _, uid in sets}
        current_pods = [pod for pod in pods if not pod_stopped(pod) and (
            pod['metadata'].get('labels', {}).get(LABEL) == name or
            any(owner.get('controller') is True and owner.get('uid') in owned_uids
                for owner in pod['metadata'].get('ownerReferences', [])))]
        require(expected > 0 and len(current_pods) == expected, NOT_READY)
        marks = set()
        running = {}
        for pod in current_pods:
            pod_meta = metadata(pod)
            rs_key = controller(pod, 'ReplicaSet')
            rs = sets.get(rs_key)
            require(rs is not None, NOT_READY)
            rs_meta = metadata(rs)
            require(controller(rs, 'Deployment') == (name, deploy_meta['uid']) and
                    rs['spec'].get('replicas') == expected, NOT_READY)
            marks.add(rs_key)
            pod_current(pod, deploy['spec']['template']['spec'])
            require(pod_meta['name'] not in running, NOT_READY)
            running[pod_meta['name']] = (pod_meta['uid'], pod_meta['resourceVersion'])
        require(len({identity[0] for identity in running.values()}) == expected and len(marks) == 1, NOT_READY)
        for rs_key, rs in sets.items():
            if rs_key not in marks:
                require(controller(rs, 'Deployment') == (name, deploy_meta['uid']) and
                        rs['spec'].get('replicas') == rs.get('status', {}).get('replicas', 0) == 0, NOT_READY)
        rs_versions = {rs_key: rs['metadata']['resourceVersion'] for rs_key, rs in sets.items()}
        result[name] = (deploy_meta['uid'], deploy_meta['resourceVersion'], rs_versions, running)
    return result


def broker_ready(context, pod):
    """Читает существующий /readyz через точный Pod loopback port-forward без изменения Policy."""
    return technical_pod_readback(State(context), pod, '/readyz', lambda response: response.status == 204)


def technical_pod_readback(state, pod, path, verify):
    """Ограничивает технический HTTP точным Pod и loopback без перенаправлений."""
    require(re.fullmatch(POD_DNS, pod) and path in ('/readyz', '/policy'), NOT_READY)
    selected = [] if state.kubeconfig is None else ['--kubeconfig', str(state.kubeconfig)]
    command = ['kubectl', *selected, '--context', state.context, '--request-timeout=10s', '-n', NAMESPACE,
               'port-forward', 'pod/' + pod, ':9090', '--address', '127.0.0.1']
    with tempfile.TemporaryFile() as output:
        child = subprocess.Popen(command, stdout=output, stderr=subprocess.STDOUT)
        try:
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                if child.poll() is not None or output.seek(0, 2) > 8192:
                    return False
                output.seek(0)
                found = re.search(rb'(?m)^Forwarding from 127\.0\.0\.1:([0-9]{1,5}) -> 9090\r?$', output.read(8193))
                if found is not None:
                    port = int(found[1])
                    require(1 <= port <= 65535, NOT_READY)
                    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
                    with opener.open(f'http://127.0.0.1:{port}{path}', timeout=5) as response:
                        return verify(response) and child.poll() is None
                time.sleep(.1)
            return False
        finally:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait(timeout=3)


def wait_cohort(state, desired, timeout=600):
    """Требует полный повторный readback того же cohort после проверки Secret Broker."""
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            cohort = read_cohort(state, desired)
            if (not all(broker_ready(state.context, pod) for pod in cohort['secret-broker'][3]) or
                    read_cohort(state, desired) != cohort):
                raise Rejected(NOT_READY)
        except (Rejected, KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError):
            time.sleep(2)
            continue
        return
    raise Rejected(NOT_READY)


def main():
    """Выдаёт только фиксированную диагностику, без Pod spec и содержимого ответов."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('stage', choices=('owners', 'gateway'))
    parser.add_argument('--context', required=True)
    parser.add_argument('--render', required=True)
    arguments = parser.parse_args()

    def interrupted(_signal, _frame):
        raise KeyboardInterrupt()

    signal.signal(signal.SIGTERM, interrupted)
    try:
        with Path(arguments.render).open() as manifest:
            desired = desired_deployments(yaml.safe_load_all(manifest), arguments.stage)
        wait_cohort(State(arguments.context), desired)
    except (Rejected, KeyError, TypeError, ValueError, OSError, yaml.YAMLError, KeyboardInterrupt):
        raise SystemExit('Provider model probe rollout is not ready') from None


if __name__ == '__main__':
    main()
