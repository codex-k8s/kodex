#!/usr/bin/env python3
"""Согласованные пути source→promotion→node pull; без смены admission boundary."""
import argparse
import copy
import hashlib
import json
from pathlib import Path
import re
import yaml
import provider_sandbox_profile
import image_policy_inputs
ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / 'deploy/k8s/base/image-supply-chain/release-artifact-materializer.sh'

def require(value):
    if not value:
        raise ValueError('Promoted registry contract rejected')

def one(resources, kind, name):
    found = [v for v in resources if v.get('kind') == kind and v.get('metadata', {}).get('name') == name]
    require(len(found) == 1 and found[0]['metadata'].get('namespace') == 'kodex-system')
    return found[0]

def bind_buildkit_registry(resources, host):
    """Существующие CA/client identity, без insecure, нового секрета либо расширения registry ACL."""
    require(isinstance(host, str) and re.fullmatch('[a-z0-9][a-z0-9.-]*[a-z0-9]', host))
    config = one(resources, 'ConfigMap', 'kodex-buildkit-config')
    require(set(config.get('data', {})) == {'buildkitd.toml'})
    text = config['data']['buildkitd.toml']
    require(isinstance(text, str) and len(text.encode()) <= 1 << 20)
    marker = '# Kodex managed promoted registry TLS.\n'
    block = ('\n' + marker + '[registry."' + host + '"]\n'
        '  ca = ["/var/run/secrets/kodex/buildkit/tls/pull-ca.pem"]\n'
        '  [[registry."' + host + '".keypair]]\n'
        '    cert = "/var/run/secrets/kodex/buildkit/tls/base-registry-client.crt"\n'
        '    key = "/var/run/secrets/kodex/buildkit/tls/base-registry-client.key"\n')
    old_sha = hashlib.sha256(text.encode()).hexdigest()
    if marker in text:
        require(text.count(marker) == 1 and text.endswith(block))
    else:
        # Принимается только свободное имя таблицы, включая alternate TOML quoting.
        require(not re.search(r'(?m)^\s*\[\[?\s*registry\s*\.\s*[\"\x27]' + re.escape(host) + r'[\"\x27]', text))
        text = text.rstrip() + '\n' + block
    config['data']['buildkitd.toml'] = text
    annotations = one(resources, 'Deployment', 'kodex-buildkit')['spec']['template'].setdefault('metadata', {}).setdefault('annotations', {})
    sha = hashlib.sha256(text.encode()).hexdigest()
    require(annotations.get('kodex.dev/buildkit-config-sha256') in (None, old_sha, sha))
    annotations['kodex.dev/buildkit-config-sha256'] = sha

def bind_internal_pull_service(resources, host):
    """Направляет HTTPS внутреннего имени в существующий TLS endpoint pull-реестра."""
    if not host.endswith('.svc.cluster.local'):
        return
    require(host == 'kodex-image-registry-pull.kodex-system.svc.cluster.local')
    service = one(resources, 'Service', 'kodex-image-registry-pull')
    ports = service['spec']['ports']
    require(any(port.get('port') == 5000 and port.get('targetPort') == 'registry' for port in ports))
    desired = {'name': 'internal-https', 'port': 443, 'targetPort': 'registry', 'protocol': 'TCP'}
    existing = [port for port in ports if port.get('port') == 443]
    require(not existing or existing == [desired])
    if not existing:
        require(all(port.get('name') != desired['name'] for port in ports))
        ports.append(desired)
    resources[:] = [
        resource for resource in resources
        if (resource.get('kind'), resource.get('metadata', {}).get('namespace'), resource.get('metadata', {}).get('name'))
        != ('IngressRouteTCP', 'kodex-system', 'kodex-image-registry-pull')
    ]

def bind(resources, lock):
    previous_runtime_profile = copy.deepcopy(resources)
    policy = one(resources, 'ConfigMap', 'kodex-image-admission-policy')
    data = policy['data']
    host = data['pullRegistryHost']
    require(isinstance(host, str) and re.fullmatch('[a-z0-9][a-z0-9.-]*[a-z0-9]', host))
    require(data['promotionRepository'] == 'kodex-image-registry-promotion.kodex-system.svc.cluster.local:5003/kodex/roles')
    base = 'kodex-image-registry.kodex-system.svc.cluster.local:5000/'
    engine = lock.get('role_base_runtime_engine', 'opencode')
    require(engine == 'opencode')
    component = 'agent-runner'
    destination = 'kodex/' + component
    promoted_base = host + '/' + destination
    accepted_bases = (base + destination, promoted_base)
    require(data['trustedRoleBaseRepository'] in accepted_bases)
    agents = [v for v in lock['images'] if v['component'] == component]
    controls = [v for v in lock['images'] if v['component'] == 'control-plane']
    require(len(agents) == 1 and len(controls) == 1)
    agent = agents[0]
    control = controls[0]
    require(all((isinstance(v['digest'], str) and re.fullmatch('sha256:[a-f0-9]{64}', v['digest']) and (v['digest'] != 'sha256:' + '0' * 64) for v in [agent, control])))
    require(agent['digest'] == data['trustedRoleBaseDigest'])
    data['trustedRoleBaseRepository'] = promoted_base
    bind_internal_pull_service(resources, host)
    bind_buildkit_registry(resources, host)
    for name in ('control-plane', 'role-image-builder', 'kodex-buildkit'):
        consumer = one(resources, 'Deployment', name)
        annotations = consumer['spec']['template'].setdefault('metadata', {}).setdefault('annotations', {})
        current_base = annotations.get('kodex.dev/trusted-role-base-repository')
        current_digest = annotations.get('kodex.dev/trusted-role-base-digest')
        require(current_base in accepted_bases or name == 'control-plane' and current_base is None)
        require(current_digest == agent['digest'] or name == 'control-plane' and current_digest is None)
        annotations['kodex.dev/trusted-role-base-repository'] = promoted_base
        annotations['kodex.dev/trusted-role-base-digest'] = agent['digest']
    data['promotedPullRepository'] = host + '/kodex/roles'
    data['nodeReadbackImage'] = host + '/' + destination + '@' + agent['digest']
    job = one(resources, 'Job', 'release-artifact-materializer')
    container = next((v for v in job['spec']['template']['spec']['containers'] if v['name'] == 'materializer'))
    env = container['env']
    source = [v for v in env if v['name'] == 'AGENT_RUNNER_SOURCE_REF']
    require(source == [{'name': 'AGENT_RUNNER_SOURCE_REF', 'value': lock['registry']['push'] + '/' + lock['registry']['repository_prefix'] + '/' + component + '@' + agent['digest']}])
    wanted = {'name': 'AGENT_RUNNER_DESTINATION_REPOSITORY', 'value': destination}
    existing = [v for v in env if v['name'] == wanted['name']]
    require(not existing or existing == [wanted])
    if not existing:
        env.append(wanted)
    script = one(resources, 'ConfigMap', 'kodex-release-artifact-materializer')
    payload = SCRIPT.read_text()
    script['data']['release-artifact-materializer.sh'] = payload
    script['metadata'].setdefault('annotations', {})['kodex.dev/materializer-script-sha256'] = hashlib.sha256(payload.encode()).hexdigest()
    registry = one(resources, 'Deployment', 'kodex-image-registry-pull')
    authorizer = [v for v in registry['spec']['template']['spec']['containers'] if v['name'] == 'pull-authorizer']
    require(len(authorizer) == 1)
    from component_image_profile import select_runtime, RUNTIME_ENV
    select_runtime(authorizer[0], engine)
    guard = next((v for v in registry['spec']['template']['spec']['containers'] if v['name'] == 'certificate-guard'))
    readback = [v for v in guard['env'] if v['name'] == 'READBACK_IMAGE']
    require(len(readback) == 1)
    readback[0]['value'] = host + '/kodex/control-plane@' + control['digest']
    canonical = {k: v for k, v in data.items() if k not in ['orchestrationRevision', 'policySHA256']}
    data['policySHA256'] = hashlib.sha256((json.dumps(canonical, sort_keys=True, separators=(',', ':'), ensure_ascii=False) + '\n').encode()).hexdigest()
    parameters = one(resources, 'ImageAdmissionPolicyParameters', 'kodex-image-admission-policy')
    require(parameters['apiVersion'] == 'supplychain.kodex.dev/v1alpha1')
    parameters['spec'] = copy.deepcopy(data)
    resources[:] = provider_sandbox_profile.rebase(resources, previous_runtime_profile)
    resources[:] = image_policy_inputs.rebase(resources, previous_runtime_profile)
    return resources

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--render', type=Path, required=True)
    parser.add_argument('--lock', type=Path, required=True)
    args = parser.parse_args()
    require(args.render.is_file() and (not args.render.is_symlink()) and args.lock.is_file() and (not args.lock.is_symlink()))
    raw = args.render.read_bytes()
    require(len(raw) <= 16 << 20)
    lock = args.lock.read_bytes()
    require(len(lock) <= 1 << 20)
    resources = [v for v in yaml.safe_load_all(raw) if v]
    require(len(resources) <= 10000)
    bind(resources, json.loads(lock))
    args.render.write_text(yaml.safe_dump_all(resources, sort_keys=False))
if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError, StopIteration):
        raise SystemExit('Promoted registry contract rejected') from None
