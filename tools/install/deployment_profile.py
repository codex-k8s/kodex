"""Проверка и чистое преобразование опционального профиля установки #1979.

Модуль не обращается к сети, Kubernetes, environment или хранилищу секретов.
Выбор внешней инфраструктуры не меняет прикладные правила OIDC и полномочий.
"""

import copy
import argparse
import hashlib
import ipaddress
import json
import subprocess
import re
from pathlib import Path
from urllib.parse import urlsplit


INSTALL_TARGET_PROFILE_REJECTED = "INSTALL_TARGET_PROFILE_REJECTED"


class Rejected(ValueError):
    pass


def require(condition, code):
    if not condition:
        raise Rejected(code)


def safe_render_documents(source):
    """Выбирает безопасный разбор до чтения YAML. При ошибке второй анализатор не запускается."""
    import yaml
    return yaml.load_all(source, Loader=getattr(yaml, 'CSafeLoader', yaml.SafeLoader))


def require_web_only_target(resources, *, rejection='UPGRADE_TARGET_PROFILE_REJECTED'):
    """Проверяем метки профиля у объектов рендера и вложенных шаблонов."""
    key = 'kodex.dev/profile'

    def mapping(parent, name):
        value = parent.get(name, {})
        require(isinstance(value, dict), rejection)
        return value

    for resource in resources:
        require(isinstance(resource, dict), rejection)
        kind = resource.get('kind')
        # kubectl разворачивает списки в отдельные объекты после выбора фазы.
        # Каждый объект поставки должен пройти проверку отдельным документом.
        require(isinstance(kind, str) and not kind.endswith('List') and 'items' not in resource, rejection)
        objects = [resource]
        if kind == 'CronJob':
            objects.append(mapping(mapping(resource, 'spec'), 'jobTemplate'))
        if kind in ('Deployment', 'StatefulSet', 'DaemonSet', 'Job', 'CronJob'):
            objects.append(mapping(mapping(objects[-1], 'spec'), 'template'))
        for obj in objects:
            labels = mapping(mapping(obj, 'metadata'), 'labels')
            if len(objects) > 1 or key in labels:
                require(labels.get(key) == 'web-only', rejection)


def exact_keys(value, keys):
    require(isinstance(value, dict) and set(value) == set(keys), "PROFILE_FIELDS_REJECTED")


def https_endpoint(value):
    require(isinstance(value, str) and 0 < len(value) <= 2048, "OIDC_URL_REJECTED")
    require(not re.search(r"[\s\\%]", value), "OIDC_URL_REJECTED")
    try:
        parsed = urlsplit(value)
        port = parsed.port
    except ValueError:
        raise Rejected("OIDC_URL_REJECTED") from None
    require(parsed.scheme == "https" and parsed.hostname and "." in parsed.hostname
            and not parsed.username and not parsed.password and not parsed.query
            and not parsed.fragment and "?" not in value and "#" not in value
            and port is None and parsed.netloc == parsed.hostname and parsed.hostname == parsed.hostname.lower()
            and not any(p in (".", "..") for p in parsed.path.split("/")),
            "OIDC_URL_REJECTED")
    return parsed


PRIVATE_PROXY_NETWORKS = tuple(
    ipaddress.ip_network(value) for value in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7")
)


def validate_cidrs(values, *, private_proxy_subnets=False):
    invalid = "PROXY_CIDRS_REJECTED" if private_proxy_subnets else "EXACT_HOST_CIDRS_REQUIRED"
    require(isinstance(values, list) and 0 < len(values) <= 16, invalid)
    result = []
    for value in values:
        require(isinstance(value, str) and "/" in value, invalid)
        try:
            network = ipaddress.ip_network(value, strict=True)
        except ValueError:
            raise Rejected(invalid) from None
        allowed = network.prefixlen == network.max_prefixlen or private_proxy_subnets and any(
            network.version == private.version and network.subnet_of(private) for private in PRIVATE_PROXY_NETWORKS
        )
        require(allowed and str(network) == value
                and not network.network_address.is_unspecified
                and not network.network_address.is_multicast
                and not network.network_address.is_loopback, invalid)
        result.append(value)
    require(len(set(result)) == len(result), "DUPLICATE_HOST_CIDR")
    return result


def validate(profile):
    require(isinstance(profile, dict), "PROFILE_FIELDS_REJECTED")
    optional = tuple(key for key in ("model_provider", "login_origins", "maintenance_channel") if key in profile)
    exact_keys(profile, ("version", "identity", "public_tls", *optional))
    require(type(profile["version"]) is int and profile["version"] == 1, "PROFILE_VERSION_REJECTED")
    require(profile.get("model_provider", "configured") in ("configured", "deferred"), "MODEL_PROVIDER_MODE_REJECTED")
    require(type(profile.get("maintenance_channel", False)) is bool, "MAINTENANCE_CHANNEL_FLAG_REJECTED")
    if "login_origins" in profile:
        origins = profile["login_origins"]
        require(isinstance(origins, list) and 1 <= len(origins) <= 8, "LOGIN_ORIGINS_REJECTED")
        for value in origins:
            parsed = https_endpoint(value)
            host = parsed.hostname
            require(value == "https://" + host and len(host) <= 253 and all(
                re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", label)
                for label in host.split(".")) and not host.split(".")[-1].isdigit(), "LOGIN_ORIGIN_REJECTED")
        require(len(set(origins)) == len(origins), "LOGIN_ORIGIN_DUPLICATE")
    identity = profile["identity"]
    require(isinstance(identity, dict), "IDENTITY_MODE_REJECTED")
    if identity.get("mode") == "bundled":
        exact_keys(identity, ("mode",))
    else:
        endpoints = ("authorization_url", "token_url")
        if "end_session_url" in identity:
            endpoints += ("end_session_url",)
        exact_keys(identity, ("mode", "issuer", "jwks_url", "connect_host", "endpoint_cidrs",
                              "client_id", "audience", "scope", *endpoints))
        require(len(profile.get("login_origins", [])) <= 1 or "end_session_url" in identity,
                "OIDC_LOGOUT_ENDPOINT_REQUIRED")
        require(identity["mode"] == "external", "IDENTITY_MODE_REJECTED")
        issuer, jwks = https_endpoint(identity["issuer"]), https_endpoint(identity["jwks_url"])
        require(issuer.netloc == jwks.netloc and jwks.path not in ("", "/"), "OIDC_AUTHORITY_MISMATCH")
        for key in endpoints:
            endpoint = https_endpoint(identity[key])
            require(endpoint.netloc == issuer.netloc, "OIDC_AUTHORITY_MISMATCH")
            if key == "end_session_url":
                require(endpoint.path not in ("", "/"), "OIDC_LOGOUT_ENDPOINT_REQUIRED")
        host = identity["connect_host"]
        require(isinstance(host, str) and re.fullmatch(r"[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?", host)
                and "." in host, "OIDC_CONNECT_HOST_REJECTED")
        try:
            ipaddress.ip_address(host)
        except ValueError:
            pass
        else:
            raise Rejected("OIDC_CONNECT_HOST_REJECTED")
        validate_cidrs(identity["endpoint_cidrs"])
        require(isinstance(identity["client_id"], str) and
                re.fullmatch(r"[A-Za-z0-9_.-]{1,128}", identity["client_id"]), "OIDC_CLIENT_REJECTED")
        # Audience принадлежит общему контракту приложения, не произвольному IdP.
        require(identity["audience"] == "kodex-control-api", "OIDC_AUDIENCE_REJECTED")
        scope = identity["scope"]
        require(isinstance(scope, str) and re.fullmatch(r"[A-Za-z0-9_.: -]{1,256}", scope)
                and "openid" in scope.split() and scope == " ".join(scope.split())
                and len(scope.split()) == len(set(scope.split())),
                "OIDC_SCOPE_REJECTED")
    tls = profile["public_tls"]
    require(isinstance(tls, dict), "PUBLIC_TLS_MODE_REJECTED")
    if tls.get("mode") == "managed":
        exact_keys(tls, ("mode",))
    else:
        keys = ("mode", "trusted_proxy_cidrs")
        exact_keys(tls, keys + ("ingress",) if "ingress" in tls else keys)
        require(tls["mode"] == "external", "PUBLIC_TLS_MODE_REJECTED")
        validate_cidrs(tls["trusted_proxy_cidrs"], private_proxy_subnets=True)
        if "ingress" in tls:
            ingress = tls["ingress"]
            exact_keys(ingress, ("controller_kind", "entrypoint_port", "proxy_protocol_trusted_cidrs"))
            require(ingress["controller_kind"] in ("Deployment", "DaemonSet"), "PROXY_CONTROLLER_KIND_REJECTED")
            require(type(ingress["entrypoint_port"]) is int and 1 <= ingress["entrypoint_port"] <= 65535,
                    "PROXY_ENTRYPOINT_PORT_REJECTED")
            transport = ingress["proxy_protocol_trusted_cidrs"]
            require(isinstance(transport, list), "PROXY_TRANSPORT_CIDRS_REJECTED")
            if transport:
                validate_cidrs(transport)
    return copy.deepcopy(profile)


def fingerprint(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def load_profile(path):
    """Читает ограниченный профиль без повторяющихся имён полей."""
    with Path(path).open("rb") as stream:
        raw = stream.read(32769)
    return parse_profile(raw)


def parse_profile(raw):
    """Проверяет те же байты из файла или редактора до использования полей."""
    require(len(raw) <= 32768, "PROFILE_SIZE_REJECTED")

    return validate(json.loads(raw, object_pairs_hook=unique_object))


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "DUPLICATE_PROFILE_FIELD")
        result[key] = value
    return result


def transform(resources, profile, public_host):
    """Преобразует новый release render; не служит live patch или сменой режима.

    Внешние endpoints остаются HTTPS, внутренние transport и secret refs сохраняются.
    Повторный запуск получает исходный render и даёт тот же результат.
    """
    profile = validate(profile)
    require(isinstance(resources, list) and all(isinstance(r, dict) for r in resources), "RENDER_REJECTED")
    require(isinstance(public_host, str) and
            re.fullmatch(r"[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?", public_host)
            and "." in public_host, "PUBLIC_HOST_REJECTED")
    result = copy.deepcopy(resources)
    identity = profile["identity"]
    primary = "https://" + public_host
    origins = profile.get("login_origins", [primary])
    require(origins[0] == primary, "PRIMARY_LOGIN_ORIGIN_MISMATCH")
    multi_origin = len(origins) > 1
    external_identity = identity["mode"] == "external"
    routes = [r for r in result if r.get("kind") == "Ingress" and
              r.get("metadata", {}).get("name") in
              ("staff-control-center", "staff-control-center-api", "staff-control-center-public-assets")]
    require(len(routes) == 3 and len({r["metadata"]["name"] for r in routes}) == 3, "FRONTEND_ROUTES_REQUIRED")
    for route in routes:
        require(route["metadata"].get("namespace") == "kodex-system" and
                len(route.get("spec", {}).get("rules", [])) == 1 and
                route["spec"]["rules"][0].get("host") == public_host, "PUBLIC_HOST_MISMATCH")
    if external_identity:
        # Разрешается только замена двух exact OIDC egress edges, не общая сеть.
        policies = [r for r in result if r.get("kind") == "NetworkPolicy" and
                    r["metadata"]["name"] in ("control-plane-exact-runtime-paths", "control-api-gateway-exact-runtime-paths")]
        require(len(policies) == 2, "OIDC_POLICY_SET_REJECTED")
        for policy in policies:
            matches = [edge for edge in policy["spec"]["egress"] if any(
                peer.get("podSelector", {}).get("matchLabels", {}).get("app.kubernetes.io/component")
                in ("identity-provider", "__KODEX_OIDC_POD_COMPONENT__") for peer in edge.get("to", []))]
            require(len(matches) == 1, "OIDC_POLICY_EDGE_REJECTED")
            matches[0].clear()
            matches[0].update(to=[{"ipBlock": {"cidr": c}} for c in identity["endpoint_cidrs"]],
                              ports=[{"protocol": "TCP", "port": 443}])
    if external_identity or multi_origin:
        gateways = [r for r in result if r.get("kind") == "Deployment" and
                    r["metadata"]["name"] == "control-api-gateway" and r["metadata"].get("namespace") == "kodex-system"]
        require(len(gateways) == 1, "OIDC_GATEWAY_REQUIRED")
        containers = [c for c in gateways[0]["spec"]["template"]["spec"]["containers"] if c["name"] == "control-api-gateway"]
        require(len(containers) == 1, "OIDC_GATEWAY_CONTAINER_REQUIRED")
        additions = {
            "CONTROL_API_GATEWAY_OIDC_BROWSER_CLIENT_ID": identity["client_id"],
            "CONTROL_API_GATEWAY_OIDC_AUTHORIZATION_URL": identity["authorization_url"],
            "CONTROL_API_GATEWAY_OIDC_TOKEN_URL": identity["token_url"],
            "CONTROL_API_GATEWAY_OIDC_BROWSER_SCOPE": identity["scope"],
        } if external_identity else {}
        env = containers[0].setdefault("env", [])
        if multi_origin:
            allowed = [entry for entry in env if entry.get("name") == "CONTROL_API_GATEWAY_ALLOWED_ORIGINS"]
            require(len(allowed) == 1, "OIDC_ORIGIN_ALLOWLIST_REQUIRED")
            allowed[0].pop("valueFrom", None)
            allowed[0]["value"] = ",".join(origins)
            additions["CONTROL_API_GATEWAY_OIDC_ADDITIONAL_BROWSER_ORIGINS"] = ",".join(origins[1:])
        require(not any(e.get("name") in additions for e in env), "OIDC_GATEWAY_CONFIG_COLLISION")
        env.extend({"name": name, "value": value} for name, value in additions.items())
        # Direct PKCE browser OIDC не зависит от bundled OAuth2 Proxy.
        for route in routes:
            route["metadata"].setdefault("annotations", {}).pop(
                "traefik.ingress.kubernetes.io/router.middlewares", None)
            if multi_origin:
                rule = route["spec"]["rules"][0]
                route["spec"]["rules"] = [{**copy.deepcopy(rule), "host": urlsplit(origin).hostname}
                                         for origin in origins]
                if profile["public_tls"]["mode"] == "managed":
                    tls = route["spec"]["tls"]
                    require(len(tls) == 1 and tls[0]["hosts"] == [public_host], "PUBLIC_ROUTE_TLS_HOST_REJECTED")
                    tls[0]["hosts"] = [urlsplit(origin).hostname for origin in origins]
        runtime = [r for r in result if r.get("kind") == "ConfigMap" and
                   "runtime-config.json" in r.get("data", {}) and
                   r["metadata"]["name"].startswith("staff-control-center-runtime")]
        require(len(runtime) == 1, "FRONTEND_RUNTIME_REQUIRED")
        cm = runtime[0]
        config = json.loads(cm["data"]["runtime-config.json"])
        if external_identity:
            config["oidc"].update(authority=identity["issuer"], clientId=identity["client_id"], scope=identity["scope"])
        if multi_origin:
            config["oidc"]["endSessionUrl"] = (identity["end_session_url"] if external_identity
                                               else config["oidc"]["authority"] + "/protocol/openid-connect/logout")
        config.pop("revision", None)
        config["revision"] = fingerprint(config)
        cm["data"]["runtime-config.json"] = json.dumps(config, separators=(",", ":")) + "\n"
        readiness = json.loads(cm["data"]["readiness.json"])
        readiness["runtimeConfigRevision"] = config["revision"]
        cm["data"]["readiness.json"] = json.dumps(readiness, separators=(",", ":")) + "\n"
        old_name = cm["metadata"]["name"]
        new_name = "staff-control-center-runtime-profile-" + fingerprint(cm["data"])[:16]
        cm["metadata"]["name"] = new_name
        cm["immutable"] = True
        references = 0
        for resource in result:
            if resource.get("kind") == "Deployment" and resource["metadata"]["name"] == "staff-control-center":
                for volume in resource["spec"]["template"]["spec"].get("volumes", []):
                    if volume.get("configMap", {}).get("name") == old_name:
                        volume["configMap"]["name"] = new_name
                        references += 1
        require(references == 1, "FRONTEND_RUNTIME_REFERENCE_REJECTED")
    if multi_origin or profile["public_tls"]["mode"] == "external":
        certs = [r for r in result if r.get("kind") == "Certificate" and
                 r["metadata"]["name"] == "staff-control-center-public"]
        require(len(certs) == 1 and certs[0]["metadata"].get("namespace") == "kodex-system",
                "PUBLIC_CERTIFICATE_SET_REJECTED")
        if multi_origin and profile["public_tls"]["mode"] == "managed":
            require(certs[0]["spec"]["dnsNames"] == [public_host], "PUBLIC_CERTIFICATE_HOST_REJECTED")
            certs[0]["spec"]["dnsNames"] = [urlsplit(origin).hostname for origin in origins]
    if profile["public_tls"]["mode"] == "external":
        result.remove(certs[0])
        proxies = profile["public_tls"]["trusted_proxy_cidrs"]
        forwarded_headers = {"X-Forwarded-Proto": "https"}
        # Второй адрес берётся из точного Host маршрута, без доверия входному X-Forwarded-Host.
        forwarded_headers["X-Forwarded-Host"] = "" if multi_origin else public_host
        for name, spec in (
            ("external-proxy-source", {"ipAllowList": {"sourceRange": proxies}}),
            ("external-proxy-origin", {"headers": {"customRequestHeaders": forwarded_headers}}),
        ):
            require(not any(r.get("kind") == "Middleware" and r["metadata"]["name"] == name
                            for r in result), "PROXY_MIDDLEWARE_COLLISION")
            result.append({"apiVersion": "traefik.io/v1alpha1", "kind": "Middleware",
                           "metadata": {"name": name, "namespace": "kodex-system",
                                        "labels": {"app.kubernetes.io/part-of": "kodex"}}, "spec": spec})
        for route in routes:
            annotations = route["metadata"].setdefault("annotations", {})
            require(annotations.get("traefik.ingress.kubernetes.io/router.tls") == "true",
                    "PUBLIC_ROUTE_TLS_PREDECESSOR_REJECTED")
            annotations.pop("traefik.ingress.kubernetes.io/router.tls")
            annotations["traefik.ingress.kubernetes.io/router.entrypoints"] = "web"
            previous = annotations.get("traefik.ingress.kubernetes.io/router.middlewares")
            chain = "kodex-system-external-proxy-source@kubernetescrd,kodex-system-external-proxy-origin@kubernetescrd"
            annotations["traefik.ingress.kubernetes.io/router.middlewares"] = chain + ("," + previous if previous else "")
            route["spec"].pop("tls", None)
    if profile.get("maintenance_channel"):
        import maintenance_channel
        require(not multi_origin and not external_identity and profile["public_tls"]["mode"] == "managed",
                "MAINTENANCE_CHANNEL_BUNDLED_SSO_REQUIRED")
        try:
            maintenance_channel.attach(result)
        except (ValueError, KeyError, TypeError, IndexError, OSError, subprocess.SubprocessError):
            raise Rejected("MAINTENANCE_CHANNEL_PROFILE_MISMATCH") from None
    require(not any(r.get("kind") == "ConfigMap" and r["metadata"]["name"] == "kodex-installation-profile"
                    for r in result), "INSTALLATION_PROFILE_COLLISION")
    result.append({"apiVersion": "v1", "kind": "ConfigMap", "metadata": {
        "name": "kodex-installation-profile", "namespace": "kodex-system",
        "labels": {"app.kubernetes.io/part-of": "kodex", "app.kubernetes.io/managed-by": "kodex-install"}},
        "data": {"profile.json": json.dumps(profile, sort_keys=True, separators=(",", ":")),
                 "profile.sha256": fingerprint(profile)}})
    return result


def read_render_profile(resources):
    matches = [r for r in resources if r.get("kind") == "ConfigMap" and
               r.get("metadata", {}).get("name") == "kodex-installation-profile"]
    require(len(matches) == 1 and matches[0]["metadata"].get("namespace") == "kodex-system",
            "INSTALLATION_PROFILE_REQUIRED")
    data = matches[0]["data"]
    require(set(data) == {"profile.json", "profile.sha256", "source.sha", "release-lock.sha256", "schema-heads.json"},
            "INSTALLATION_PINS_REQUIRED")
    require(re.fullmatch(r"[a-f0-9]{40}", data["source.sha"]) and
            re.fullmatch(r"[a-f0-9]{64}", data["release-lock.sha256"]), "INSTALLATION_PINS_REJECTED")
    heads = json.loads(data["schema-heads.json"])
    require(isinstance(heads, dict) and set(heads) == {"control-plane", "internal-rpc-authority", "email-bridge"}
            and all(type(v) is int and v > 0 for v in heads.values()), "SCHEMA_PIN_SET_REJECTED")
    profile = validate(json.loads(matches[0]["data"]["profile.json"]))
    require(fingerprint(profile) == matches[0]["data"].get("profile.sha256"), "INSTALLATION_PROFILE_DRIFT")
    return profile


def verify_proxy_controller(deployment, profile):
    """Read-only проверка выделенного Traefik; общий controller не изменяется."""
    tls = validate(profile)["public_tls"]
    require(tls["mode"] == "external", "EXTERNAL_PROXY_PROFILE_REQUIRED")
    ingress = tls.get("ingress", {})
    require(deployment.get("kind") == ingress.get("controller_kind", "Deployment"), "PROXY_CONTROLLER_REQUIRED")
    containers = deployment["spec"]["template"]["spec"]["containers"]
    controllers = [c for c in containers if c.get("name") == "traefik"]
    require(len(controllers) == 1, "EXACT_TRAEFIK_CONTAINER_REQUIRED")
    controller = controllers[0]
    require(controller.get("command", []) in ([], ["traefik"], ["/usr/local/bin/traefik"]),
            "AMBIGUOUS_TRAEFIK_COMMAND")
    require(not any(e.get("name", "").startswith("TRAEFIK_") for e in controller.get("env", []))
            and not controller.get("envFrom"), "AMBIGUOUS_TRAEFIK_CONFIGURATION")
    options = {}
    for raw in controller.get("args", []):
        require(isinstance(raw, str) and raw.startswith("--"), "TRAEFIK_ARGUMENT_REJECTED")
        key, _, value = raw[2:].partition("=")
        key = key.lower()
        require(key not in options, "DUPLICATE_TRAEFIK_OPTION")
        options[key] = value
    require("configfile" not in options, "AMBIGUOUS_TRAEFIK_CONFIGURATION")
    port = ingress.get("entrypoint_port", 80)
    require(options.get("entrypoints.web.address") in (":"+str(port),":"+str(port)+"/tcp"), "HTTP_ENTRYPOINT_PORT_REQUIRED")
    transport = ingress.get("proxy_protocol_trusted_cidrs", [])
    for key in options:
        if key.startswith("entrypoints.web.proxyprotocol"):
            require(transport and key in ("entrypoints.web.proxyprotocol.trustedips","entrypoints.web.proxyprotocol.insecure"),
                    "PROXY_TRANSPORT_REJECTED")
    require(options.get("entrypoints.web.proxyprotocol.insecure","false")=="false","INSECURE_PROXY_PROTOCOL_REJECTED")
    actual_transport = options.get("entrypoints.web.proxyprotocol.trustedips","")
    require(set(validate_cidrs(actual_transport.split(",")) if actual_transport else [])==set(transport),
            "PROXY_TRANSPORT_CONFIG_DRIFT")
    for key, value in options.items():
        if key.startswith("entrypoints.web."):
            require("redirections" not in key, "PROXY_ENTRYPOINT_REJECTED")
            if key.endswith("forwardedheaders.insecure"):
                require(value == "false", "INSECURE_FORWARDED_HEADERS_REJECTED")
    trusted = options.get("entrypoints.web.forwardedheaders.trustedips", "").split(",")
    require(set(validate_cidrs(trusted, private_proxy_subnets=True)) == set(tls["trusted_proxy_cidrs"]),
            "TRUSTED_PROXY_CONFIG_DRIFT")
    status = deployment.get("status", {})
    desired = proxy_replica_count(deployment)
    if deployment["kind"] == "DaemonSet":
        fields = ("desiredNumberScheduled", "currentNumberScheduled", "updatedNumberScheduled", "numberReady", "numberAvailable")
        unavailable = "numberUnavailable"
    else:
        fields = ("replicas", "updatedReplicas", "readyReplicas", "availableReplicas")
        unavailable = "unavailableReplicas"
    require(type(desired) is int and desired >= 1 and
            status.get("observedGeneration", 0) >= deployment.get("metadata", {}).get("generation", 1) and
            all(status.get(field, 0) == desired for field in fields) and
            status.get(unavailable, 0) == 0 and status.get("numberMisscheduled", 0) == 0, "PROXY_CONTROLLER_NOT_READY")


def proxy_replica_count(controller):
    """Желаемый serving состав берётся из controller, а не из числа найденных Pod."""
    if controller.get("kind") == "DaemonSet":
        return controller.get("status", {}).get("desiredNumberScheduled", 0)
    return controller["spec"].get("replicas", 1)


def verify_proxy_pods(deployment, pods, replica_sets, service, slices, profile=None):
    """Проверяется реально обслуживающий состав, а не только новый Deployment spec."""
    desired = proxy_replica_count(deployment)
    port = validate(profile)["public_tls"].get("ingress", {}).get("entrypoint_port", 80) if profile else 80
    uid = deployment["metadata"]["uid"]
    current = deployment["spec"]["template"]["spec"]["containers"]
    selectors = service.get("spec", {}).get("selector", {})
    require(selectors and all(deployment["spec"]["template"]["metadata"]["labels"].get(k) == v
                              for k, v in selectors.items()), "PROXY_SERVICE_SELECTOR_REJECTED")
    web_ports = [p for p in service["spec"].get("ports", []) if p.get("port") == 80 and p.get("protocol", "TCP") == "TCP"]
    require(len(web_ports) == 1, "PROXY_SERVICE_HTTP_80_REQUIRED")
    target = web_ports[0].get("targetPort", 80)
    traefik = [c for c in current if c.get("name") == "traefik"]
    require(len(traefik) == 1 and (type(target) is int and target == port or
            isinstance(target, str) and any(p.get("name") == target and p.get("containerPort") == port and
                p.get("protocol", "TCP") == "TCP" for p in traefik[0].get("ports", []))),
            "PROXY_SERVICE_TARGET_PORT_REJECTED")
    require(len(pods) == desired, "PROXY_SERVING_POD_SET_REJECTED")
    rs_uids = {r["metadata"]["uid"] for r in replica_sets if any(
        o.get("uid") == uid and o.get("kind") == "Deployment" and o.get("controller") is True
        for o in r["metadata"].get("ownerReferences", []))}
    pod_uids = set()
    for pod in pods:
        require(not pod["metadata"].get("deletionTimestamp") and pod.get("status", {}).get("phase") == "Running"
                and any(c.get("type") == "Ready" and c.get("status") == "True" for c in pod["status"].get("conditions", []))
                and any(((o.get("kind") == "ReplicaSet" and o.get("uid") in rs_uids and deployment.get("kind","Deployment")=="Deployment") or
                         (o.get("kind")=="DaemonSet" and o.get("uid")==uid and deployment.get("kind")=="DaemonSet"))and o.get("controller") is True
                        for o in pod["metadata"].get("ownerReferences", [])), "PROXY_POD_OWNER_OR_READINESS_REJECTED")
        actual = pod["spec"]["containers"]
        require(len(actual) == len(current), "PROXY_POD_CONFIG_DRIFT")
        for expected, live in zip(current, actual):
            require(all(live.get(k, []) == expected.get(k, []) for k in ("name", "image", "command", "args", "env", "envFrom")),
                    "PROXY_POD_CONFIG_DRIFT")
        pod_uids.add(pod["metadata"]["uid"])
    endpoints = set()
    for group in slices:
        require(group["metadata"].get("labels", {}).get("kubernetes.io/service-name") == service["metadata"]["name"],
                "PROXY_ENDPOINT_SERVICE_DRIFT")
        mapped = [p for p in group.get("ports", []) if p.get("name") == web_ports[0].get("name")]
        require(len(mapped) == 1 and mapped[0].get("port") == port and mapped[0].get("protocol", "TCP") == "TCP",
                "PROXY_ENDPOINT_PORT_REJECTED")
        for endpoint in group.get("endpoints", []):
            ref = endpoint.get("targetRef", {})
            require(endpoint.get("conditions", {}).get("ready") is True and
                    ref.get("kind") == "Pod" and ref.get("uid") in pod_uids, "PROXY_ENDPOINT_POD_DRIFT")
            endpoints.add(ref["uid"])
    require(endpoints == pod_uids and endpoints, "PROXY_ENDPOINT_SET_DRIFT")


def render_profile(resources, profile, public_host, lock_bytes):
    """Привязывает результат к тем же байтам ведомости, из которых прочитаны версии схем."""
    lock = json.loads(lock_bytes, object_pairs_hook=unique_object)
    require(isinstance(lock, dict) and isinstance(lock.get("schema_heads"), dict) and
            set(lock["schema_heads"]) == {"control-plane", "internal-rpc-authority", "email-bridge"} and
            all(type(v) is int and v > 0 for v in lock["schema_heads"].values()), "SCHEMA_PIN_SET_REJECTED")
    require(lock.get("profile") == "web-only", INSTALL_TARGET_PROFILE_REJECTED)
    # Проверяем исходники до исключения служб и окончательный набор с добавленными ресурсами.
    require_web_only_target(resources, rejection=INSTALL_TARGET_PROFILE_REJECTED)
    result = transform(resources, profile, public_host)
    require_web_only_target(result, rejection=INSTALL_TARGET_PROFILE_REJECTED)
    result[-1]["data"]["source.sha"] = lock["source_sha"]
    result[-1]["data"]["schema-heads.json"] = json.dumps(lock["schema_heads"], sort_keys=True)
    result[-1]["data"]["release-lock.sha256"] = hashlib.sha256(lock_bytes).hexdigest()
    read_render_profile(result)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("validate", "render"))
    parser.add_argument("--profile", required=True)
    parser.add_argument("--input")
    parser.add_argument("--output")
    parser.add_argument("--public-host")
    parser.add_argument("--release-lock")
    args = parser.parse_args()
    try:
        profile = load_profile(args.profile)
        if args.command == "render":
            import yaml
            require(args.input and args.output and args.public_host, "RENDER_ARGUMENTS_REQUIRED")
            resources = list(filter(None, safe_render_documents(Path(args.input).read_text())))
            require(args.release_lock, "RELEASE_LOCK_REQUIRED")
            result = render_profile(resources, profile, args.public_host, Path(args.release_lock).read_bytes())
            Path(args.output).write_text(yaml.safe_dump_all(result, sort_keys=False))
    except (Rejected, OSError, ValueError, KeyError, TypeError):
        raise SystemExit("Deployment profile rejected") from None


if __name__ == "__main__":
    main()
