"""Добавляет одну статическую цель испытаний в офлайн-рендер и проверяет итоговые привязки."""

import argparse
import hashlib
import ipaddress
import json
from pathlib import Path
import sys

from target import local_document, local_target, network_policy, read_public, unique_object


SERVICES = {"control-plane", "integration-gateway", "control-api-gateway"}
DOCUMENT = "KODEX_SSH_COMPOSE_LOCAL_TARGET"
DIGEST = "KODEX_SSH_COMPOSE_LOCAL_SHA256"
NAMESPACE = "kodex-system"


def require(condition):
    """Любая неоднозначность запрещает выпуск профиля."""
    if not condition:
        raise ValueError("local SSH Compose profile rejected")


def binding(raw, digest):
    """Из одних проверенных байтов выводит цель, конфигурацию и правило TCP."""
    target = local_target(raw, digest)
    document = local_document(target)
    fingerprint = hashlib.sha256(document).hexdigest()
    name = "ssh-compose-local-" + fingerprint[:24]
    config = {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": name, "namespace": NAMESPACE},
              "immutable": True, "data": {"target.json": document.decode("ascii")}}
    environment = [{"name": DOCUMENT, "valueFrom": {"configMapKeyRef": {"name": name, "key": "target.json"}}},
                   {"name": DIGEST, "value": fingerprint}]
    return config, network_policy(target), environment


def check_other_policy(resource, address, labels):
    """Запрещает пересечение назначения с другими правилами и широкий SSH для worker."""
    spec = resource["spec"]
    selector = spec.get("podSelector", {}).get("matchLabels", {})
    worker = resource["metadata"].get("namespace") == NAMESPACE and all(labels.get(k) == v for k, v in selector.items())
    for rule in spec.get("egress") or []:
        peers = rule.get("to") or []
        ports = rule.get("ports") or []
        if worker:
            require(peers and all(peers))
        for peer in peers:
            block = peer.get("ipBlock")
            if not block:
                continue
            network = ipaddress.ip_network(block["cidr"])
            if address in network and not any(address in ipaddress.ip_network(cidr) for cidr in block.get("except", [])):
                require(False)
            if worker and (not ports or any(allows_ssh(port) for port in ports)):
                require(network.num_addresses == 1 and network.network_address.is_global)


def allows_ssh(port):
    """Учитывает отсутствие порта, именованные порты и диапазоны."""
    start = port.get("port")
    return port.get("protocol", "TCP") == "TCP" and (
        not isinstance(start, int) or start <= 22 <= port.get("endPort", start))


def apply_profile(resources, raw, digest, *, check=False):
    """Проверяет и при подготовке добавляет проекцию только трём штатным контейнерам."""
    config, policy, environment = binding(raw, digest)
    labels = policy["spec"]["podSelector"]["matchLabels"]
    address = ipaddress.ip_interface(policy["spec"]["egress"][0]["to"][0]["ipBlock"]["cidr"]).ip
    found = set()
    objects = []
    default_deny = False
    for resource in resources:
        metadata = resource["metadata"]
        name, namespace = metadata["name"], metadata.get("namespace")
        kind = resource["kind"]
        if namespace == NAMESPACE and ((kind == "ConfigMap" and name.startswith("ssh-compose-local-")) or
                                       (kind == "NetworkPolicy" and name == policy["metadata"]["name"])):
            objects.append(resource)
            continue
        if kind == "NetworkPolicy":
            check_other_policy(resource, address, labels)
            if namespace == NAMESPACE and name == "integration-gateway-default-deny":
                spec = resource["spec"]
                default_deny = ("Egress" in spec.get("policyTypes", []) and not spec.get("egress") and
                                spec["podSelector"] == {"matchLabels": {"app.kubernetes.io/name": "integration-gateway"}})
        if kind == "ConfigMap":
            require(not {DOCUMENT, DIGEST}.intersection(resource.get("data") or {}))
        if kind not in {"Deployment", "StatefulSet", "DaemonSet", "Job"}:
            continue
        template = resource["spec"]["template"]
        pod = template["spec"]
        identity = kind == "Deployment" and namespace == NAMESPACE and name in SERVICES
        worker = namespace == NAMESPACE and all(template["metadata"]["labels"].get(k) == v for k, v in labels.items())
        require(worker == (identity and name == "integration-gateway"))
        for container in pod.get("initContainers", []) + pod["containers"]:
            entries = container.get("env") or []
            settings = [item for item in entries if item["name"] in (DOCUMENT, DIGEST)]
            if identity and container["name"] == name:
                require(name not in found and container in pod["containers"])
                found.add(name)
                require(not any(item["name"] == "KODEX_RPC_PROFILE" and item.get("value") != "" for item in entries))
                require(settings == (environment if check else []))
                if not check:
                    container["env"] = entries + environment
            else:
                require(not settings)
    require(found == SERVICES and default_deny)
    if check:
        require(len(objects) == 2 and policy in objects and config in objects)
    else:
        require(not objects)
        resources.extend((config, policy))


def main():
    """Поток документов поступает от штатного yq. До полной сверки нет вывода."""
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("--target", required=True, type=Path)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    resources = [value for line in sys.stdin if (value := json.loads(line, object_pairs_hook=unique_object)) is not None]
    apply_profile(resources, read_public(args.target, 4096), args.sha256, check=args.check)
    if not args.check:
        for resource in resources:
            print("---")
            print(json.dumps(resource, ensure_ascii=False, separators=(",", ":"), allow_nan=False))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, TypeError, OSError, AttributeError):
        raise SystemExit("SSH Compose local profile rejected") from None
