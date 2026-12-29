"""Публичные входы и веб-приложение на временных ресурсах для штатного планировщика."""

from base64 import b64encode
import json
from pathlib import Path
import subprocess
import tempfile

from test_portable_release_fixture import APP, NS, cluster, meta

FRONT = "staff-control-center"
DIRECTORY = Path("deploy/k8s/base") / FRONT
IDENTITY = Path("infra/public-ingress/identity-profile.json")
FILES = ("deployment.yaml", "service.yaml", "ingress.yaml", "api-ingress.yaml", "public-assets-ingress.yaml",
         "networkpolicy.yaml", "servers-transport.yaml", "security-headers.conf", "public-assets.conf")
SSO = "sso.example.test"
ISSUER = "https://" + SSO + "/realms/kodex"
PLATFORM = "platform.example.test"
IP = "10.43.1.20"
RUNTIME = "staff-control-center-runtime"
ENDPOINTS = "kodex-platform-endpoints"


def runtime(name, environment):
    config = dict(revision="d" * 64, environment=environment, apiBaseUrl="/", realtimeUrl="/api/v1", requestTimeoutMs=15000,
                  oidc=dict(authority=ISSUER, clientId="kodex-control-center", redirectUri="/auth/callback",
                            postLogoutRedirectUri="/", scope="openid kodex.owner"))
    headers = (DIRECTORY / "security-headers.conf").read_text().replace("__KODEX_OIDC_ORIGIN__", "https://" + SSO)
    data = {"runtime-config.json": json.dumps(config), "public-assets.conf": (DIRECTORY / "public-assets.conf").read_text(),
            "security-headers.conf": headers, "readiness.json": "{}"}
    return dict(kind="ConfigMap", metadata=meta(9, name), data=data)


def deployment(index, name, container, namespace=NS, replicas=2, **fields):
    pod = dict(containers=[container], **fields)
    return dict(kind="Deployment", metadata=meta(index, name, namespace),
                spec=dict(replicas=replicas, template=dict(metadata=dict(annotations={}), spec=pod)))


def proxy(control):
    host = PLATFORM if control else "grafana.example.test"
    flags = ["--provider=keycloak-oidc", "--oidc-issuer-url=" + ISSUER, "--redirect-url=https://" + host + "/oauth2/callback",
             "--cookie-secure=true", "--reverse-proxy=true", "--provider-ca-file=/oidc-provider-ca/ca.crt",
             "--whitelist-domain=" + host]
    flags += (["--allowed-role=kodex-owner"] if control else ["--allowed-group=kodex-admins", "--allowed-group=kodex-owners",
              "--allowed-group=kodex-monitoring", "--allowed-group=kodex-developers", "--whitelist-domain=" + SSO])
    app = dict(name="oauth2-proxy", args=flags, envFrom=[dict(secretRef=dict(name="oauth2-credentials"))])
    return deployment(20 if control else 21, "oauth2-control-center" if control else "oauth2-grafana",
                      app, NS if control else "observability", hostAliases=[dict(ip=IP, hostnames=[SSO])])


def backend(name):
    fields = dict(OIDC_ISSUER="oidcIssuer", OIDC_JWKS_URL="oidcJwksUrl", OIDC_CONNECT_ADDRESS="oidcConnectAddress",
                  OIDC_TLS_SERVER_NAME="oidcTlsServerName")
    if name != APP:
        fields.update(OIDC_BROWSER_ORIGIN="publicOrigin", ALLOWED_ORIGINS="publicOrigin")
    env = [dict(name="KODEX_RPC_PROFILE", value="trusted-cluster")]
    for field, key in fields.items():
        env.append(dict(name=name.replace("-", "_").upper() + "_" + field,
                        valueFrom=dict(configMapKeyRef=dict(name=ENDPOINTS, key=key))))
    return deployment(22 if name == APP else 23, name, dict(name=name, env=env))


def public():
    state = cluster("public")
    tls = "/var/run/secrets/kodex/sso/tls"
    values = dict(KC_HOSTNAME="https://" + SSO, KC_HOSTNAME_BACKCHANNEL_DYNAMIC="false", KC_PROXY_HEADERS="xforwarded",
                  KC_HTTPS_CERTIFICATE_FILE=tls + "/tls.crt", KC_HTTPS_CERTIFICATE_KEY_FILE=tls + "/tls.key",
                  KC_DB_PASSWORD="private-diagnostic")
    app = dict(name="keycloak", env=[dict(name=k, value=v) for k, v in values.items()],
               volumeMounts=[dict(name="public-tls", mountPath=tls, readOnly=True)])
    objects = state["objects"]
    objects.update({
        "configmap/" + ENDPOINTS: dict(kind="ConfigMap", metadata=meta(5, ENDPOINTS),
            data=dict(publicOrigin="https://" + PLATFORM, oidcIssuer=ISSUER, oidcJwksUrl=ISSUER + "/protocol/openid-connect/certs",
                      oidcConnectAddress="sso.identity.svc.cluster.local:443", oidcTlsServerName=SSO)),
        "deployment/sso": deployment(6, "sso", app, "identity", 1,
            volumes=[dict(name="public-tls", secret=dict(secretName="sso-public-tls", defaultMode=288))]),
        "service/sso": dict(kind="Service", metadata=meta(7, "sso", "identity"),
            spec=dict(type="ClusterIP", ports=[dict(port=443, name="https")], clusterIP=IP,
                      selector={"app.kubernetes.io/name": "sso"})),
        "deployment/" + FRONT: deployment(8, FRONT, dict(name=FRONT),
            volumes=[dict(name="runtime-config", configMap=dict(name=RUNTIME))]),
        "configmap/" + RUNTIME: runtime(RUNTIME, "staging"),
        "deployment/oauth2-control-center": proxy(True),
        "deployment/oauth2-grafana": proxy(False),
        "deployment/" + APP: backend(APP),
        "deployment/control-api-gateway": backend("control-api-gateway"),
    })
    for name, namespace, host in (("staff-control-center-public", NS, PLATFORM), ("sso-public-tls", "identity", SSO)):
        objects["certificate/" + name] = dict(apiVersion="cert-manager.io/v1", kind="Certificate",
            metadata=meta(25 if namespace == NS else 26, name, namespace),
            spec=dict(dnsNames=[host], secretName="staff-control-center-public-tls" if namespace == NS else name,
                      issuerRef=dict(kind="ClusterIssuer", name="fixture-installation-ca", group="cert-manager.io")))
    return state


def frontend():
    state = cluster("frontend")
    objects = state["objects"]

    def put(value):
        metadata = value["metadata"]
        metadata.update(meta(len(objects) + 10, metadata["name"]))
        objects[value["kind"].lower() + "/" + metadata["name"]] = value
        return value

    def load(name, selected=None):
        args = ["yq", "-o=json", "-I=0"]
        if selected:
            args += ['select(.metadata.name == "' + selected + '")']
        return put(json.loads(subprocess.check_output([*args, DIRECTORY / name], timeout=10)))

    # Манифесты из той же версии, исходное обслуживание через локальную сборку.
    deploy = load("deployment.yaml")
    deploy["metadata"]["generation"] = 1
    deploy["spec"]["replicas"] = 1
    template = deploy["spec"]["template"]
    template["metadata"]["annotations"]["untouched"] = "private-diagnostic"
    pod = template["spec"]
    env = dict(KODEX_DEV_NODE_IMAGE="source-image", KODEX_DEV_CACHE_DIR="/tmp/vite-cache",
               KODEX_DEV_PUBLIC_HOST=PLATFORM, KODEX_DEV_API_TARGET="https://control-api-gateway.kodex-system.svc:8443")
    pod["containers"][0].update(image="source-image", command=["/workspace/tools/dev/run-frontend.sh"],
        args=[], workingDir="/workspace/services/staff/control-center", env=[dict(name=k, value=v) for k, v in env.items()])
    service = load("service.yaml")
    service["metadata"].pop("annotations", None)
    service["spec"]["ports"] = [dict(name="http", port=8080, targetPort="http", protocol="TCP")]
    for name in ("ingress.yaml", "api-ingress.yaml", "public-assets-ingress.yaml"):
        spec = load(name)["spec"]
        spec["rules"][0]["host"] = PLATFORM
        spec["tls"][0]["hosts"] = [PLATFORM]
        api = name == "api-ingress.yaml"
        for path in spec["rules"][0]["http"]["paths"]:
            path["backend"]["service"] = dict(name="control-api-gateway" if api else FRONT,
                                               port=dict(name="https" if api else "http"))
    policy = load("networkpolicy.yaml", FRONT + "-ingress")
    policy["spec"]["ingress"][0] = {"from": [{
        "namespaceSelector": {"matchLabels": {"kubernetes.io/metadata.name": "kube-system"}},
        "podSelector": {"matchLabels": {"app.kubernetes.io/name": "traefik"}}}], "ports": [dict(port=8080, protocol="TCP")]}
    load("networkpolicy.yaml", FRONT + "-exact-egress")
    put(dict(kind="NetworkPolicy", metadata=dict(name="control-api-gateway-exact-runtime-paths"), spec=dict(fixture=True)))
    runtime_name = next(v["configMap"]["name"] for v in pod["volumes"] if v["name"] == "runtime-config")
    put(runtime(runtime_name, "development"))
    # В модель отдаются только открытые сертификаты. Ключ остаётся в tmpfs.
    with tempfile.TemporaryDirectory() as directory:
        certificate = Path(directory, "public.crt")
        command = ["/usr/bin/openssl", "req", "-config", "/dev/null", "-x509", "-newkey", "ec",
                   "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-subj", "/CN=fixture", "-days", "1",
                   "-addext", "subjectAltName=DNS:control-api.kodex.local,DNS:staff-control-center.kodex-system.svc.cluster.local",
                   "-keyout", Path(directory, "disposable.key"), "-out", certificate]
        subprocess.run(command, check=True, stdin=subprocess.DEVNULL, capture_output=True, timeout=15)
        state["certificate"] = b64encode(certificate.read_bytes()).decode()
    return state
