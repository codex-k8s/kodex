#!/usr/bin/env python3
"""Guarded maintenance-переход runtime profile без replay bootstrap и изменения image policy."""
import argparse
import copy
import contextlib
from datetime import datetime
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import select
import stat
import subprocess
import tempfile
import threading
import time

import yaml
import bootstrap_completion
from deployment_profile import require, Rejected
from portable_state import State, key, seal, verify_resource_set, verify_resource, verify_schemas
import provider_sandbox_profile as profile

# SHARE блокирует новые claims/запуски до завершения controller rollout.
# Advisory lock сериализует maintenance в разных локальных state directories.
FENCE_SQL = """BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
SET LOCAL idle_in_transaction_session_timeout='30s';
SELECT pg_try_advisory_xact_lock(7410616832235727);
LOCK TABLE control_plane.runs, control_plane.run_nodes, control_plane.runtime_leases IN SHARE MODE NOWAIT;
SELECT json_build_object('pid',pg_backend_pid(),
 'leases',(SELECT count(*) FROM control_plane.runtime_leases WHERE state NOT IN ('COMPLETED','CANCELLED','EXPIRED')),
 'runs',(SELECT count(*) FROM control_plane.runs WHERE state IN ('QUEUED','RUNNING','CANCELLING')),
 'nodes',(SELECT count(*) FROM control_plane.run_nodes WHERE state='RUNNING'));
"""

RECONCILE_FENCE_SQL = FENCE_SQL.replace(
    'control_plane.runtime_leases IN SHARE MODE',
    'control_plane.runtime_leases, control_plane.session_workspace_volume_attempts IN SHARE MODE').replace(
    "'nodes',(SELECT count(*) FROM control_plane.run_nodes WHERE state='RUNNING')",
    "'nodes',(SELECT count(*) FROM control_plane.run_nodes WHERE state='RUNNING'),"
    "'volume_grants',(SELECT count(*) FROM control_plane.session_workspace_volume_attempts WHERE grant_state IS DISTINCT FROM 'CLOSED')")

LEASE_REF = re.compile(r'lea_[A-Za-z0-9_-]{24}')


def retained_lease_sql(refs):
    """Читает только терминальность названных аренд и отсутствие открытых volume grants."""
    require(0 < len(refs) <= 128 and len(set(refs)) == len(refs) and
            all(LEASE_REF.fullmatch(ref) for ref in refs), 'EXACT_RETAINED_LEASES_REQUIRED')
    # Закрытый алфавит lease refs проверен перед сборкой фиксированного запроса.
    literals = ','.join("'" + ref + "'" for ref in refs)
    return f"""SELECT json_build_object(
 'leases',ARRAY(SELECT l.ref FROM control_plane.runtime_leases l
   JOIN control_plane.runs r ON r.id=l.run_id
   JOIN control_plane.run_nodes n ON n.id=l.node_id AND n.run_id=r.id
   WHERE l.ref IN ({literals}) AND l.state IN ('COMPLETED','CANCELLED','EXPIRED')
     AND r.state IN ('SUCCEEDED','FAILED','CANCELLED')
     AND n.state IN ('SUCCEEDED','FAILED','CANCELLED','SKIPPED') ORDER BY l.ref COLLATE "C"),
 'volume_grants',(SELECT count(*) FROM control_plane.session_workspace_volume_attempts
   WHERE grant_state IS DISTINCT FROM 'CLOSED'));
"""


def require_closed_retained_leases(refs, line):
    result = json.loads(line)
    require(result == {'leases': sorted(refs), 'volume_grants': 0} and
            type(result['volume_grants']) is int, 'RETAINED_RUNTIME_OWNER_STATE_REQUIRED')


PREPARATION_BATCH = 8


def preparation_sql(entries):
    """Только проверенные SHA-256 входят в запрос к владельцу. Порядок и кратность существенны."""
    require(0 < len(entries) <= PREPARATION_BATCH and all(re.fullmatch('[a-f0-9]{64}', d) for d in entries),
            'EXACT_PREPARATION_DIGESTS_REQUIRED')
    digests = ','.join("'" + d + "'" for d in entries)
    return f"""SELECT COALESCE(json_agg(json_build_array(
 work->>'input_digest', observed->>'pod_uid', observed->>'node_name', observed->>'node_uid',
 'runtime-image-preparation-' || left(encode(sha256(convert_to(ref,'UTF8')),'hex'),16) || '-' || attempt,
 work->>'deadline_unix',
 encode(sha256(convert_to(work#>>'{{role_image,reference}}','UTF8')),'hex'),
 encode(sha256(convert_to(work#>>'{{relay_image,reference}}','UTF8')),'hex'))
 ORDER BY (work->>'input_digest') COLLATE "C"),'[]')
 FROM control_plane.runtime_image_preparations
 WHERE work->>'input_digest' IN ({digests}) AND state='HANDOFF'
   AND workload_instance='' AND fence_sha256='' AND claim_expires_at IS NULL
   AND work->>'task_ref'=ref AND observed->>'task_ref'=ref
   AND work->'task_attempt'=to_jsonb(attempt) AND observed->'task_attempt'=to_jsonb(attempt)
   AND observed->'input_digest'=work->'input_digest' AND NOT observed ? 'failure'
   AND observed->'role_image'=work->'role_image' AND observed->'relay_image'=work->'relay_image'
   AND split_part(work#>>'{{role_image,reference}}','@',2)=work#>>'{{role_image,digest}}'
   AND split_part(work#>>'{{relay_image,reference}}','@',2)=work#>>'{{relay_image,digest}}'
   AND (observed->>'observed_at_unix')::bigint BETWEEN 1 AND (work->>'deadline_unix')::bigint
   AND NOT EXISTS (SELECT FROM control_plane.runtime_image_preparations WHERE state='OPEN');
"""


def verify_preparations(entries, line):
    require(json.loads(line) == [[d, *entries[d]] for d in sorted(entries)], 'PREPARATION_HANDOFF_REQUIRED')


def completed_preparation(pod, nodes):
    """Проверяет завершение отдельной служебной подготовки без токена и рабочих томов."""
    meta, spec, status = pod['metadata'], pod['spec'], pod['status']
    labels, annotations = meta['labels'], meta['annotations']
    digest = annotations['runtime.kodex.dev/image-preparation-input-digest']
    deadline = annotations['runtime.kodex.dev/image-preparation-until']
    node = spec['nodeName']
    conditions = {c['type']: c['status'] for c in status['conditions']}
    error = 'EXACT_COMPLETED_PREPARATION_REQUIRED'
    require(meta['namespace'] == 'kodex-runtime' and bootstrap_completion.uuid_value(meta['uid']) and
            re.fullmatch('runtime-image-preparation-[a-f0-9]{16}-[1-3]', meta['name']) and
            labels.get('runtime.kodex.dev/managed') == 'true' and labels.get('app.kubernetes.io/part-of') == 'kodex' and
            labels.get('app.kubernetes.io/component') == 'image-preparation' and
            re.fullmatch('[a-f0-9]{64}', digest) and re.fullmatch('[1-9][0-9]{0,18}', deadline) and
            node and bootstrap_completion.uuid_value(nodes.get(node)) and
            status['phase'] == 'Succeeded' and not status.get('reason') and
            len(conditions) == len(status['conditions']) and set(conditions.values()) <= {'True', 'False'} and
            conditions.get('PodReadyToStartContainers') == conditions.get('Ready') == conditions.get('ContainersReady') == 'False' and
            spec['restartPolicy'] == 'Never' and spec['serviceAccountName'] == 'agent-runner' and
            spec['automountServiceAccountToken'] is False and spec['enableServiceLinks'] is False and
            not any(spec.get(k) for k in ('initContainers','ephemeralContainers','hostNetwork','hostIPC','hostPID')) and
            not status.get('initContainerStatuses') and not status.get('ephemeralContainerStatuses'), error)
    names = [c['name'] for c in spec['containers']]
    results = status['containerStatuses']
    require(names in (['prepare-role'], ['prepare-role','prepare-relay']) and
            len(results) == len(spec['volumes']) == len(names) and {c['name'] for c in results} == set(names), error)
    images = []
    for app, volume in zip(spec['containers'], spec['volumes']):
        scratch = app['name'] + '-scratch'
        result = next(c for c in results if c['name'] == app['name'])
        done = result['state'].get('terminated', {})
        image = app['image']
        require(volume == {'name':scratch,'emptyDir':{'medium':'Memory','sizeLimit':'8Mi'}} and
                app['volumeMounts'] == [{'name':scratch,'mountPath':'/workspace'}] and
                app['args'] == ['runtime-prepare-workspace'] and
                not any(app.get(k) for k in ('command','env','envFrom','volumeDevices','lifecycle')) and
                re.fullmatch(r'[^@\s]+@sha256:[a-f0-9]{64}',image) and result['imageID'] == image and
                result['ready'] is False and result['started'] is False and type(result['restartCount']) is int and result['restartCount'] == 0 and
                set(result['state']) == {'terminated'} and done.get('reason') == 'Completed' and
                type(done.get('exitCode')) is int and done['exitCode'] == 0 and done.get('finishedAt') and
                done.get('containerID') and done['containerID'] == result['containerID'], error)
        images.append(hashlib.sha256(image.encode()).hexdigest())
    return digest, [meta['uid'], node, nodes[node], meta['name'], deadline, images[0], images[-1]]


def check_retained_inventory(observed, known):
    """Из записанной истории могут исчезнуть Pod, у которых Kubernetes завершил удаление."""
    require(all(known.get(ref) == evidence for ref,evidence in observed.items()), 'RETAINED_RUNTIME_INVENTORY_DRIFT')


class Fence:
    """Ограниченная SQL-сессия выполняет только фиксированные lock/read/rollback statements."""
    HEARTBEAT_SECONDS = 2
    MAX_LIFETIME_SECONDS = 240

    def __init__(self, command, reconcile=False):
        self.command = command
        self.reconcile = reconcile
        self.process = None
        self.buffer = b''
        self.pid = None
        self.io_lock = threading.RLock()
        self.stop = threading.Event()
        self.worker = None
        self.lost = False
        self.deadline = None

    def line(self):
        deadline = time.monotonic()+10
        while b'\n' not in self.buffer:
            require(self.process.poll() is None, 'PROVIDER_PROFILE_FENCE_LOST')
            remaining = deadline-time.monotonic()
            require(remaining > 0 and select.select([self.process.stdout], [], [], remaining)[0], 'PROVIDER_PROFILE_FENCE_TIMEOUT')
            chunk = os.read(self.process.stdout.fileno(), 4096)
            require(chunk and len(self.buffer)+len(chunk) <= 8192, 'PROVIDER_PROFILE_FENCE_RESPONSE_REJECTED')
            self.buffer += chunk
        line, self.buffer = self.buffer.split(b'\n', 1)
        return line

    def send(self, sql):
        require(self.process.poll() is None, 'PROVIDER_PROFILE_FENCE_LOST')
        try:
            self.process.stdin.write(sql.encode()); self.process.stdin.flush()
        except (BrokenPipeError, OSError):
            raise Rejected('PROVIDER_PROFILE_FENCE_LOST') from None

    def acquire(self):
        """Проверяет эксклюзивность обслуживания до старта наблюдения за соединением."""
        self.send(RECONCILE_FENCE_SQL if self.reconcile else FENCE_SQL)
        require(self.line() == b't', 'PROVIDER_PROFILE_MAINTENANCE_BUSY')
        state = json.loads(self.line())
        counts = ('leases','runs','nodes','volume_grants') if self.reconcile else ('leases','runs','nodes')
        require(set(state) == {'pid',*counts} and type(state['pid']) is int and state['pid'] > 0 and
                all(type(state[k]) is int and state[k] == 0 for k in counts), 'ACTIVE_RUNTIME_REJECTED')
        self.pid = state['pid']

    def __enter__(self):
        self.error = tempfile.TemporaryFile()
        self.process = subprocess.Popen(self.command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=self.error)
        try:
            self.acquire()
            self.deadline = time.monotonic()+self.MAX_LIFETIME_SECONDS
            self.worker = threading.Thread(target=self.keepalive, name='provider-profile-fence', daemon=True)
            self.worker.start()
            return self
        except BaseException:
            self.__exit__(None, None, None)
            raise

    def ping(self):
        with self.io_lock:
            require(not self.lost and time.monotonic() < self.deadline, 'PROVIDER_PROFILE_FENCE_LOST')
            self.send("SELECT pg_backend_pid();\n")
            require(self.line() == str(self.pid).encode(), 'PROVIDER_PROFILE_FENCE_LOST')

    def before_write(self):
        # HTTP CAS имеет предел20s; новую запись не начинаем у границы общего budget.
        require(self.deadline-time.monotonic() >= 25, 'PROVIDER_PROFILE_FENCE_BUDGET_EXHAUSTED')
        self.ping()

    def verify_retained_leases(self, refs):
        with self.io_lock:
            self.ping()
            self.send(retained_lease_sql(refs))
            require_closed_retained_leases(refs, self.line())

    def verify_preparations(self, entries):
        with self.io_lock:
            self.ping()
            self.send("LOCK TABLE control_plane.runtime_image_preparations IN SHARE MODE NOWAIT;\n" +
                      preparation_sql(entries))
            verify_preparations(entries, self.line())

    def keepalive(self):
        while not self.stop.wait(self.HEARTBEAT_SECONDS):
            try:self.ping()
            except Exception:
                self.lost = True
                self.stop.set()
                return

    def __exit__(self, *_):
        self.stop.set()
        if self.worker is not None:self.worker.join(timeout=11)
        if self.process is not None:
            try:
                if self.process.poll() is None:
                    self.send('ROLLBACK;\n\\q\n')
                    self.process.stdin.close()
                    self.process.wait(timeout=10)
            except (OSError, Rejected, subprocess.TimeoutExpired):
                if self.process.poll() is None:
                    with contextlib.suppress(ProcessLookupError):self.process.terminate()
                try:self.process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    with contextlib.suppress(ProcessLookupError):self.process.kill()
                    self.process.wait(timeout=5)
            if self.process.stdout:self.process.stdout.close()
            if self.process.stdin and not self.process.stdin.closed:self.process.stdin.close()
        self.error.close()


@contextlib.contextmanager
def guarded_writes(state, fence):
    """Каждый новый API write сверяет живую maintenance-сессию непосредственно перед отправкой."""
    original=state.call
    def call(arguments, value=None):
        if '--dry-run=server' not in arguments and any(v in ('create','patch','apply','replace','delete') for v in arguments):
            fence.before_write()
        return original(arguments, value)
    state.call=call
    try:yield
    finally:state.call=original


def private_json(path, value):
    if path.exists() or path.is_symlink():
        info=path.lstat()
        require(stat.S_ISREG(info.st_mode) and info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o600 and info.st_nlink == 1, 'PRIVATE_STATE_FILE_REQUIRED')
    fd, temporary = tempfile.mkstemp(prefix='.provider-profile-', dir=path.parent)
    try:
        with os.fdopen(fd,'w') as stream:
            json.dump(value,stream,sort_keys=True);stream.write('\n');stream.flush();os.fsync(stream.fileno())
        os.replace(temporary,path)
        descriptor=os.open(path.parent,os.O_RDONLY|os.O_DIRECTORY)
        try:os.fsync(descriptor)
        finally:os.close(descriptor)
    finally:
        if os.path.exists(temporary):os.unlink(temporary)


@contextlib.contextmanager
def state_lock(directory):
    require(not directory.is_symlink(), 'PRIVATE_STATE_DIRECTORY_REQUIRED')
    directory.mkdir(mode=0o700,parents=False,exist_ok=True)
    info=directory.stat()
    require(info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o700, 'PRIVATE_STATE_DIRECTORY_REQUIRED')
    descriptor=os.open(directory/'lock',os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600)
    try:
        info=os.fstat(descriptor)
        require(stat.S_ISREG(info.st_mode) and info.st_uid == os.geteuid() and stat.S_IMODE(info.st_mode) == 0o600 and info.st_nlink == 1,'PRIVATE_STATE_LOCK_REQUIRED')
        fcntl.flock(descriptor,fcntl.LOCK_EX|fcntl.LOCK_NB)
        yield
    finally:os.close(descriptor)


def read_render(path, sha):
    require(path.is_file() and not path.is_symlink() and re.fullmatch('[a-f0-9]{64}',sha), 'PINNED_RENDER_REQUIRED')
    raw=path.read_bytes()
    require(len(raw) <= 16 << 20 and hashlib.sha256(raw).hexdigest() == sha,'RENDER_DIGEST_MISMATCH')
    values=list(filter(None,yaml.safe_load_all(raw)))
    require(len(values) <= 10000 and len({key(r) for r in values}) == len(values),'UNIQUE_BOUNDED_RENDER_REQUIRED')
    return values


def namespace_uids(state):
    result={}
    for name in ('kube-system','kodex-system','kodex-runtime'):
        resource=json.loads(state.call(['get','namespace',name,'-o','json']))
        require(resource['metadata']['name'] == name and resource['metadata'].get('uid'),'NAMESPACE_IDENTITY_REQUIRED')
        result[name]=resource['metadata']['uid']
    return result


def stopped_runtime_history(pod):
    """Сохранённый turn исключается только после полного положительного join контейнеров."""
    metadata = pod.get('metadata', {})
    labels = metadata.get('labels', {})
    status = pod.get('status', {})
    name=metadata.get('name','')
    spec=pod.get('spec',{})
    apps = {c.get('name') for c in spec.get('containers', [])}
    required = {'role-runtime', 'provider-runtime', 'provider-credential-relay'}
    if apps == required | {'workspace-executor'}:
        annotations = metadata.get('annotations', {})
        ref = annotations.get('runtime.kodex.dev/lease-ref', '')
        if not isinstance(ref, str) or not LEASE_REF.fullmatch(ref):
            return False
        identity = hashlib.sha256(ref.encode()).hexdigest()[:16]
        profile_key = 'runtime.kodex.dev/workspace-storage-profile'
        if (labels.get(profile_key) != 'SESSION_WORKSPACE_V2' or annotations.get(profile_key) != labels[profile_key] or
                name != 'runtime-turn-'+identity or labels.get('runtime.kodex.dev/execution-hash') != identity or
                not bootstrap_completion.uuid_value(metadata.get('uid')) or spec.get('restartPolicy') != 'Never' or
                [c.get('name') for c in spec.get('initContainers', [])] != ['workspace-prepare', 'workspace-init'] or
                spec.get('ephemeralContainers') or status.get('ephemeralContainerStatuses')):
            return False
    elif apps != required:
        return False
    if (labels.get('runtime.kodex.dev/managed') != 'true' or
            labels.get('runtime.kodex.dev/mode') not in ('turn','warm-turn') or
            not re.fullmatch(r'runtime-turn-[a-f0-9]{16}', name) or
            spec.get('serviceAccountName') != 'runtime-sa-'+name.removeprefix('runtime-turn-') or
            not re.fullmatch(r'lea_[A-Za-z0-9_-]{24}',metadata.get('annotations',{}).get('runtime.kodex.dev/lease-ref','')) or
            metadata.get('namespace') != 'kodex-runtime' or not metadata.get('uid') or
            status.get('phase') not in ('Succeeded','Failed') or status.get('reason') in ('NodeLost','Unknown') or
            any(c.get('status') == 'Unknown' for c in status.get('conditions', []))):
        return False
    expected = [c.get('name') for field in ('containers','initContainers','ephemeralContainers') for c in pod.get('spec', {}).get(field, [])]
    observed = [c for field in ('containerStatuses','initContainerStatuses','ephemeralContainerStatuses') for c in status.get(field, [])]
    return (bool(expected) and all(isinstance(name,str) and name for name in expected) and len(set(expected)) == len(expected) and
            len(observed) == len(expected) and {c.get('name') for c in observed} == set(expected) and
            all(set(c.get('state', {})) == {'terminated'} and type(c['state']['terminated'].get('exitCode')) is int for c in observed))


def retained_initialization_lease(pod):
    """Распознаёт Failed Pod с завершённым префиксом init и незапущенной рабочей частью."""
    metadata = pod.get('metadata', {})
    labels = metadata.get('labels', {})
    spec, status = pod.get('spec', {}), pod.get('status', {})
    ref = metadata.get('annotations', {}).get('runtime.kodex.dev/lease-ref', '')
    if not isinstance(ref, str) or not LEASE_REF.fullmatch(ref):
        return None
    identity_hash = hashlib.sha256(ref.encode()).hexdigest()[:16]
    if (metadata.get('namespace') != 'kodex-runtime' or
            not bootstrap_completion.uuid_value(metadata.get('uid')) or
            metadata.get('name') != 'runtime-turn-'+identity_hash or
            labels.get('runtime.kodex.dev/managed') != 'true' or
            labels.get('runtime.kodex.dev/mode') not in ('turn','warm-turn') or
            labels.get('runtime.kodex.dev/execution-hash') != identity_hash or
            spec.get('serviceAccountName') != 'runtime-sa-'+identity_hash or
            spec.get('restartPolicy') != 'Never' or spec.get('ephemeralContainers') or
            status.get('phase') != 'Failed' or status.get('reason') in ('NodeLost','Unknown','Evicted','Shutdown') or
            status.get('ephemeralContainerStatuses')):
        return None
    conditions = status.get('conditions', [])
    observed = {c['type']: c['status'] for c in conditions}
    checks = {'PodScheduled':'True','Initialized':'False','PodReadyToStartContainers':'False',
              'Ready':'False','ContainersReady':'False'}
    if (len(observed) != len(conditions) or 'Unknown' in observed.values() or
            any(observed.get(name) != expected for name,expected in checks.items())):
        return None

    def never_started(container):
        return (container.get('state') == {'waiting': {'reason':'PodInitializing'}} and
                container.get('started') is False and container.get('ready') is False and
                type(container.get('restartCount')) is int and container['restartCount'] == 0 and
                not container.get('containerID') and
                container.get('lastState') == {})

    apps = [c.get('name') for c in spec.get('containers', [])]
    init = spec.get('initContainers', [])
    app_status = status.get('containerStatuses', [])
    init_status = status.get('initContainerStatuses', [])
    init_names = [c.get('name') for c in init]
    if (len(apps) != 3 or set(apps) != {'role-runtime','provider-runtime','provider-credential-relay'} or
            len(app_status) != len(apps) or {c.get('name') for c in app_status} != set(apps) or
            not all(never_started(c) for c in app_status) or not init_names or
            len(set(apps+init_names)) != len(apps)+len(init_names) or any(c.get('restartPolicy') for c in init) or
            len(init_status) != len(init_names) or {c.get('name') for c in init_status} != set(init_names)):
        return None
    by_name = {c['name']: c for c in init_status}
    waiting = False
    for name in init_names:
        container = by_name[name]
        if never_started(container):
            waiting = True
            continue
        state = container.get('state', {})
        terminated = state.get('terminated', {})
        finished = terminated.get('finishedAt','')
        if (waiting or set(state) != {'terminated'} or type(terminated.get('exitCode')) is not int or
                container.get('ready') is not False or container.get('started') is not False or
                not finished or finished.startswith('0001-') or not terminated.get('containerID') or
                container.get('containerID') != terminated['containerID']):
            return None
    if not waiting:
        return None
    if status.get('podIP') or status.get('podIPs'):
        # Удалённый sandbox может оставить прежний IP в терминальном статусе.
        # Допускается только прерванный первый init без запуска writer, когда kubelet
        # зафиксировал отсутствие sandbox после его остановки. Lease и grants
        # проверяются отдельно под fence в runtime_guard.
        if not metadata.get('deletionTimestamp') or not spec.get('nodeName') or init_names != ['workspace-prepare', 'workspace-init']:
            return None
        failed = by_name['workspace-prepare']['state'].get('terminated', {})
        if not failed.get('exitCode') or not never_started(by_name['workspace-init']):
            return None
        sandbox = next(c for c in conditions if c['type'] == 'PodReadyToStartContainers')
        try:
            if datetime.fromisoformat(sandbox.get('lastTransitionTime', '')) < datetime.fromisoformat(failed['finishedAt']):
                return None
        except (KeyError, TypeError, ValueError):
            return None
    return ref


def runtime_guard(state, previous, reconcile=False, verify_retained=None, verify_history=None):
    """Maintenance допускает только installation warm Pod; чужие/ordinary workloads не останавливаются."""
    pods=json.loads(state.call(['-n','kodex-runtime','get','pods','-o','json']))['items']
    require(isinstance(pods,list) and len(pods) <= 4096, 'BOUNDED_RUNTIME_INVENTORY_REQUIRED')
    retained = {}
    active = []
    preparations = {}
    nodes = None
    for pod in pods:
        if reconcile and pod['metadata'].get('labels', {}).get('runtime.kodex.dev/mode') == 'image-preparation':
            if nodes is None:
                rows = json.loads(state.call(['get','nodes','-o','json']))['items']
                nodes = {row['metadata']['name']: row['metadata']['uid'] for row in rows}
                require(len(nodes) == len(rows), 'EXACT_PREPARATION_NODES_REQUIRED')
            digest, evidence = completed_preparation(pod, nodes)
            require(digest not in preparations, 'DUPLICATE_PREPARATION_REJECTED')
            preparations[digest] = evidence
            continue
        if stopped_runtime_history(pod):
            if not any(c['name'] == 'workspace-executor' for c in pod['spec']['containers']):
                continue
            # Для исполнителя с томом подтверждаем также закрытие аренды и прав записи.
            ref = pod['metadata']['annotations']['runtime.kodex.dev/lease-ref'] if reconcile else None
        else:
            ref = retained_initialization_lease(pod) if reconcile else None
        if ref:
            require(ref not in retained, 'DUPLICATE_RETAINED_RUNTIME_LEASE')
            retained[ref] = pod['metadata']['uid']
        else:
            active.append(pod)
    if retained:
        require(verify_retained is not None, 'RETAINED_RUNTIME_OWNER_REQUIRED')
        verify_retained(list(retained))
    if preparations:
        require(verify_history is not None, 'PREPARATION_HANDOFF_REQUIRED')
        # Ответ PostgreSQL под блокировкой ограничен 8192 байтами, включая имена узлов.
        digests = sorted(preparations)
        for start in range(0, len(digests), PREPARATION_BATCH):
            verify_history({d: preparations[d] for d in digests[start:start+PREPARATION_BATCH]})
        retained.update(preparations)
    image=profile.source_policy(previous)['data']['nodeReadbackImage']
    if reconcile:
        projections=[r for r in previous if r['kind'] == 'ConfigMap' and r['metadata']['name'].startswith(profile.PREFIX)]
        require(len(projections) == 1, 'EXACT_PROVIDER_PROFILE_PROJECTION_REQUIRED')
        image=projections[0]['data']['nodeReadbackImage']
    require(len(active) <= 1,'ACTIVE_RUNTIME_REJECTED')
    for pod in active:
        metadata=pod['metadata'];containers=pod['spec'].get('containers',[])
        require(metadata['name'] == 'system-assistant-warm' and metadata.get('namespace') == 'kodex-runtime' and metadata.get('uid') and
                metadata.get('labels',{}).get('runtime.kodex.dev/managed') == 'true' and
                metadata.get('labels',{}).get('runtime.kodex.dev/mode') == 'warm' and pod['spec'].get('serviceAccountName') == 'agent-runner' and
                {c['name'] for c in containers} == {'role-runtime','provider-runtime','provider-credential-relay'} and
                all(c['image'] == image for c in containers),'INSTALLATION_WARM_ONLY')
    return retained


def controller_stopped(state, deployment):
    """Общий Node readback проверяет UID/lineage и каждый контейнер старого producer."""
    current=state.get(deployment)
    require(current is not None and deployment['metadata'].get('uid') and
            current['metadata']['uid'] == deployment['metadata']['uid'], 'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
    require(current is not None and current['spec']['replicas'] == 0, 'PROVIDER_PROFILE_PRODUCER_STOP_REQUIRED')
    verify_resource(deployment,current)
    # Во время остановки Pod может исчезнуть между двумя чтениями инвентаря.
    # Счётчики только откладывают проверку. Даже при нуле нужны UID и все контейнеры.
    status=current.get('status',{})
    if (status.get('observedGeneration') != current['metadata']['generation'] or
            any(status.get(name,0) != 0 for name in ('replicas','terminatingReplicas'))):
        return False
    return controller_serving_readback(state,current,'stopped')


def controller_serving_readback(state,current,mode):
    """Один общий reader подтверждает остановку либо полный serving template, включая imageID."""
    script=Path(__file__).resolve().parents[1]/'release/component-serving-readback.mjs'
    result=subprocess.run(['node',str(script),str(state.kubeconfig),state.context,current['metadata']['uid'],mode],
                          input=json.dumps({'spec':current['spec']}).encode(),capture_output=True,timeout=60)
    require(result.returncode == 0, 'PROVIDER_PROFILE_PRODUCER_JOIN_REJECTED')
    value=json.loads(result.stdout)
    require(set(value) == {'deploymentUID','mode','confirmed','activePods'} and value['deploymentUID'] == current['metadata']['uid'] and
            value['mode'] == mode and type(value['confirmed']) is bool and type(value['activePods']) is int and value['activePods'] >= 0 and
            (mode != 'stopped' or value['confirmed'] == (value['activePods'] == 0)), 'PROVIDER_PROFILE_PRODUCER_JOIN_REJECTED')
    return value['confirmed']


def desired_observed(state, resources):
    for resource in resources:
        current=state.get(resource)
        if current is None:return False
        try:verify_resource(resource,current)
        except Rejected:return False
    return True


def controller_ready(state, deployment):
    current=state.get(deployment)
    require(current is not None and deployment['metadata'].get('uid') and
            current['metadata']['uid'] == deployment['metadata']['uid'], 'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
    verify_resource(deployment,current)
    status=current.get('status',{});desired=deployment['spec'].get('replicas',1)
    if not (current['metadata']['generation'] == status.get('observedGeneration') and
            all(status.get(name,0) == desired for name in ('updatedReplicas','readyReplicas','replicas','availableReplicas'))):return False
    return controller_serving_readback(state,current,'ready')


def postgres_command(state):
    """Точный локальный PostgreSQL transport не наследует DSN, пароль или psqlrc."""
    require(state.kubeconfig is not None, 'EXACT_KUBECONFIG_REQUIRED')
    return ['kubectl','--kubeconfig',str(state.kubeconfig),'--context',state.context,'--request-timeout=15s',
        '-n','kodex-system','exec','-i','kodex-postgresql-0','-c','postgresql','--',
        'env','-i','PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin',
        'psql','-XqAt','--no-password','-h','/var/run/postgresql','-p','5432','-U','postgres','-d','control_plane','-v','ON_ERROR_STOP=1']


POSTGRES_IDENTITY_SQL = "SELECT json_build_object('system',system_identifier::text,'database',(SELECT oid::bigint FROM pg_database WHERE datname=current_database())) FROM pg_control_system();\n"


def read_owner_state(state, postgres, query):
    """Проверяет сохранённые задания до построения плана на закреплённом PostgreSQL backend."""
    statement = ("BEGIN READ ONLY;\nSET LOCAL statement_timeout='5s';\n" +
                 POSTGRES_IDENTITY_SQL + query + 'ROLLBACK;\n')
    result = subprocess.run(postgres_command(state),input=statement.encode(),capture_output=True,timeout=20)
    require(result.returncode == 0 and len(result.stdout) <= 16384, 'RETAINED_RUNTIME_OWNER_READ_FAILED')
    lines = result.stdout.splitlines()
    expected = postgres.get('backend')
    require(isinstance(expected,dict) and len(lines) == 2 and json.loads(lines[0]) == expected,
            'PROVIDER_PROFILE_POSTGRES_IDENTITY_DRIFT')
    return lines[1]


def read_retained_leases(state, postgres, refs):
    require_closed_retained_leases(refs, read_owner_state(state, postgres, retained_lease_sql(refs)))


def postgres_binding(state):
    """Plan закрепляет writer Pod/StatefulSet и неизменную identity backend до locks."""
    def pod_identity():
        pod=json.loads(state.call(['-n','kodex-system','get','pod','kodex-postgresql-0','-o','json']))
        metadata=pod.get('metadata',{});owners=[o for o in metadata.get('ownerReferences',[]) if o.get('controller') is True]
        require(pod.get('kind') == 'Pod' and metadata.get('name') == 'kodex-postgresql-0' and metadata.get('namespace') == 'kodex-system' and
                bootstrap_completion.uuid_value(metadata.get('uid')) and not metadata.get('deletionTimestamp') and
                metadata.get('labels',{}).get('app.kubernetes.io/name') == 'kodex-postgresql' and pod.get('status',{}).get('phase') == 'Running' and
                len(owners) == 1 and owners[0].get('kind') == 'StatefulSet' and owners[0].get('name') == 'kodex-postgresql' and
                bootstrap_completion.uuid_value(owners[0].get('uid')), 'PROVIDER_PROFILE_POSTGRES_OWNER_REQUIRED')
        return {'podUID':metadata['uid'],'statefulSetUID':owners[0]['uid']}
    before=pod_identity()
    command=postgres_command(state)
    result=subprocess.run(command,input=POSTGRES_IDENTITY_SQL.encode(),capture_output=True,timeout=20)
    require(result.returncode == 0 and len(result.stdout) <= 2048,'PROVIDER_PROFILE_POSTGRES_IDENTITY_REQUIRED')
    backend=json.loads(result.stdout)
    require(set(backend) == {'system','database'} and re.fullmatch(r'[1-9][0-9]{0,19}',str(backend['system'])) and
            type(backend['database']) is int and backend['database'] > 0 and pod_identity() == before,
            'PROVIDER_PROFILE_POSTGRES_IDENTITY_REQUIRED')
    return {**before,'backend':backend}


@contextlib.contextmanager
def bound_fence(state, binding, reconcile):
    """Новая lock-сессия сверяется с plan и своим фактическим backend; drift закрывает writes."""
    require(postgres_binding(state) == binding,'PROVIDER_PROFILE_POSTGRES_IDENTITY_DRIFT')
    with Fence(postgres_command(state),reconcile) as fence:
        with fence.io_lock:
            fence.send(POSTGRES_IDENTITY_SQL)
            require(json.loads(fence.line()) == binding['backend'],'PROVIDER_PROFILE_POSTGRES_IDENTITY_DRIFT')
        require(postgres_binding(state) == binding,'PROVIDER_PROFILE_POSTGRES_IDENTITY_DRIFT')
        yield fence


def execute(state, previous, desired, directory, mode, identity, completion=None, maintenance=False, resume=False, fence_factory=None, reconcile=False, joined_checker=controller_stopped, schema_heads=None, ready_checker=controller_ready):
    touched=profile.transition(previous,desired,reconcile)
    initial_controller=next(r for r in previous if key(r) == key(touched[-1]))
    require(not reconcile or type(initial_controller['spec'].get('replicas')) is int and
            1 <= initial_controller['spec']['replicas'] <= 8,'PROVIDER_PROFILE_ORIGINAL_REPLICAS_REQUIRED')
    stopped_before=copy.deepcopy(initial_controller);stopped_before['spec']['replicas']=0
    stopped_after=copy.deepcopy(touched[-1]);stopped_after['spec']['replicas']=0
    state.discover(previous+desired)
    namespaces=namespace_uids(state)
    source_current=state.get(profile.source_policy(previous))
    require(source_current is not None,'LIVE_IMAGE_POLICY_REQUIRED')
    identity={**identity,'namespace_uids':namespaces,'source_image_policy_uid':source_current['metadata']['uid'],
              **({'policy_reconciliation':True} if reconcile else {})}
    require(schema_heads is None or reconcile, 'EXPLICIT_POLICY_RECONCILIATION_REQUIRED')
    if schema_heads is not None:identity['schema_heads']=schema_heads
    if fence_factory is None:
        identity['postgres']=postgres_binding(state)
        fence_factory=lambda:bound_fence(state,identity['postgres'],reconcile)
    if reconcile:
        sources=[r for r in previous if r['kind'] == 'ConfigMap' and
                 (r['metadata']['name'] == profile.SOURCE or r['metadata']['name'].startswith(profile.SOURCE+'-'))]
        identity['source_policy_uids']={}
        for source in sources:
            profile.validate_source(source)
            actual=state.get(source);require(actual is not None,'LIVE_IMAGE_POLICY_REQUIRED');verify_resource(source,actual)
            identity['source_policy_uids'][source['metadata']['name']]=actual['metadata']['uid']
    operation=directory/'operation.json'
    prior=json.loads(bootstrap_completion.private_bytes(operation)) if operation.exists() else None
    if prior:require(prior['identity'] == identity,'PROVIDER_PROFILE_OPERATION_IDENTITY_DRIFT')
    if prior:
        for resource in touched:
            saved=prior.get('inventory',{}).get(key(resource));current=state.get(resource)
            if saved is not None:require(current is not None and current['metadata']['uid'] == saved['uid'],'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
    controller_current=state.get(touched[-1])
    require(controller_current is not None,'PROVIDER_PROFILE_PRODUCER_REQUIRED')
    controller_uid=(prior['inventory'][key(touched[-1])]['uid'] if prior else controller_current['metadata']['uid'])
    expected_controller=copy.deepcopy(touched[-1]);expected_controller['metadata']['uid']=controller_uid
    changed={key(touched[1]),key(touched[2])}
    unchanged=[r for r in previous if key(r) not in changed]
    verify_resource_set(state,unchanged,completion,schema_heads)
    all_desired=desired_observed(state,touched) and ready_checker(state,expected_controller)
    if all_desired and not (prior and mode == 'apply' and resume and prior.get('phase') != 'PROVIDER_PROFILE_APPLIED'):
        result={'phase':'PROVIDER_PROFILE_ALREADY_OBSERVED','identity':identity,'effects_repeated':False}
        if prior:
            result['phase']='PROVIDER_PROFILE_APPLIED' if prior.get('phase') == 'PROVIDER_PROFILE_APPLIED' else 'PROVIDER_PROFILE_DESIRED_OBSERVED_RECONCILIATION_REQUIRED'
        if prior and mode == 'readback':private_json(directory/'readback.json',{'identity':identity,'inventory':state.inventory(touched)})
        return result
    if mode == 'readback':
        if prior:private_json(directory/'readback.json',{'identity':identity,'inventory':state.inventory(touched)})
        return {'phase':'PROVIDER_PROFILE_NOT_READY_RECONCILIATION_REQUIRED','identity':identity,'effects_repeated':False}
    require(mode in ('plan','apply'),'PROVIDER_PROFILE_MODE_REJECTED')
    inventory=state.inventory(touched)
    require(inventory[key(touched[-1])]['uid'] == controller_uid,'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
    if prior:
        require(resume and prior['phase'] != 'PROVIDER_PROFILE_APPLIED','EXPLICIT_PROVIDER_PROFILE_RESUME_REQUIRED')
        readback=directory/'readback.json'
        require(readback.exists(),'PROVIDER_PROFILE_READBACK_REQUIRED_BEFORE_RESUME')
        observed=json.loads(bootstrap_completion.private_bytes(readback))
        require(observed['identity'] == identity and observed['inventory'] == inventory,'PROVIDER_PROFILE_READBACK_DRIFT')
        recovered=prior.get('inventory',{})
        for resource in touched:
            current=state.get(resource);expected=recovered.get(key(resource))
            if current is not None:
                try:verify_resource(resource,current)
                except Rejected:
                    known_stage=False
                    if reconcile and key(resource) == key(touched[-1]):
                        for stage in (stopped_before,stopped_after):
                            try:verify_resource(stage,current)
                            except Rejected:continue
                            known_stage=True
                    require(expected is not None and current['metadata']['uid'] == expected['uid'] and
                            (seal(current) == expected['seal'] or known_stage),'PROVIDER_PROFILE_PREIMAGE_DRIFT')
            else:require(expected is None,'PROVIDER_PROFILE_RESOURCE_DISAPPEARED')
    else:
        require(state.get(touched[0]) is None,'NEW_RESOURCE_COLLISION')
        for resource in touched[1:]:
            before=next(r for r in previous if key(r) == key(resource))
            verify_resource(before,state.get(resource))
    retained = runtime_guard(state,previous,reconcile,
                             lambda refs: read_retained_leases(state,identity.get('postgres',{}),refs),
                             lambda entries: verify_preparations(entries,read_owner_state(
                                 state,identity.get('postgres',{}),preparation_sql(entries))))
    planned = {'identity':identity,'inventory':inventory}
    if retained:
        planned['retained_runtime'] = retained
    for resource in touched+([stopped_before,stopped_after] if reconcile else []):state.preflight_apply(resource)
    if mode == 'plan':
        result={'phase':'PROVIDER_PROFILE_PLAN','identity':identity,'server_dry_run':'PASS','resources':[key(r) for r in touched],'maintenance_required':True}
        private_json(directory/'plan.json',planned)
        return result
    if prior is None:
        require((directory/'plan.json').exists(),'PROVIDER_PROFILE_PLAN_REQUIRED')
        plan=json.loads(bootstrap_completion.private_bytes(directory/'plan.json'))
        require(isinstance(plan,dict),'PROVIDER_PROFILE_PLAN_DRIFT')
        history=plan.pop('retained_runtime',{})
        require(isinstance(history,dict) and plan == {'identity':identity,'inventory':inventory},
                'PROVIDER_PROFILE_PLAN_DRIFT')
        check_retained_inventory(retained,history)
    else:
        check_retained_inventory(retained,prior.get('retained_runtime',{}))
    require(maintenance,'EXPLICIT_MAINTENANCE_REQUIRED')
    record=prior or {**planned,'phase':'PLANNED','effects':[]}
    if prior is None:
        private_json(directory/'preimage.json',{'identity':identity,'resources':[state.get(r) for r in touched]})
        private_json(operation,record)
    record.setdefault('attempts',[]).append({'number':len(record.get('attempts',[]))+1,'phase':'STARTED','fence':'NOT_ACQUIRED'})
    attempt=record['attempts'][-1]
    try:
        with fence_factory() as fence, guarded_writes(state, fence):
            record['fence_pid']=fence.pid;attempt['fence']='HELD';attempt['pid']=fence.pid;private_json(operation,record)
            fenced=runtime_guard(state,previous,reconcile,fence.verify_retained_leases,fence.verify_preparations)
            check_retained_inventory(fenced,retained)
            already_desired=desired_observed(state,touched)
            sequence=touched
            if reconcile and not already_desired:
                current=state.get(touched[-1])
                require(current is not None and current['metadata']['uid'] == controller_uid,'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
                stopped=copy.deepcopy(current);stopped.pop('status',None);stopped['spec']['replicas']=0
                for field in ('uid','resourceVersion','generation','creationTimestamp','managedFields'):
                    stopped['metadata'].pop(field,None)
                if current['spec']['replicas'] != 0:
                    record['phase']='PROVIDER_PROFILE_STOP_INTENT';record['writing']=key(stopped);private_json(operation,record)
                    state.apply(stopped,inventory)
                    record['effects'].append({'resource':key(stopped),'uid':inventory[key(stopped)]['uid'],'phase':'PRODUCER_STOP'})
                    record['inventory']=inventory;record['phase']='PROVIDER_PROFILE_STOP_OBSERVED';record.pop('writing',None);private_json(operation,record)
                deadline=time.monotonic()+90
                expected_stopped=copy.deepcopy(stopped);expected_stopped['metadata']['uid']=controller_uid
                while not joined_checker(state,expected_stopped):
                    fence.ping();require(time.monotonic()<deadline,'PROVIDER_PROFILE_PRODUCER_JOIN_TIMEOUT');time.sleep(1)
                fence.ping();attempt['producer_join']='VERIFIED';private_json(operation,record)
                if retained:
                    check_retained_inventory(runtime_guard(state,previous,reconcile,fence.verify_retained_leases,fence.verify_preparations),retained)
                sequence=[touched[0],touched[1],stopped_after,touched[-1]]
            for resource in sequence:
                fence.ping()
                current=state.get(resource)
                if current is not None:
                    expected=inventory.get(key(resource))
                    require(expected is not None and current['metadata']['uid'] == expected['uid'],'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
                    try:verify_resource(resource,current)
                    except Rejected:pass
                    else:continue
                record['phase']='PROVIDER_PROFILE_WRITE_INTENT';record['writing']=key(resource);private_json(operation,record)
                state.apply(resource,inventory)
                record['effects'].append({'resource':key(resource),'uid':inventory[key(resource)]['uid']})
                record['inventory']=inventory;record['phase']='PROVIDER_PROFILE_WRITE_OBSERVED';record.pop('writing',None);private_json(operation,record)
            deadline=time.monotonic()+120
            while not ready_checker(state,expected_controller):
                fence.ping();require(time.monotonic() < deadline,'PROVIDER_PROFILE_ROLLOUT_TIMEOUT');time.sleep(1)
            fence.ping()
            for resource in touched:
                current=state.get(resource)
                require(current is not None and current['metadata']['uid'] == inventory[key(resource)]['uid'],'PROVIDER_PROFILE_RESOURCE_UID_DRIFT')
                verify_resource(resource,current)
            verify_resource(profile.source_policy(previous),state.get(profile.source_policy(previous)))
            verify_schemas(state,previous,schema_heads)
            fence.ping()
            record['phase']='PROVIDER_PROFILE_APPLIED';record['fence_continuity']='CURRENT_ATTEMPT_VERIFIED';attempt['phase']='APPLIED';attempt['fence']='VERIFIED';private_json(operation,record)
        return {'phase':record['phase'],'identity':identity,'effects':record['effects'],'image_policy_changed':False,'bootstrap_replayed':False}
    except BaseException:
        record['phase']='PROVIDER_PROFILE_RECONCILIATION_REQUIRED';attempt['phase']='RECONCILIATION_REQUIRED';attempt['fence']='OUTCOME_UNVERIFIED';private_json(operation,record)
        raise


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('mode',choices=('plan','apply','readback'))
    parser.add_argument('--context',required=True)
    parser.add_argument('--kubeconfig',type=Path,required=True)
    parser.add_argument('--reconcile-policy',action='store_true')
    parser.add_argument('--schema-heads-file',type=Path)
    parser.add_argument('--schema-heads-sha256')
    parser.add_argument('--previous-render',type=Path,required=True)
    parser.add_argument('--previous-render-sha256',required=True)
    parser.add_argument('--render',type=Path,required=True)
    parser.add_argument('--render-sha256',required=True)
    parser.add_argument('--state-directory',type=Path,required=True)
    parser.add_argument('--maintenance-confirmed',action='store_true')
    parser.add_argument('--resume',action='store_true')
    bootstrap_completion.add_arguments(parser)
    args=parser.parse_args()
    require(re.fullmatch('[A-Za-z0-9._:-]{1,128}',args.context),'EXACT_CONTEXT_REQUIRED')
    previous=read_render(args.previous_render,args.previous_render_sha256);desired=read_render(args.render,args.render_sha256)
    completion=bootstrap_completion.from_arguments(args)
    bootstrap_completion.verify_render_pin(completion,args.previous_render_sha256)
    require(bool(args.schema_heads_file) == bool(args.schema_heads_sha256), 'PINNED_SCHEMA_HEADS_REQUIRED')
    schema_heads=bootstrap_completion.pinned_json(args.schema_heads_file,args.schema_heads_sha256,4096) if args.schema_heads_file else None
    identity={'context':args.context,'kubeconfig':str(args.kubeconfig),'previous_render_sha256':args.previous_render_sha256,'render_sha256':args.render_sha256,
              'image_policy_sha256':profile.source_policy(previous)['data']['policySHA256']}
    with state_lock(args.state_directory):
        result=execute(State(args.context,args.kubeconfig),previous,desired,args.state_directory,args.mode,identity,completion,args.maintenance_confirmed,args.resume,reconcile=args.reconcile_policy,schema_heads=schema_heads)
        print(json.dumps(result,sort_keys=True))


if __name__ == '__main__':
    try:main()
    except (Rejected, OSError, ValueError, KeyError, TypeError, yaml.YAMLError, subprocess.SubprocessError):
        raise SystemExit('Provider sandbox transition requires reconciliation') from None
