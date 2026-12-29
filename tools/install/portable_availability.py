"""Проверка и подготовка поэтапного выпуска действующей установки без изменения шаблонов Pod."""

from dataclasses import dataclass
import json
import subprocess
import time

import portable_wizard as wizard
import provider_catalog_rollout as rollout
from provider_catalog_online import MIN_READY, require_rolling

COMPONENTS = ('control-api-gateway', 'control-plane', 'secret-broker', 'egress-gateway', 'staff-control-center')
ACTIONS = {'availability-plan': 'Проверить службы', 'availability-apply': 'Применить изменения'}


@dataclass(frozen=True)
class Review:
    digest: str
    summary: str
    changes: bool


def describe(resource, name):
    """Фиксирует только идентичность, отпечатки и показатели доступности. Настройки контейнеров не копируются в журнал."""
    meta, spec, status = resource['metadata'], resource['spec'], resource['status']
    replicas = spec['replicas']
    wizard.require(
        resource['kind'] == 'Deployment'
        and resource['apiVersion'] == 'apps/v1'
        and meta['namespace'] == rollout.NAMESPACE
        and meta['name'] == name
        and rollout.valid_uid(meta['uid'])
        and not meta.get('deletionTimestamp')
        and spec['selector']['matchLabels']['app.kubernetes.io/name'] == name
        and meta['generation'] == status.get('observedGeneration')
        and all(
            status.get(key) == replicas
            for key in ('readyReplicas', 'updatedReplicas', 'availableReplicas', 'replicas')
        )
        and not status.get('terminatingReplicas'),
        'AVAILABILITY_NOT_READY',
    )
    current = spec.get('minReadySeconds', 0)
    desired = max(current, MIN_READY)
    expected = resource | {'spec': spec | {'minReadySeconds': desired}}
    require_rolling(expected)
    wizard.require(spec.get('progressDeadlineSeconds', 600) > desired, 'AVAILABILITY_DEADLINE')
    return dict(
        name=name,
        uid=meta['uid'],
        generation=meta['generation'],
        replicas=replicas,
        before=current,
        after=desired,
        original=rollout.seal(resource),
        expected=rollout.seal(expected),
    )


def snapshot(state, binding):
    installation = rollout.read(state, 'configmap/kodex-installation-profile')
    meta = installation['metadata']
    wizard.require(
        meta['name'] == 'kodex-installation-profile'
        and meta['namespace'] == rollout.NAMESPACE
        and rollout.valid_uid(meta['uid'])
        and not meta.get('deletionTimestamp'),
        'AVAILABILITY_TARGET_CHANGED',
    )
    return dict(
        context=state.context,
        connection=binding,
        target=rollout.target(state),
        installation=meta['uid'],
        profile=rollout.seal(installation),
        services=[describe(rollout.read(state, 'deployment.apps/' + name), name) for name in COMPONENTS],
    )


def preview(plan):
    sha = wizard.checksum(json.dumps(plan, sort_keys=True).encode())
    lines = [f'Контекст · {plan["context"]}   Установка · {plan["installation"]}']
    changes = False
    for item in plan['services']:
        seconds = str(item['before'])
        if item['before'] != item['after']:
            seconds += f' → {item["after"]}'
            changes = True
        lines.append(f'{item["name"]} · готово реплик {item["replicas"]} · ожидание {seconds} с')
    return Review(sha, '\n'.join(lines), changes)


def matches_intermediate(plan, current, remaining):
    """Подтверждённые службы должны быть в новом поколении, остальные — в исходном."""
    expected = plan | {'services': [
        item | {'expected': item['original'], 'after': item['before']} if item['name'] in remaining else item
        for item in plan['services']
    ]}
    return verified(expected, current)


def observed_ready(observed, service):
    """Новая длительность готовности может вступить в силу раньше обновления счётчика доступных Pod."""
    meta, status = observed['metadata'], observed.get('status', {})
    wizard.require(
        meta['uid'] == service['uid'] and not meta.get('deletionTimestamp')
        and meta['generation'] == service['generation'] + 1 and rollout.seal(observed) == service['expected'],
        'AVAILABILITY_UNCONFIRMED',
    )
    if status.get('observedGeneration') != meta['generation']:
        return False
    count = service['replicas']
    wizard.require(all(status.get(key) == count for key in ('readyReplicas', 'updatedReplicas', 'replicas'))
                   and not status.get('terminatingReplicas'), 'AVAILABILITY_NOT_READY')
    available = status.get('availableReplicas', 0)
    wizard.require(type(available) is int and 0 <= available <= count, 'AVAILABILITY_UNCONFIRMED')
    if available < count:
        return False
    describe(observed, service['name'])
    return True


def apply(state, plan, directory, review, *, progress=None):
    """После потери ответа читает состояние. Повтор возможен только из нового предпросмотра."""
    wizard.require(review == preview(plan) and review.changes, 'AVAILABILITY_TARGET_CHANGED')
    path = directory / ('availability-' + review.digest + '-' + str(time.time_ns()) + '.json')
    receipt = dict(plan=plan, observed=[], started=int(time.time()))
    wizard.write_json(path, receipt)
    for service in plan['services']:
        if service['before'] == service['after']:
            continue
        name = service['name']
        resource = 'deployment.apps/' + name
        current = rollout.read(state, resource)
        wizard.require(
            describe(current, name) == service and rollout.target(state) == plan['target'],
            'AVAILABILITY_TARGET_CHANGED',
        )
        patch = [
            dict(op='test', path='/metadata/' + key, value=current['metadata'][key])
            for key in ('uid', 'resourceVersion', 'generation')
        ]
        patch.append(dict(op='add', path='/spec/minReadySeconds', value=service['after']))
        command = [
            '-n',
            rollout.NAMESPACE,
            'patch',
            resource,
            '--type=json',
            '--patch',
            json.dumps(patch),
            '-o',
            'json',
        ]
        candidate = rollout.exact_json(state.call([*command, '--dry-run=server']))
        wizard.require(
            rollout.seal(candidate) == service['expected'] and candidate['metadata']['uid'] == service['uid'],
            'AVAILABILITY_TARGET_CHANGED',
        )
        if progress:
            progress(name, False)
        receipt['intent'] = name
        wizard.write_json(path, receipt, replace=True)
        try:
            state.call(command)
        except (rollout.Rejected, OSError, subprocess.SubprocessError):
            pass
        for attempt in range(MIN_READY + 6):
            if observed_ready(rollout.read(state, resource), service):
                break
            if attempt == MIN_READY + 5:
                raise wizard.Rejected('AVAILABILITY_UNCONFIRMED')
            time.sleep(1)
        if progress:
            progress(name, True)
        receipt['observed'].append(name)
        receipt['intent'] = None
        wizard.write_json(path, receipt, replace=True)


def verified(plan, actual):
    """Проверяет ровно одно новое поколение для каждого изменения, без смены других параметров."""
    return (
        all(plan[k] == actual[k] for k in plan if k != 'services')
        and len(plan['services']) == len(actual['services'])
        and all(
            a['uid'] == b['uid'] and a['name'] == b['name'] and a['expected'] == b['original']
            and b['generation'] == a['generation'] + int(a['before'] != a['after'])
            for a, b in zip(plan['services'], actual['services'], strict=True)
        )
    )


def execute(action, fields, review):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    config = dict(context=fields['context'], kubeconfig=fields['kubeconfig'])
    wizard.require(wizard.CONTEXT_NAME.fullmatch(config['context']), 'INVALID_KUBERNETES_CONTEXT')
    with wizard.lock_directory(base), wizard.sealed_connection(config) as (pinned, binding):
        state = rollout.State(config['context'], pinned['kubeconfig'])
        plan = snapshot(state, binding)
        if action == 'availability-apply':
            remaining = {item['name'] for item in plan['services'] if item['before'] != item['after']}

            def progress(name, observed):
                if observed:
                    remaining.remove(name)
                else:
                    wizard.require(matches_intermediate(plan, snapshot(state, binding), remaining),
                                   'AVAILABILITY_TARGET_CHANGED')

            apply(state, plan, base, review, progress=progress)
            actual = snapshot(state, binding)
            wizard.require(verified(plan, actual), 'AVAILABILITY_UNCONFIRMED')
            plan = actual
        return preview(plan)
