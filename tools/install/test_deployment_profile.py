"""Отрицательная матрица и сохранение security boundary для опционального render."""
import copy
import http.client
import ipaddress
import json
from pathlib import Path
import ssl
import subprocess
import unittest
from unittest.mock import patch

import yaml
import portable_preflight as preflight
from deployment_profile import (
    Rejected, transform, validate, verify_proxy_controller, verify_proxy_pods,
    read_render_profile, require_web_only_target, render_profile, safe_render_documents,
)

ROOT = Path(__file__).resolve().parents[2]
BUNDLED = {"version": 1, "identity": {"mode": "bundled"}, "public_tls": {"mode": "managed"}}
EXTERNAL = {"version": 1, "identity": {
    "mode": "external", "issuer": "https://id.example.invalid/auth/realms/test",
    "jwks_url": "https://id.example.invalid/auth/realms/test/protocol/openid-connect/certs",
    "connect_host": "id.example.invalid", "endpoint_cidrs": ["192.0.2.17/32"],
    "authorization_url": "https://id.example.invalid/authorize", "token_url": "https://id.example.invalid/token",
    "client_id": "test-console", "audience": "kodex-control-api", "scope": "openid profile"},
    "public_tls": {"mode": "external", "trusted_proxy_cidrs": ["192.0.2.18/32", "2001:db8::18/128"]}}


FIXTURE_RSA_MODULUS = (
    "vg-tz6UXJU26r7NUhK3-iVQOyBuAbxaXyrd9IZ-CADKiDQWRTABQ-OaXT-vqUebpYd56tJmMAB"
    "tAFO8YwLnq1fuBGzJxPmXn-"
    "5Pq0UfTb9ca1CXOpSX3urPxfcAEqnjewgKWtkOv9JK6Ed1_2ascUCwrgnJf2p8E2SJRFAFqx9X"
    "LWz6MqtT28h_oao68QR75hxRAualFT9WVB37mgr5wFCoe-Jpujs3HNJwgTf2YPOA4HkKdCcYQt"
    "OJE1_nR0adH6V_uV3du5LyHHSxX75tmbcEnAD8B_V0fz5O5pu9rXubuY3Wn-"
    "Mgg_gonZCEjQ913lB7pIfJi8Z5ujDTvSjt8Tw"
)


class ExternalIdentityPreflightTest(unittest.TestCase):
    def setUp(self):
        identity = EXTERNAL["identity"]
        self.discovery = {"issuer": identity["issuer"], "jwks_uri": identity["jwks_url"],
                          "authorization_endpoint": identity["authorization_url"],
                          "token_endpoint": identity["token_url"], "end_session_endpoint": identity["issuer"] + "/logout",
                          "code_challenge_methods_supported": ["S256"], "response_types_supported": ["code"]}
        self.jwks = {"keys": [{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "fixture",
                               "n": FIXTURE_RSA_MODULUS, "e": "AQAB"}]}
        self.address = ipaddress.ip_address("192.0.2.17")

    def test_external_identity_uses_pinned_address_and_verified_tls(self):
        with patch.object(preflight, "resolve_exact", return_value={self.address}), \
             patch.object(preflight.ssl, "create_default_context") as trust, \
             patch.object(preflight, "fetch_json", side_effect=[self.discovery, self.jwks]) as fetch:
            preflight.verify_external_identity(EXTERNAL, "/private/fixture-ca.pem")
        trust.assert_called_once_with(cafile="/private/fixture-ca.pem")
        self.assertEqual(trust.return_value.minimum_version, ssl.TLSVersion.TLSv1_3)
        self.assertEqual([call.args for call in fetch.call_args_list], [
            (EXTERNAL["identity"]["issuer"] + "/.well-known/openid-configuration", trust.return_value, self.address),
            (EXTERNAL["identity"]["jwks_url"], trust.return_value, self.address),
        ])

    def test_dependency_failures_report_closed_codes(self):
        with patch.object(preflight.subprocess, "run", side_effect=subprocess.TimeoutExpired("resolver", 10)):
            with self.assertRaisesRegex(Rejected, "^OIDC_DNS_FAILED$"):
                preflight.resolve_exact("id.example.invalid")
        with patch.object(preflight, "resolve_exact", return_value={self.address, ipaddress.ip_address("192.0.2.99")}), \
             patch.object(preflight, "fetch_json") as fetch:
            with self.assertRaisesRegex(Rejected, "^OIDC_DNS_OUTSIDE_ALLOWLIST$"):
                preflight.verify_external_identity(EXTERNAL, "/private/fixture-ca.pem")
            fetch.assert_not_called()
        with patch.object(preflight, "resolve_exact", return_value={self.address}), \
             patch.object(preflight.ssl, "create_default_context", side_effect=ssl.SSLError("raw fixture message")):
            with self.assertRaisesRegex(Rejected, "^OIDC_CA_REJECTED$"):
                preflight.verify_external_identity(EXTERNAL, "/private/fixture-ca.pem")
        failures = ((ssl.SSLCertVerificationError("raw fixture message"), "OIDC_CERTIFICATE_REJECTED"),
                    (ssl.SSLError("raw fixture message"), "OIDC_TLS_REJECTED"),
                    (TimeoutError("raw fixture message"), "OIDC_CONNECTION_UNAVAILABLE"),
                    (http.client.BadStatusLine("raw fixture message"), "OIDC_DOCUMENT_REJECTED"))
        with patch.object(preflight, "resolve_exact", return_value={self.address}), \
             patch.object(preflight.ssl, "create_default_context"):
            for error, code in failures:
                with self.subTest(code=code), patch.object(preflight, "fetch_json", side_effect=error):
                    with self.assertRaisesRegex(Rejected, f"^{code}$"):
                        preflight.verify_external_identity(EXTERNAL, "/private/fixture-ca.pem")

    def test_invalid_discovery_and_jwks_shapes_are_rejected(self):
        for discovery, jwks, code in (
            ([], self.jwks, "OIDC_DOCUMENT_REJECTED"),
            (self.discovery, [], "OIDC_DOCUMENT_REJECTED"),
            (self.discovery | {"code_challenge_methods_supported": "S256"}, self.jwks, "OIDC_PKCE_CODE_REQUIRED"),
            (self.discovery | {"response_types_supported": "code"}, self.jwks, "OIDC_PKCE_CODE_REQUIRED"),
            (self.discovery, {"keys": [17, *self.jwks["keys"]]}, "OIDC_SIGNING_KEYS_REQUIRED"),
            (self.discovery | {"issuer": "https://different.example.invalid"}, self.jwks, "OIDC_DISCOVERY_MISMATCH"),
        ):
            with self.subTest(code=code), self.assertRaisesRegex(Rejected, f"^{code}$"):
                preflight.verify_documents(EXTERNAL, discovery, jwks)

    def test_only_explicit_logout_endpoint_is_required(self):
        no_logout = {key: value for key, value in self.discovery.items() if key != "end_session_endpoint"}
        preflight.verify_documents(EXTERNAL, no_logout, self.jwks)
        with_logout = EXTERNAL | {"identity": EXTERNAL["identity"] | {
            "end_session_url": self.discovery["end_session_endpoint"],
        }}
        preflight.verify_documents(with_logout, self.discovery, self.jwks)
        with self.assertRaisesRegex(Rejected, "OIDC_ENDPOINT_CONFIG_DRIFT"):
            preflight.verify_documents(with_logout, self.discovery | {
                "end_session_endpoint": self.discovery["end_session_endpoint"] + "-other",
            }, self.jwks)


    def test_external_signing_keys_require_exact_distinct_public_material(self):
        signing = self.jwks["keys"][0]
        encryption = signing | {"kid": "encryption", "alg": "RSA-OAEP", "use": "enc"}
        rotated = signing | {"kid": "next-release"}
        preflight.verify_documents(EXTERNAL, self.discovery, {"keys": [signing, encryption, rotated]})

        for keys in (
            [{name: value for name, value in signing.items() if name != "alg"}],
            [{name: value for name, value in signing.items() if name != "use"}],
            [signing | {"n": 123}],
            [signing | {"n": "AQ"}],
            [signing | {"e": "Ag"}],
            [signing | {"e": "AQAB=="}],
            [signing | {"kid": 17}],
            [signing | {"x5u": "https://id.example.invalid/keys.pem"}],
            [signing | {"kty": "oct"}],
            [signing, encryption | {"kid": signing["kid"]}],
            [signing | {"kid": str(index)} for index in range(17)],
            [signing, rotated | {"n": "AQ"}],
        ):
            with self.subTest(case=keys), self.assertRaisesRegex(Rejected, "^OIDC_SIGNING_KEYS_REQUIRED$"):
                preflight.verify_documents(EXTERNAL, self.discovery, {"keys": keys})


class ProfileTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.renders = {}
        for profile in ("web-only",):
            result = subprocess.run(["kubectl", "kustomize", str(ROOT / "deploy/k8s/profiles" / profile)],
                                    capture_output=True, text=True, timeout=60, check=True)
            raw = result.stdout.replace("__KODEX_PUBLIC_HOST__", "app.example.invalid")
            cls.raw = raw
            cls.renders[profile] = list(filter(None, yaml.safe_load_all(raw)))

    def test_safe_render_loader_with_and_without_libyaml(self):
        def verify():
            self.assertEqual(list(filter(None, safe_render_documents(self.raw.encode()))), self.renders["web-only"])
            for invalid in ("---\nname: one\n---\ninvalid: [", "value: !!python/tuple [a, b]", "key: a\x00b"):
                with self.assertRaises(yaml.YAMLError):
                    list(safe_render_documents(invalid))
        verify()
        with patch.dict(vars(yaml)):
            vars(yaml).pop("CSafeLoader", None)
            verify()

    def test_bundled_is_unchanged_in_web_only(self):
        for resources in self.renders.values():
            before = copy.deepcopy(resources)
            self.assertEqual(transform(resources, BUNDLED, "app.example.invalid")[:-1], before)
            self.assertEqual(resources, before)

    def test_maintenance_channel_uses_the_installed_image_and_bundled_sso(self):
        for source in self.renders.values():
            resources=list(yaml.safe_load_all(self.installed_source(source)))
            profile=BUNDLED | {"maintenance_channel":True}
            rendered=transform(resources,profile,"app.example.invalid")
            channel,=[r for r in rendered if r["kind"]=="Deployment" and r["metadata"]["name"]=="control-maintenance"]
            self.assertEqual(channel["spec"]["replicas"],0)
            require_web_only_target(rendered)
            owner,=[r for r in rendered if r["kind"]=="Deployment" and r["metadata"]["name"]=="control-plane"]
            self.assertIn({"name":"CONTROL_PLANE_MAINTENANCE_CHANNEL_ENABLED","value":"true"},
                          next(c for c in owner["spec"]["template"]["spec"]["containers"] if c["name"]=="control-plane")["env"])
            with self.assertRaises(Rejected):
                transform(resources,profile | {"maintenance_channel":"true"},"app.example.invalid")

    def test_two_public_origins_share_only_the_native_gateway_routes(self):
        primary = "https://app.example.invalid"
        secondary = "https://inside.example.invalid"
        options = BUNDLED | {"login_origins": [primary, secondary], "model_provider": "deferred"}
        resources = self.renders["web-only"]
        rendered = transform(resources, options, "app.example.invalid")
        for route in [r for r in rendered if r["kind"] == "Ingress" and r["metadata"]["name"].startswith("staff-control-center")]:
            self.assertEqual([rule["host"] for rule in route["spec"]["rules"]],
                             ["app.example.invalid", "inside.example.invalid"])
            self.assertEqual(route["spec"]["tls"][0]["hosts"], ["app.example.invalid", "inside.example.invalid"])
            self.assertNotIn("traefik.ingress.kubernetes.io/router.middlewares", route["metadata"]["annotations"])
        certificate = next(r for r in rendered if r["kind"] == "Certificate"
                           and r["metadata"]["name"] == "staff-control-center-public")
        self.assertEqual(certificate["spec"]["dnsNames"], ["app.example.invalid", "inside.example.invalid"])
        gateway = next(r for r in rendered if r["kind"] == "Deployment" and r["metadata"]["name"] == "control-api-gateway")
        container = next(c for c in gateway["spec"]["template"]["spec"]["containers"] if c["name"] == "control-api-gateway")
        env = {entry["name"]: entry.get("value") for entry in container["env"]}
        self.assertEqual(env["CONTROL_API_GATEWAY_ALLOWED_ORIGINS"], primary + "," + secondary)
        self.assertEqual(env["CONTROL_API_GATEWAY_OIDC_ADDITIONAL_BROWSER_ORIGINS"], secondary)
        self.assertEqual(json.loads(rendered[-1]["data"]["profile.json"]), options)
        with self.assertRaises(Rejected):
            transform(resources, options | {"login_origins": [secondary, primary]}, "app.example.invalid")
        for alternative in ([primary, primary], [primary, secondary + "/"], [primary, "https://*.example.invalid"]):
            with self.subTest(alternative=alternative), self.assertRaises(Rejected):
                validate(options | {"login_origins": alternative})

    def test_external_proxy_keeps_the_selected_host_for_dual_origin(self):
        options = EXTERNAL | {"login_origins": ["https://app.example.invalid", "https://inside.example.invalid"]}
        with self.assertRaisesRegex(Rejected, "OIDC_LOGOUT_ENDPOINT_REQUIRED"):
            validate(options)
        end_session = "https://id.example.invalid/logout"
        options["identity"] = EXTERNAL["identity"] | {"end_session_url": end_session}
        rendered = transform(self.renders["web-only"], options, "app.example.invalid")
        middleware = next(r for r in rendered if r["kind"] == "Middleware"
                          and r["metadata"]["name"] == "external-proxy-origin")
        self.assertEqual(middleware["spec"]["headers"]["customRequestHeaders"],
                         {"X-Forwarded-Proto": "https", "X-Forwarded-Host": ""})
        config = next(r for r in rendered if r["kind"] == "ConfigMap"
                      and r["metadata"]["name"].startswith("staff-control-center-runtime-profile"))
        self.assertEqual(json.loads(config["data"]["runtime-config.json"])["oidc"]["endSessionUrl"], end_session)

    def test_modes_are_independent(self):
        for identity in (BUNDLED["identity"], EXTERNAL["identity"]):
            for tls in (BUNDLED["public_tls"], EXTERNAL["public_tls"]):
                self.assertEqual(validate({"version": 1, "identity": identity, "public_tls": tls})["identity"], identity)

    def test_external_preserves_internal_tls_and_other_resources(self):
        for resources in self.renders.values():
            before = copy.deepcopy(resources)
            rendered = transform(resources, EXTERNAL, "app.example.invalid")
            self.assertEqual(resources, before)
            by_name = {(r["kind"], r["metadata"]["name"]): r for r in rendered if r["metadata"].get("namespace") in (None, "kodex-system")}
            self.assertNotIn(("Certificate", "staff-control-center-public"), by_name)
            touched = {("Ingress", n) for n in ("staff-control-center", "staff-control-center-api", "staff-control-center-public-assets")}
            touched |= {("NetworkPolicy", n) for n in ("control-plane-exact-runtime-paths", "control-api-gateway-exact-runtime-paths")}
            touched |= {("Deployment", "staff-control-center"), ("Deployment", "control-api-gateway"), ("Certificate", "staff-control-center-public")}
            for resource in resources:
                key = (resource["kind"], resource["metadata"]["name"])
                if resource["metadata"].get("namespace") not in (None, "kodex-system"):
                    self.assertIn(resource, rendered)
                    continue
                if key not in touched and not (key[0] == "ConfigMap" and key[1].startswith("staff-control-center-runtime")):
                    self.assertEqual(by_name[key], resource)
            for name in ("control-plane-exact-runtime-paths", "control-api-gateway-exact-runtime-paths"):
                edges = by_name[("NetworkPolicy", name)]["spec"]["egress"]
                self.assertIn({"to": [{"ipBlock": {"cidr": "192.0.2.17/32"}}], "ports": [{"protocol": "TCP", "port": 443}]}, edges)
            allow = by_name[("Middleware", "external-proxy-source")]["spec"]
            self.assertEqual(allow, {"ipAllowList": {"sourceRange": EXTERNAL["public_tls"]["trusted_proxy_cidrs"]}})
            for kind, name in touched:
                if kind != "Ingress": continue
                route = by_name[(kind, name)]
                self.assertNotIn("tls", route["spec"])
                annotations = route["metadata"]["annotations"]
                self.assertEqual(annotations["traefik.ingress.kubernetes.io/router.entrypoints"], "web")
                self.assertNotIn("oauth2", annotations["traefik.ingress.kubernetes.io/router.middlewares"])
            cm = next(r for r in rendered if r["kind"] == "ConfigMap" and r["metadata"]["name"].startswith("staff-control-center-runtime-profile"))
            runtime = json.loads(cm["data"]["runtime-config.json"])
            self.assertEqual(runtime["oidc"]["clientId"], "test-console")
            self.assertEqual(json.loads(cm["data"]["readiness.json"])["runtimeConfigRevision"], runtime["revision"])
            self.assertEqual(transform(resources, EXTERNAL, "app.example.invalid"), rendered)

    def test_invalid_or_ambiguous_profiles_fail_closed(self):
        cases = []
        for key, value in [("issuer", "http://id.example.invalid"), ("issuer", "https://user:fixture@id.example.invalid/realm"),
                           ("issuer", "https://id.example.invalid/realm?x"), ("issuer", "https://id.example.invalid/a/../b"),
                           ("jwks_url", "https://elsewhere.example.invalid/jwks"), ("client_id", "x\nsecret"),
                           ("audience", "other"), ("scope", "profile"), ("scope", "openid  profile"), ("scope", " openid"), ("scope", "openid "), ("endpoint_cidrs", ["0.0.0.0/0"]),
                           ("endpoint_cidrs", ["192.0.2.0/24"]), ("endpoint_cidrs", ["127.0.0.1/32"]),
                           ("connect_host", "192.0.2.17")]:
            candidate = copy.deepcopy(EXTERNAL); candidate["identity"][key] = value; cases.append(candidate)
        for cidrs in ([], ["::/0"], ["0.0.0.0/0"], ["192.0.2.18/32"] * 2, ["::1/128"],
                      ["192.0.2.0/24"], ["172.0.0.0/8"], ["fe80::/64"], ["172.20.64.1/19"]):
            candidate = copy.deepcopy(EXTERNAL); candidate["public_tls"]["trusted_proxy_cidrs"] = cidrs; cases.append(candidate)
        candidate = copy.deepcopy(BUNDLED); candidate["identity"]["admin_password"] = "fixture"; cases.append(candidate)
        candidate = copy.deepcopy(BUNDLED); candidate["public_tls"]["mode"] = "disabled"; cases.append(candidate)
        for candidate in cases:
            with self.subTest(candidate=candidate), self.assertRaises(Rejected): validate(candidate)

    def test_external_proxy_accepts_private_subnets_only_for_forwarded_headers(self):
        profile = copy.deepcopy(EXTERNAL)
        networks = ["172.20.64.0/19", "fd00:5e:100::/64"]
        profile["public_tls"]["trusted_proxy_cidrs"] = networks
        profile["public_tls"]["ingress"] = {"controller_kind": "DaemonSet", "entrypoint_port": 8000,
                                          "proxy_protocol_trusted_cidrs": ["192.0.2.19/32"]}
        controller = {"kind": "DaemonSet", "metadata": {"generation": 2},
            "status": {"observedGeneration": 2, "desiredNumberScheduled": 1, "currentNumberScheduled": 1,
                       "updatedNumberScheduled": 1, "numberReady": 1, "numberAvailable": 1},
            "spec": {"template": {"spec": {"containers": [{"name": "traefik", "args": [
                "--entryPoints.web.address=:8000/tcp",
                "--entryPoints.web.forwardedHeaders.trustedIPs=" + ",".join(networks),
                "--entryPoints.web.proxyProtocol.trustedIPs=192.0.2.19/32"]}]}}}}
        verify_proxy_controller(controller, profile)
        rendered = transform(self.renders["web-only"], profile, "app.example.invalid")
        source = next(r for r in rendered if r["kind"] == "Middleware"
                      and r["metadata"]["name"] == "external-proxy-source")
        self.assertEqual(source["spec"]["ipAllowList"]["sourceRange"], networks)

        args = controller["spec"]["template"]["spec"]["containers"][0]["args"]
        args[1] = "--entryPoints.web.forwardedHeaders.trustedIPs=172.20.64.0/18,fd00:5e:100::/64"
        with self.assertRaisesRegex(Rejected, "TRUSTED_PROXY_CONFIG_DRIFT"):
            verify_proxy_controller(controller, profile)
        profile["public_tls"]["ingress"]["proxy_protocol_trusted_cidrs"] = networks
        with self.assertRaisesRegex(Rejected, "EXACT_HOST_CIDRS_REQUIRED"):
            validate(profile)

    def test_proxy_controller_must_match_exact_static_trust(self):
        deployment = {"kind": "Deployment", "metadata": {"generation": 2},
            "status": {"observedGeneration": 2, "availableReplicas": 1, "updatedReplicas": 1, "readyReplicas": 1, "replicas": 1},
            "spec": {"template": {"spec": {"containers": [{"name": "traefik", "args": [
                "--entryPoints.web.address=:80",
                "--entryPoints.web.forwardedHeaders.trustedIPs=192.0.2.18/32,2001:db8::18/128"]}]}}}}
        verify_proxy_controller(deployment, EXTERNAL)
        wrong = copy.deepcopy(deployment)
        wrong["spec"]["template"]["spec"]["containers"][0]["command"] = ["traefik", "--entrypoints.web.proxyprotocol.insecure=true"]
        with self.assertRaises(Rejected): verify_proxy_controller(wrong, EXTERNAL)
        for flag in ("--entryPoints.web.forwardedHeaders.insecure=true", "--configFile=/tmp/fixture",
                     "--entryPoints.web.http.redirections.entryPoint.to=websecure",
                     "--entryPoints.web.proxyProtocol.insecure=true"):
            candidate = copy.deepcopy(deployment)
            candidate["spec"]["template"]["spec"]["containers"][0]["args"].append(flag)
            with self.assertRaises(Rejected): verify_proxy_controller(candidate, EXTERNAL)
        candidate = copy.deepcopy(deployment); candidate["status"]["updatedReplicas"] = 0
        with self.assertRaises(Rejected): verify_proxy_controller(candidate, EXTERNAL)
        candidate = copy.deepcopy(deployment); candidate["status"]["availableReplicas"] = 0
        with self.assertRaises(Rejected): verify_proxy_controller(candidate, EXTERNAL)

    def test_actual_proxy_endpoints_must_serve_current_owned_pods(self):
        controller = {"metadata": {"uid": "deployment"}, "spec": {"replicas": 1, "template": {
            "metadata": {"labels": {"app": "proxy"}}, "spec": {"containers": [
                {"name": "traefik", "image": "traefik@sha256:" + "1" * 64, "args": ["--entrypoints.web.address=:80"]}]}}}}
        pod = {"metadata": {"uid": "pod", "ownerReferences": [{"kind": "ReplicaSet", "uid": "rs", "controller": True}]},
               "spec": copy.deepcopy(controller["spec"]["template"]["spec"]),
               "status": {"phase": "Running", "conditions": [{"type": "Ready", "status": "True"}]}}
        rs = {"metadata": {"uid": "rs", "ownerReferences": [{"kind": "Deployment", "uid": "deployment", "controller": True}]}}
        service = {"metadata": {"name": "proxy"}, "spec": {"selector": {"app": "proxy"}, "ports": [{"port": 80}]}}
        slices = [{"metadata": {"labels": {"kubernetes.io/service-name": "proxy"}}, "ports": [{"port": 80}], "endpoints": [
            {"conditions": {"ready": True}, "targetRef": {"kind": "Pod", "uid": "pod"}}]}]
        verify_proxy_pods(controller, [pod], [rs], service, slices)
        old = copy.deepcopy(pod); old["spec"]["containers"][0]["args"] += ["--entrypoints.web.proxyprotocol.insecure=true"]
        with self.assertRaises(Rejected): verify_proxy_pods(controller, [old], [rs], service, slices)
        foreign = copy.deepcopy(slices); foreign[0]["endpoints"][0]["targetRef"]["uid"] = "foreign"
        with self.assertRaises(Rejected): verify_proxy_pods(controller, [pod], [rs], service, foreign)
        with self.assertRaises(Rejected): verify_proxy_pods(controller, [pod], [], service, slices)
        wrong = copy.deepcopy(service); wrong["spec"]["ports"][0]["targetPort"] = 443
        with self.assertRaises(Rejected): verify_proxy_pods(controller, [pod], [rs], wrong, slices)
        wrong = copy.deepcopy(slices); wrong[0]["ports"][0]["port"] = 443
        with self.assertRaises(Rejected): verify_proxy_pods(controller, [pod], [rs], service, wrong)

    def test_daemonset_backend_and_transport_are_explicit_and_fail_closed(self):
        profile=copy.deepcopy(EXTERNAL)
        profile["public_tls"]["ingress"]={"controller_kind":"DaemonSet","entrypoint_port":8000,
            "proxy_protocol_trusted_cidrs":["192.0.2.19/32"]}
        controller={"kind":"DaemonSet","metadata":{"uid":"daemon","generation":2},
            "status":{"observedGeneration":2,"desiredNumberScheduled":2,"currentNumberScheduled":2,
                      "updatedNumberScheduled":2,"numberReady":2,"numberAvailable":2},
            "spec":{"template":{"metadata":{"labels":{"app":"proxy"}},"spec":{"containers":[{
                "name":"traefik","image":"traefik@sha256:"+"1"*64,
                "ports":[{"name":"web","containerPort":8000}],"args":["--entryPoints.web.address=:8000/tcp",
                    "--entryPoints.web.forwardedHeaders.trustedIPs=192.0.2.18/32,2001:db8::18/128",
                    "--entryPoints.web.proxyProtocol.trustedIPs=192.0.2.19/32"]}]}}}}
        verify_proxy_controller(controller,profile)
        pods=[{"metadata":{"uid":"pod"+str(i),"ownerReferences":[{"kind":"DaemonSet","uid":"daemon","controller":True}]},
            "spec":copy.deepcopy(controller["spec"]["template"]["spec"]),
            "status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}}for i in range(2)]
        service={"metadata":{"name":"proxy"},"spec":{"selector":{"app":"proxy"},
            "ports":[{"name":"web","port":80,"targetPort":"web"}]}}
        slices=[{"metadata":{"labels":{"kubernetes.io/service-name":"proxy"}},"ports":[{"name":"web","port":8000}],
            "endpoints":[{"conditions":{"ready":True},"targetRef":{"kind":"Pod","uid":p["metadata"]["uid"]}}for p in pods]}]
        verify_proxy_pods(controller,pods,[],service,slices,profile)
        with self.assertRaises(Rejected):verify_proxy_controller(controller,EXTERNAL)
        for status_key in ("updatedNumberScheduled","numberReady","numberAvailable","desiredNumberScheduled"):
            wrong=copy.deepcopy(controller);wrong["status"][status_key]=0
            with self.subTest(status_key=status_key),self.assertRaises(Rejected):verify_proxy_controller(wrong,profile)
        for flag in ("--entryPoints.web.proxyProtocol.insecure=true","--entryPoints.web.proxyProtocol=true"):
            wrong=copy.deepcopy(controller);wrong["spec"]["template"]["spec"]["containers"][0]["args"].append(flag)
            with self.subTest(flag=flag),self.assertRaises(Rejected):verify_proxy_controller(wrong,profile)
        wrong=copy.deepcopy(profile);wrong["public_tls"]["ingress"]["proxy_protocol_trusted_cidrs"]=["192.0.2.20/32"]
        with self.assertRaises(Rejected):verify_proxy_controller(controller,wrong)
        wrong=copy.deepcopy(pods);wrong[0]["metadata"]["ownerReferences"][0]["uid"]="foreign"
        with self.assertRaises(Rejected):verify_proxy_pods(controller,wrong,[],service,slices,profile)
        wrong=copy.deepcopy(pods);wrong[0]["spec"]["containers"][0]["args"]=["--entryPoints.web.proxyProtocol.insecure=true"]
        with self.assertRaises(Rejected):verify_proxy_pods(controller,wrong,[],service,slices,profile)
        wrong=copy.deepcopy(slices);wrong[0]["ports"][0]["port"]=80
        with self.assertRaises(Rejected):verify_proxy_pods(controller,pods,[],service,wrong,profile)
        for key,value in (("controller_kind","StatefulSet"),("entrypoint_port",False),("entrypoint_port",0),
                          ("proxy_protocol_trusted_cidrs",["192.0.2.0/24"]),
                          ("proxy_protocol_trusted_cidrs",["192.0.2.19/32"]*2)):
            wrong=copy.deepcopy(profile);wrong["public_tls"]["ingress"][key]=value
            with self.subTest(key=key,value=value),self.assertRaises(Rejected):validate(wrong)

    def test_render_rejects_retired_or_missing_profile_and_resource_lists(self):
        lock = {"source_sha": "a" * 40, "schema_heads": {
            "control-plane": 5, "email-bridge": 2, "internal-rpc-authority": 8}}
        resources = self.renders["web-only"]
        web = lock | {"profile": "web-only"}
        retired = "web-with-mattermost"
        job = copy.deepcopy(next(item for item in resources if item["kind"] == "Job"))
        job["spec"]["template"]["metadata"]["labels"]["kodex.dev/profile"] = retired
        for label, inputs, release in (
            ("missing", resources, lock),
            ("retired", resources, lock | {"profile": retired}),
            ("job", [*resources, job], web),
            ("list", [*resources, {"apiVersion": "v1", "kind": "List", "items": [job]}], web),
            ("typed", [*resources, {"apiVersion": "batch/v1", "kind": "JobList", "items": [job]}], web),
        ):
            with self.subTest(case=label), self.assertRaisesRegex(Rejected, "^INSTALL_TARGET_PROFILE_REJECTED$"):
                render_profile(inputs, BUNDLED, "app.example.invalid", json.dumps(release).encode())

    def test_desktop_renders_the_reviewed_inputs_only(self):
        from tempfile import TemporaryDirectory
        import portable_deployment_profile as screen
        import portable_wizard as wizard
        with TemporaryDirectory() as directory:
            home = Path(directory)
            source, lock = home / "input.yaml", home / "release.json"
            source.write_text(self.installed_source(self.renders["web-only"]))
            lock.write_text(json.dumps({"profile": "web-only", "source_sha": "a"*40, "schema_heads": {
                "control-plane": 5, "email-bridge": 2, "internal-rpc-authority": 8}}))
            config = dict(BUNDLED, maintenance_channel=True)
            fields = dict(profile=json.dumps(config), input=str(source), release=str(lock), host="app.example.invalid")
            review, _, result = screen.prepare(fields)
            self.assertIn("control-maintenance", review.summary)
            folder = home / screen.save(fields, review, directory)
            self.assertEqual((folder / "render.yaml").read_bytes(), result)
            self.assertEqual(read_render_profile(list(yaml.safe_load_all(result))), config)
            self.assertEqual(json.loads((folder / "profile.json").read_bytes()), config)
            self.assertEqual((folder / "render.yaml").stat().st_mode & 0o777, 0o600)
            lock.write_bytes(lock.read_bytes()+b" ")
            with self.assertRaisesRegex(wizard.Rejected, "CHANGED"):
                screen.save(fields, review, directory)
            self.assertEqual(len(list(home.glob("kodex-profile-*"))), 1)
            with self.assertRaises(Rejected):
                screen.prepare(dict(fields, profile='{"version":1,"version":1}'))
            with self.assertRaises(Rejected):
                screen.prepare(dict(fields, host='other.example.invalid'))

    def test_profile_is_sealed_in_render(self):
        result = transform(self.renders["web-only"], EXTERNAL, "app.example.invalid")
        result[-1]["data"].update({"source.sha": "1" * 40, "release-lock.sha256": "1" * 64,
            "schema-heads.json": json.dumps({"control-plane": 1, "internal-rpc-authority": 2, "email-bridge": 3})})
        self.assertEqual(read_render_profile(result), EXTERNAL)
        result[-1]["data"]["profile.sha256"] = "a" * 64
        with self.assertRaises(Rejected): read_render_profile(result)

    def test_missing_edges_routes_and_host_are_rejected(self):
        resources = self.renders["web-only"]
        for kind, name in [("NetworkPolicy", "control-plane-exact-runtime-paths"), ("Ingress", "staff-control-center-api")]:
            candidate = [r for r in resources if (r["kind"], r["metadata"]["name"]) != (kind, name)]
            with self.assertRaises(Rejected): transform(candidate, EXTERNAL, "app.example.invalid")
        with self.assertRaises(Rejected): transform(resources, EXTERNAL, "foreign.example.invalid")


    @staticmethod
    def installed_source(source):
        raw=yaml.safe_dump_all(source)
        for key, value in (("INGRESS_CLASS","traefik"), ("INGRESS_NAMESPACE","ingress"), ("INGRESS_POD_NAME","traefik")):
            raw=raw.replace("__KODEX_" + key + "__",value)
        return raw.replace("0"*64,"a"*64)


if __name__ == "__main__":
    unittest.main()
