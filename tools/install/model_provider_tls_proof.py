#!/usr/bin/env python3
"""Проверяет TLS выбранных оператором адресов и сохраняет квитанцию для плана публикации."""

import argparse
import ipaddress
import local_model_network as lan
import os
from pathlib import Path
import socket
import ssl
import subprocess
import tempfile
import time
from urllib.parse import urlsplit

import jsonschema
import yaml

from deployment_profile import Rejected, require
from portable_preflight import resolve_exact
from portable_state import State
from portable_wizard import CONTEXT_NAME, Rejected as FileRejected, private_directory, read_file
import provider_catalog_rollout as rollout


MAXIMUM_PINS = 32
TLS_PHASE_TIMEOUT_SECONDS = 5
TLS_TOTAL_TIMEOUT_SECONDS = 60


def catalog_readback(state):
    """Сверяет готовые workloads и закрепляет прежний каталог для повторного чтения."""
    binding = rollout.target(state)
    deployments, catalog, raw, value, base = rollout.snapshot(state)
    require(rollout.target(state) == binding, 'PROVIDER_TLS_PROOF_TARGET_DRIFT')
    revisions = tuple((resource['metadata']['uid'], resource['metadata']['resourceVersion'])
                      for resource in (*deployments.values(), catalog, base))
    return binding, revisions, raw, value


def validate_candidate(raw, prior_raw, prior, source, pins, registration_sha):
    """Проверяет полный staged append и публичность каждого pin штатным Go-валидатором."""
    try:
        with tempfile.TemporaryDirectory(prefix='kodex-model-provider-tls-') as work:
            path = Path(work)
            request_file, prior_file, candidate_file = (path / name for name in ('request.json', 'prior.json', 'candidate.json'))
            rollout.write_new(request_file, raw)
            rollout.write_new(prior_file, prior_raw.encode())
            rollout.installer.prepare_registration(request_file, prior_file, source, pins, candidate_file)
            candidate = rollout.installer.configuration(candidate_file)
            provider, _ = rollout.validate_append(prior, candidate, registration_sha, source)
    except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.SubprocessError, jsonschema.ValidationError):
        raise Rejected('PROVIDER_TLS_PROOF_CANDIDATE_REJECTED') from None
    require(provider['address_cidrs'] == pins, 'PROVIDER_TLS_PROOF_PIN_DRIFT')
    return urlsplit(provider['base_url']).hostname


def tls_context():
    """Использует штатные системные CA, проверяет DNS SAN и не включает TLS key logging."""
    require(not any(os.environ.get(key) for key in ('SSL_CERT_FILE', 'SSL_CERT_DIR')),
            'PROVIDER_TLS_PROOF_CA_OVERRIDE_REJECTED')
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_default_certs(ssl.Purpose.SERVER_AUTH)
    context.hostname_checks_common_name = False
    return context


def phase_timeout(deadline):
    """Ограничивает отдельный этап и всю последовательность соединений."""
    remaining = deadline - time.monotonic()
    require(remaining > 0, 'PROVIDER_TLS_PROOF_DEADLINE_EXCEEDED')
    return min(TLS_PHASE_TIMEOUT_SECONDS, remaining)


def verify_pin(context, hostname, pin, deadline):
    """Выполняет только TCP/TLS к уже проверенному literal IP и хеширует DER сертификата."""
    address = ipaddress.ip_network(pin, strict=True).network_address
    family = socket.AF_INET if address.version == 4 else socket.AF_INET6
    peer = (str(address), 443) if address.version == 4 else (str(address), 443, 0, 0)
    try:
        with socket.socket(family, socket.SOCK_STREAM, socket.IPPROTO_TCP) as connection:
            connection.settimeout(phase_timeout(deadline))
            connection.connect(peer)
            connection.settimeout(phase_timeout(deadline))
            with context.wrap_socket(connection, server_hostname=hostname) as secured:
                certificate = secured.getpeercert(binary_form=True)
    except OSError:
        raise Rejected('PROVIDER_TLS_PROOF_HANDSHAKE_FAILED') from None
    phase_timeout(deadline)
    require(bool(certificate), 'PROVIDER_TLS_PROOF_CERTIFICATE_REQUIRED')
    return {'cidr': pin, 'peerCertificateSha256': rollout.digest(certificate)}


def require_current(state, source, request_ref, registration_path, raw, request, postgres, baseline):
    """Проверяет неизменность источника, готового каталога и версии заявки на границе подключения."""
    rollout.source_identity(source)
    require(catalog_readback(state) == baseline and rollout.postgres_binding(state) == postgres,
            'PROVIDER_TLS_PROOF_TARGET_DRIFT')
    require(rollout.read_request(state, postgres, request_ref)[0] == request and
            read_file(registration_path, rollout.installer.REGISTRATION_MAX_BYTES, private=True) == raw,
            'PROVIDER_TLS_PROOF_REQUEST_DRIFT')


def resolve_registration_pins(base_url):
    """Разрешает абсолютное DNS-имя с ограниченным временем. Смешанный ответ отклоняется целиком."""
    try:
        hostname = rollout.installer.provider_hostname(base_url)
    except (ValueError, TypeError, AttributeError):
        raise Rejected('PROVIDER_TLS_PROOF_CANDIDATE_REJECTED') from None
    if base_url.startswith('http://'):
        try:
            addresses = ({ipaddress.ip_address(hostname)} if not hostname.strip('.0123456789')
                         else resolve_exact(hostname + '.'))
        except (Rejected, OSError, ValueError):
            raise Rejected('PROVIDER_DNS_FAILED') from None
        require(1 <= len(addresses) <= MAXIMUM_PINS and all(map(lan.private, addresses)), lan.DENIED)
        return [f'{addr}/32' for addr in sorted(addresses)]
    require(not hostname.endswith(('.internal', '.local', '.localhost', '.svc', '.arpa', '.onion')),
            'PROVIDER_TLS_PROOF_CANDIDATE_REJECTED')
    try:
        addresses = resolve_exact(hostname + '.')
    except (Rejected, OSError, ValueError):
        raise Rejected('PROVIDER_DNS_FAILED') from None
    require(1 <= len(addresses) <= MAXIMUM_PINS, 'PROVIDER_DNS_FAILED')
    for address in addresses:
        require(address.is_global and not address.is_multicast and not address.is_reserved
                and (address.version == 4 or (not address.scope_id and not address.ipv4_mapped)),
                'PROVIDER_DNS_NON_PUBLIC')
    # Валидатор Egress дополнительно проверит весь набор до первого TCP-соединения.
    return [f'{addr}/{addr.max_prefixlen}' for addr in sorted(addresses, key=lambda a: (a.version, int(a)))]


def create_proof(state, source, request_ref, registration_path, pins, output):
    """Связывает проверки TLS с точной активной установкой и принятой заявкой до и после подключения."""
    require(CONTEXT_NAME.fullmatch(state.context), 'PROVIDER_TLS_PROOF_CONTEXT_REQUIRED')
    require(output.is_absolute() and output.parent.resolve() == output.parent,
            'PROVIDER_TLS_PROOF_PRIVATE_OUTPUT_REQUIRED')
    private_directory(output.parent)
    require(not os.path.lexists(output), 'PROVIDER_TLS_PROOF_OUTPUT_EXISTS')
    automatic = pins is None
    if not automatic:
        require(1 <= len(pins) <= MAXIMUM_PINS and len(set(pins)) == len(pins), 'PROVIDER_TLS_PROOF_PINS_INVALID')
    rollout.source_identity(source)
    raw = read_file(registration_path, rollout.installer.REGISTRATION_MAX_BYTES, private=True)
    value = rollout.exact_json(raw)
    require(isinstance(value, dict) and value.get('schema') == 'kodex.model-provider-registration/v1',
            'PROVIDER_TLS_PROOF_REGISTRATION_INVALID')
    canonical, registration_sha = rollout.registration(value)
    require(rollout.compact(canonical) == raw, 'PROVIDER_TLS_PROOF_REGISTRATION_INVALID')

    baseline = catalog_readback(state)
    binding, _, catalog_raw, catalog = baseline
    postgres = rollout.postgres_binding(state)
    request, _ = rollout.read_request(state, postgres, request_ref)
    require(request['state'] == 'SUBMITTED' and request['registrationSha256'] == registration_sha,
            'PROVIDER_TLS_PROOF_REQUEST_DRIFT')
    if automatic:
        pins = resolve_registration_pins(value['base_url'])
    hostname = validate_candidate(raw, catalog_raw, catalog, source, pins, registration_sha)
    local = value['base_url'].startswith('http://')
    if local:
        require(automatic, 'PROVIDER_TLS_PROOF_PINS_INVALID')
        lan.check_cluster(state, pins)
    require_current(state, source, request_ref, registration_path, raw, request, postgres, baseline)
    deadline = time.monotonic() + TLS_TOTAL_TIMEOUT_SECONDS
    if local:
        verified = [{'cidr': pin} for pin in pins]
    else:
        context = tls_context()
        verified = [verify_pin(context, hostname, pin, deadline) for pin in pins]
    if automatic:
        require(resolve_registration_pins(value['base_url']) == pins, 'PROVIDER_DNS_CHANGED')

    require_current(state, source, request_ref, registration_path, raw, request, postgres, baseline)
    proof = {'schema': rollout.LOCAL_PROOF_SCHEMA if local else rollout.PROOF_SCHEMA, 'sourceSha': source, 'catalogSha256': rollout.digest(catalog_raw.encode()),
             'registrationSha256': registration_sha, **binding, 'verifiedPins': verified}
    sealed = rollout.compact(proof)
    private_directory(output.parent)
    rollout.write_durable(output, sealed)
    require(read_file(output, 16384, private=True) == sealed, 'PROVIDER_TLS_PROOF_OUTPUT_DRIFT')
    return {'state': 'LOCAL_PINS_VERIFIED' if local else 'TLS_VERIFIED', 'proofSha256': rollout.digest(sealed), 'pinCount': len(verified)}


def main():
    """Разбирает явную цель и сообщает только безопасный итог проверки."""
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--context', required=True)
    parser.add_argument('--kubeconfig', type=Path, required=True)
    parser.add_argument('--source-sha', required=True)
    parser.add_argument('--request-ref', required=True)
    parser.add_argument('--registration', type=Path, required=True)
    addresses = parser.add_mutually_exclusive_group(required=True)
    addresses.add_argument('--address-cidr', action='append')
    addresses.add_argument('--resolve-addresses', action='store_true')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    try:
        result = create_proof(State(args.context, args.kubeconfig), args.source_sha, args.request_ref,
                              args.registration, args.address_cidr, args.output)
    except Rejected as err:
        raise SystemExit(str(err)) from None
    except (FileRejected, OSError, ValueError, KeyError, TypeError, IndexError, RecursionError, subprocess.SubprocessError,
            jsonschema.ValidationError, yaml.YAMLError):
        raise SystemExit('PROVIDER_TLS_PROOF_INPUT_REJECTED') from None
    print(rollout.compact(result).decode())


if __name__ == '__main__':
    main()
