# Проверяется итоговая цепочка от публичного адреса до Pod, включая профиль без внутренних сертификатов RPC.
def resource($kind; $name):
  [.[] | select(.kind == $kind and .metadata.namespace == "kodex-system" and .metadata.name == $name)] |
  if length == 1 then .[0] else error("missing or duplicate " + $kind + "/" + $name) end;
"interaction-gateway" as $app |
"interaction-gateway-hooks" as $hooks |
"interaction-gateway.kodex-system.svc.cluster.local" as $sni |
"traefik.ingress.kubernetes.io/" as $prefix |
"kodex-system-interaction-gateway-hooks@kubernetescrd" as $ref |
resource("Deployment";$app).spec.template.spec as $pod |
resource("Ingress";$hooks) as $route |
resource("Ingress";"staff-control-center-api") as $api |
resource("NetworkPolicy";"interaction-gateway-exact-runtime-paths") as $net |
resource("Service";$app) as $service |
resource("Certificate";$hooks).spec as $cert |
$cert.dnsNames == [$sni] and $cert.secretName == "interaction-gateway-hooks-tls" and
$cert.issuerRef == {name:"kodex-installation-ca",kind:"Issuer"} and $cert.usages == ["server auth"] and
resource("Certificate";"staff-control-center-ingress-client").spec.commonName == "kodex-public-ingress" and
resource("ServersTransport";$hooks).spec == {
  serverName:$sni,insecureSkipVerify:false,rootCAs:[{secret:$cert.secretName}],
  certificatesSecrets:["staff-control-center-ingress-client-tls"]
} and
resource("Middleware";$hooks).spec == {headers:{customRequestHeaders:{Authorization:"","Proxy-Authorization":"",Cookie:""}}} and
$route.spec.ingressClassName == $api.spec.ingressClassName and
$route.spec.tls == $api.spec.tls and
$route.spec.rules == [{host:$api.spec.rules[0].host,http:{paths:[
  {path:"/api/v1/hooks/",pathType:"Prefix",backend:{service:{name:$app,port:{name:"https"}}}}
]}}] and
($route.metadata.annotations |
  .[$prefix+"router.middlewares"] == $ref and .[$prefix+"router.entrypoints"] == "websecure" and
  .[$prefix+"router.tls"] == "true" and .[$prefix+"router.priority"] == "320" and
  .[$prefix+"router.observability.accesslogs"] == "false" and .[$prefix+"router.observability.tracing"] == "false") and
$service.metadata.annotations[$prefix+"service.serverstransport"] == $ref and
any($service.spec.ports[]; .name == "https" and .port == 8443 and .targetPort == "https" and .protocol == "TCP") and
$service.spec.selector == $net.spec.podSelector.matchLabels and
[$net.spec.ingress[] | select(any(.ports[]; .port==8443))] == [{
  from:[{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":$ingress_ns}},
         podSelector:{matchLabels:{"app.kubernetes.io/name":$ingress_pod}}}],
  ports:[{protocol:"TCP",port:8443}]
}] and
resource("ConfigMap";"interaction-gateway-runtime").data.INTERACTION_GATEWAY_HOOKS_LISTEN == ":8443" and
any($pod.volumes[]; .name == "hooks-tls" and .secret.secretName == $cert.secretName) and
any($pod.containers[]; .name == $app and
   any(.ports[]; .name == "https" and .containerPort == 8443 and .protocol == "TCP") and
   any(.volumeMounts[]; .name == "hooks-tls" and .mountPath == "/var/run/secrets/kodex/interaction-gateway/hooks-tls" and .readOnly) and
   any(.env[]; .name=="INTERACTION_PUBLIC_ORIGIN" and .valueFrom.configMapKeyRef == {name:"kodex-platform-endpoints",key:"publicOrigin"}))
