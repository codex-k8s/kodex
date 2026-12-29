"""Read-only проверка переносимого render и внешних зависимостей без credentials."""
import argparse
import base64
import hashlib
import http.client
import ipaddress
import json
from pathlib import Path
import re
import socket
import ssl
import subprocess

import yaml
import provider_sandbox_profile
import ssh_identity_profile
import ssh_qualification_profile
import image_policy_inputs
from deployment_profile import (
    Rejected, require, https_endpoint, read_render_profile, require_web_only_target,
    verify_proxy_controller, verify_proxy_pods,
)


PREFLIGHT_REJECTION = "Portable preflight rejected"
SIGNING_KEYS_REQUIRED = "OIDC_SIGNING_KEYS_REQUIRED"
DEPENDENCY_FAILURE_HELP = {
    "INSTALL_TARGET_PROFILE_REJECTED": "Для новой установки нужен единый профиль web-only. Проверьте метки ресурсов в комплекте.",
    "OIDC_DNS_FAILED": "Проверьте, что имя провайдера OIDC разрешается на машине оператора.",
    "OIDC_DNS_OUTSIDE_ALLOWLIST": "Сверьте все A и AAAA записи провайдера OIDC с разрешёнными адресами в профиле.",
    "OIDC_CA_REQUIRED": "Укажите файл корневого сертификата для внешнего провайдера OIDC.",
    "OIDC_CA_REJECTED": "Проверьте права чтения и формат PEM файла доверенных сертификатов OIDC.",
    "OIDC_CERTIFICATE_REJECTED": "Сверьте имя сервера в сертификате OIDC, срок действия и цепочку доверия.",
    "OIDC_TLS_REJECTED": "Проверьте, что провайдер OIDC доступен по TLS 1.3 на порту 443.",
    "OIDC_CONNECTION_UNAVAILABLE": "Проверьте доступность провайдера OIDC по HTTPS с машины оператора.",
    "OIDC_DOCUMENT_REJECTED": "Проверьте, что discovery и JWKS доступны по HTTPS и возвращают JSON без перенаправления.",
    "OIDC_URL_REJECTED": "Проверьте HTTPS-адреса провайдера OIDC в профиле и его discovery.",
    "OIDC_DISCOVERY_MISMATCH": "Сверьте issuer и адрес JWKS в профиле и discovery провайдера.",
    "OIDC_ENDPOINT_AUTHORITY_MISMATCH": "Сверьте адреса входа, обмена токеном и выхода с именем сервера issuer.",
    "OIDC_ENDPOINT_CONFIG_DRIFT": "Сверьте настроенные адреса входа, обмена токеном и выхода с discovery провайдера.",
    "OIDC_PKCE_CODE_REQUIRED": "Проверьте поддержку кода авторизации и PKCE с методом S256.",
    SIGNING_KEYS_REQUIRED: ("Проверьте, что JWKS содержит до 16 ключей с уникальными идентификаторами "
                            "и действительными параметрами открытых ключей RS256 для подписи."),
    "KUBERNETES_READ_FAILED": (
        "Проверьте доступ к API Kubernetes и права оператора на чтение ресурсов выбранного кластера. "
        "При проверке внешнего прокси нужны также права на чтение его ресурсов."
    ),
    "INSECURE_FORWARDED_HEADERS_REJECTED": "Отключите доверие заголовкам от произвольных адресов и укажите точные адреса прокси.",
    "TRUSTED_PROXY_CONFIG_DRIFT": "Сверьте доверенные адреса прокси в профиле и в настройках ingress.",
    "PROXY_CONTROLLER_NOT_READY": "Дождитесь готовности указанного контроллера ingress.",
    "PROXY_ENDPOINT_SET_DRIFT": "Сверьте готовые Pod контроллера и адреса в EndpointSlice сервиса ingress.",
    "PROXY_SERVICE_TARGET_PORT_REJECTED": "Сверьте порт сервиса ingress с настроенным HTTP-входом.",
    "EXISTING_PUBLIC_CERTIFICATE_REQUIRES_SEPARATE_MIGRATION":
        "Для перехода на внешний HTTPS-прокси сначала выполните отдельную миграцию действующего сертификата.",
}


def resolve_exact(host):
    # libc DNS выполняется в ограниченном дочернем процессе, не блокирует preflight.
    try:
        result = subprocess.run(["python3", "-c",
            "import socket,json,sys; print(json.dumps(sorted({r[4][0] for r in socket.getaddrinfo(sys.argv[1],443,type=socket.SOCK_STREAM)})))",
            host], capture_output=True, timeout=10, check=False)
    except subprocess.TimeoutExpired:
        raise Rejected("OIDC_DNS_FAILED") from None
    require(result.returncode == 0, "OIDC_DNS_FAILED")
    return {ipaddress.ip_address(value) for value in json.loads(result.stdout)}


def fetch_json(url, context, address):
    # Exact IP из проверенного snapshot + исходный SNI/Host. Повторного DNS и
    # ambient HTTP(S)_PROXY нет; redirects никогда не выполняются.
    endpoint = https_endpoint(url)
    connection = http.client.HTTPConnection(endpoint.hostname, 443, timeout=8)
    raw_socket = socket.create_connection((str(address), 443), timeout=8)
    try:
        connection.sock = context.wrap_socket(raw_socket, server_hostname=endpoint.hostname)
        connection.request("GET", endpoint.path or "/", headers={"Accept": "application/json", "Host": endpoint.netloc})
        response = connection.getresponse()
        raw = response.read(1048577)
        require(response.status == 200 and len(raw) <= 1048576, "OIDC_DOCUMENT_REJECTED")
        return json.loads(raw)
    finally:
        connection.close()
        raw_socket.close()


def verify_documents(profile, discovery, jwks):
    require(isinstance(discovery, dict) and isinstance(jwks, dict), "OIDC_DOCUMENT_REJECTED")
    identity = profile["identity"]
    require(discovery.get("issuer") == identity["issuer"] and discovery.get("jwks_uri") == identity["jwks_url"],
            "OIDC_DISCOVERY_MISMATCH")
    issuer = https_endpoint(identity["issuer"])
    endpoints = ("authorization_endpoint", "token_endpoint")
    if "end_session_url" in identity:
        endpoints += ("end_session_endpoint",)
    for key in endpoints:
        require(https_endpoint(discovery.get(key)).netloc == issuer.netloc, "OIDC_ENDPOINT_AUTHORITY_MISMATCH")
    require(discovery.get("authorization_endpoint") == identity["authorization_url"] and
            discovery.get("token_endpoint") == identity["token_url"] and
            ("end_session_url" not in identity or discovery.get("end_session_endpoint") == identity["end_session_url"]),
            "OIDC_ENDPOINT_CONFIG_DRIFT")
    methods = discovery.get("code_challenge_methods_supported")
    response_types = discovery.get("response_types_supported")
    require(isinstance(methods, list) and "S256" in methods and all(isinstance(item, str) for item in methods) and
            isinstance(response_types, list) and "code" in response_types and
            all(isinstance(item, str) for item in response_types), "OIDC_PKCE_CODE_REQUIRED")
    verify_signing_keys(jwks)


def jwk_unsigned(value):
    """Декодирует беззнаковый параметр RSA в формате JWK."""
    if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9_-]+", value):
        return 0
    try:
        return int.from_bytes(base64.urlsafe_b64decode(value + "=" * (-len(value) % 4)), "big")
    except ValueError:
        return 0


def verify_signing_keys(jwks):
    """Проверяет параметры подписи и уникальность kid до запуска рабочего проверяющего."""
    keys = jwks.get("keys")
    require(set(jwks) == {"keys"} and isinstance(keys, list) and 0 < len(keys) <= 16,
            SIGNING_KEYS_REQUIRED)
    seen = set()
    signing_key_found = False
    for key in keys:
        require(isinstance(key, dict), SIGNING_KEYS_REQUIRED)
        key_id = key.get("kid")
        require(isinstance(key_id, str) and key_id and key_id not in seen, SIGNING_KEYS_REQUIRED)
        seen.add(key_id)
        if key.get("alg") != "RS256" or key.get("use") != "sig":
            continue
        require(key.get("kty") == "RSA" and key.get("d") is None and key.get("x5u") is None,
                SIGNING_KEYS_REQUIRED)
        modulus = jwk_unsigned(key.get("n"))
        exponent = jwk_unsigned(key.get("e"))
        require(1024 <= modulus.bit_length() <= 4096 and modulus % 2 == 1
                and 3 <= exponent < 2**31 and exponent % 2 == 1, SIGNING_KEYS_REQUIRED)
        signing_key_found = True
    require(signing_key_found, SIGNING_KEYS_REQUIRED)


def verify_external_identity(profile, ca_file):
    identity = profile["identity"]
    require(ca_file, "OIDC_CA_REQUIRED")
    networks = [ipaddress.ip_network(cidr) for cidr in identity["endpoint_cidrs"]]
    # Проверяется полный DNS snapshot, включая все A и AAAA записи.
    snapshots = {}
    for host in {identity["connect_host"], https_endpoint(identity["issuer"]).hostname}:
        addresses = resolve_exact(host)
        snapshots[host] = addresses
        require(addresses and all(any(address in network for network in networks) for address in addresses),
                "OIDC_DNS_OUTSIDE_ALLOWLIST")
    try:
        context = ssl.create_default_context(cafile=ca_file)
    except OSError:
        raise Rejected("OIDC_CA_REJECTED") from None
    context.minimum_version = ssl.TLSVersion.TLSv1_3
    address = sorted(snapshots[identity["connect_host"]], key=str)[0]
    try:
        discovery = fetch_json(identity["issuer"].rstrip("/") + "/.well-known/openid-configuration", context, address)
        jwks = fetch_json(identity["jwks_url"], context, address)
    except ssl.SSLCertVerificationError:
        raise Rejected("OIDC_CERTIFICATE_REJECTED") from None
    except ssl.SSLError:
        raise Rejected("OIDC_TLS_REJECTED") from None
    except (http.client.HTTPException, json.JSONDecodeError, UnicodeDecodeError):
        raise Rejected("OIDC_DOCUMENT_REJECTED") from None
    except OSError:
        raise Rejected("OIDC_CONNECTION_UNAVAILABLE") from None
    verify_documents(profile, discovery, jwks)


def summarize_resources(resources):
    claims = []
    images = set()
    for resource in resources:
        kind = resource["kind"]
        spec = resource.get("spec", {})
        if kind == "PersistentVolumeClaim":
            claims.append(resource)
        if kind == "StatefulSet":
            claims.extend(spec.get("volumeClaimTemplates", []))
        if kind == "Pod":
            pod = spec
        elif kind == "CronJob":
            pod = spec["jobTemplate"]["spec"]["template"]["spec"]
        elif kind in {"Deployment", "StatefulSet", "DaemonSet", "Job"}:
            pod = spec["template"]["spec"]
        else:
            continue
        images.update(container["image"] for field in ("containers", "initContainers") for container in pod.get(field, []))
        for volume in pod.get("volumes", []):
            if "ephemeral" in volume:
                claims.append(volume["ephemeral"]["volumeClaimTemplate"])

    classes = set()
    for claim in claims:
        metadata = claim.get("metadata") or {}
        annotations = metadata.get("annotations") or {}
        # Kubernetes отдаёт приоритет прежней аннотации PVC перед полем spec.
        storage_class = annotations.get("volume.beta.kubernetes.io/storage-class", claim["spec"].get("storageClassName"))
        require(storage_class is None or isinstance(storage_class, str), "STORAGE_CLASS_INVALID")
        classes.add(storage_class)
    return {"images": sorted(images), "storage": {"classes": sorted(classes - {None, ""}),
            "usesDefaultClass": None in classes,
            "usesStaticVolumes": "" in classes}}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--render", required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--context")
    parser.add_argument("--oidc-ca-file")
    parser.add_argument("--ingress-deployment", "--ingress-controller", dest="ingress_deployment")
    parser.add_argument("--ingress-namespace")
    parser.add_argument("--ingress-service")
    parser.add_argument("--plan", action="store_true")
    parser.add_argument("--fresh", action="store_true")
    args = parser.parse_args()
    try:
        raw = Path(args.render).read_bytes()
        require(len(raw) <= 32 * 1024 * 1024 and hashlib.sha256(raw).hexdigest() == args.sha256,
                "RENDER_DIGEST_MISMATCH")
        resources = list(filter(None, yaml.safe_load_all(raw)))
        if args.fresh:
            require_web_only_target(resources, rejection="INSTALL_TARGET_PROFILE_REJECTED")
        provider_sandbox_profile.validate_render(resources)
        ssh_identity_profile.validate_render(resources)
        ssh_qualification_profile.validate_render(resources)
        image_policy_inputs.validate_render(resources)
        profile = read_render_profile(resources)
        if args.plan:
            record = next(resource["data"] for resource in resources if resource["kind"] == "ConfigMap"
                          and resource["metadata"]["name"] == "kodex-installation-profile")
            print(json.dumps({"status": "PLANNED", "renderSHA256": args.sha256,
                              "identityMode": profile["identity"]["mode"], "publicTLSMode": profile["public_tls"]["mode"],
                              "modelProvider": profile.get("model_provider", "configured"),
                              "loginOrigins": profile.get("login_origins", []),
                              "sourceSHA": record["source.sha"], "releaseLockSHA256": record["release-lock.sha256"],
                              "schemaHeads": json.loads(record["schema-heads.json"]), **summarize_resources(resources)}))
            return
        require(args.context, "EXACT_CONTEXT_REQUIRED")
        def kube(arguments):
            result = subprocess.run(["kubectl", "--context", args.context, "--request-timeout=10s", *arguments],
                                    capture_output=True, timeout=15, check=False)
            require(result.returncode == 0, "KUBERNETES_READ_FAILED")
            return result.stdout
        if profile["identity"]["mode"] == "external":
            verify_external_identity(profile, args.oidc_ca_file)
        if profile["public_tls"]["mode"] == "external":
            require(args.ingress_deployment and args.ingress_namespace, "EXACT_INGRESS_DEPLOYMENT_REQUIRED")
            kind = profile["public_tls"].get("ingress", {}).get("controller_kind", "Deployment")
            controller = json.loads(kube(["-n", args.ingress_namespace, "get", kind, args.ingress_deployment, "-o", "json"]))
            verify_proxy_controller(controller, profile)
            require(args.ingress_service, "EXACT_INGRESS_SERVICE_REQUIRED")
            service = json.loads(kube(["-n", args.ingress_namespace, "get", "service", args.ingress_service, "-o", "json"]))
            selector = ",".join(k + "=" + v for k, v in service.get("spec", {}).get("selector", {}).items())
            require(selector, "PROXY_SERVICE_SELECTOR_REQUIRED")
            pods = json.loads(kube(["-n", args.ingress_namespace, "get", "pods", "-l", selector, "-o", "json"]))["items"]
            replica_sets = json.loads(kube(["-n", args.ingress_namespace, "get", "replicasets", "-l", selector, "-o", "json"]))["items"]
            slices = json.loads(kube(["-n", args.ingress_namespace, "get", "endpointslices", "-l", "kubernetes.io/service-name=" + args.ingress_service, "-o", "json"]))["items"]
            verify_proxy_pods(controller, pods, replica_sets, service, slices, profile)
            # Этот путь не удаляет старые Certificate и не меняет shared ingress.
            current = kube(["-n", "kodex-system", "get", "certificate", "staff-control-center-public", "--ignore-not-found", "-o", "name"])
            require(not current.strip(), "EXISTING_PUBLIC_CERTIFICATE_REQUIRES_SEPARATE_MIGRATION")
        print(json.dumps({"status": "PREFLIGHT_PASSED", "renderSHA256": args.sha256,
                          "workloadConnectivity": "NOT_RUN", "login": "NOT_RUN"}))
    except Rejected as error:
        code = str(error)
        message = f"{PREFLIGHT_REJECTION} {code}" if code in DEPENDENCY_FAILURE_HELP else PREFLIGHT_REJECTION
        raise SystemExit(message) from None
    except (ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError):
        raise SystemExit(PREFLIGHT_REJECTION) from None


if __name__ == "__main__":
    main()
