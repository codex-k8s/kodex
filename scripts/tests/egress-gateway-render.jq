# Проверяем полные множества ресурсов после Kustomize. Отсутствие профиля,
# дополнительный порт или второй получатель реквизитов являются ошибкой.
def resource($kind; $name):
  [.[] | select(.kind == $kind and .metadata.namespace == "kodex-system" and .metadata.name == $name)] |
  if length == 1 then .[0].spec else error("Expected one " + $kind + "/" + $name) end;

def labels($name; $component):
  {"app.kubernetes.io/name": $name} +
  (if $component then {"app.kubernetes.io/component": $component} else {} end);
def peer($namespace; $name; $component):
  {namespaceSelector: {matchLabels: {"kubernetes.io/metadata.name": $namespace}},
   podSelector: {matchLabels: labels($name; $component)}};
def system($name; $component): peer("kodex-system"; $name; $component);
def allow($port; $peers): {ports: [{protocol:"TCP",port:$port}],from:$peers};
def sortedIngress: map(.from |= sort) | sort_by(.ports[0].port);
def servicePort($name; $port): {protocol:"TCP", name:$name, port:$port, targetPort:$name};

resource("Deployment";"egress-gateway").template.spec as $pod |
$pod.containers[0] as $container |
resource("Service";"egress-gateway") as $main |
resource("Service";"egress-gateway-openapi") as $openapi |
resource("Service";"egress-gateway-technical") as $technical |
resource("NetworkPolicy";"egress-gateway-exact-runtime-paths") as $policy |
labels("egress-gateway";"platform-egress") as $selector |
system("interaction-gateway";"interaction-adapter") as $interaction |
system("integration-gateway";"integration-worker") as $integration |
[
  allow(8080; [system("secret-broker";"secret-broker"), $integration,
               system("release-artifact-materializer";"release-bootstrap")]),
  allow(8081; [system("stt-tts-service";"internal-service")]),
  allow(8082; [system("email-bridge";null)]),
  allow(8083; [$integration]),
  allow(8084; [(peer("kodex-runtime";"agent-runner";"role-runtime") |
               .podSelector.matchLabels["runtime.kodex.dev/managed"] = "true")]),
  (allow(8086; [$interaction]) | .ports += [{protocol:"TCP",port:8088}]),
  allow(8087; [system("runtime-controller";"internal-controller")]),
  allow(8089; [system("secret-broker";"secret-broker")]),
  allow(9090; [peer("observability";"prometheus";null)])
] as $expectedIngress |
[
  servicePort("connect";8080),servicePort("stt-connect";8081),
  servicePort("mail-connect";8082),servicePort("runtime-connect";8084),
  servicePort("tg-connect";8086),servicePort("web-read-tls";8087),servicePort("model-connect";8089)
] as $mainPorts |
# Два разных policy.json должны оба ссылаться на свои immutable ConfigMap.
([.[] | select(.kind=="ConfigMap" and .immutable==true and
  (.metadata.name|test("^egress-gateway-telegram-policy-[a-z0-9]+$")) and
  (.data["policy.json"] | length)>0) | .metadata.name]) as $telegram |
([.[] | select(.kind=="ConfigMap" and .data["policy.json"]!=null)] | length)==2 and
($telegram|length)==1 and
([$pod.volumes[] | select(.name=="telegram-policy") | .configMap.name]==$telegram) and
([$pod.volumes[].name]|sort)==["integration-policy","mail-policy","policy","runtime-proxy-ca","runtime-signing","telegram-policy"] and
([$container.volumeMounts[].name]|sort)==([$pod.volumes[].name]|sort) and
($pod.containers|length)==1 and ($pod.initContainers // [])==[] and
$container.name=="egress-gateway" and
$pod.securityContext.fsGroup==10001 and $pod.securityContext.runAsNonRoot==true and
$container.securityContext.runAsUser==10001 and $container.securityContext.runAsGroup==10001 and
$container.securityContext.capabilities=={"drop":["ALL"]} and
([$pod.volumes[] | select(.secret!=null)] | sort_by(.name)) == [
  {name:"runtime-proxy-ca",secret:{defaultMode:288,secretName:"runtime-egress-proxy-ca"}},
  {name:"runtime-signing",secret:{defaultMode:288,secretName:"runtime-egress-signing"}}
] and
all($pod.volumes[]; keys==["configMap","name"] or keys==["name","secret"]) and
([$container.volumeMounts[] | select(.name=="runtime-signing" or .name=="runtime-proxy-ca")] | sort_by(.name)) ==
  (["runtime-proxy-ca","runtime-signing"] | map({name:.,readOnly:true,mountPath:("/var/run/secrets/kodex/egress-gateway/"+.)})) and
([$container | .. | objects | select(has("secretKeyRef") or has("secretRef"))] == []) and
$main.selector==$selector and ($main.ports|sort)==($mainPorts|sort) and
$openapi.selector==($selector+{"kodex.dev/integration-egress-generation":"1"}) and
$openapi.ports==[servicePort("openapi-connect";8083),servicePort("chat-connect";8088)] and
$technical.selector==$selector and $technical.publishNotReadyAddresses==true and
$technical.ports==[servicePort("metrics";9090)] and
([$container.ports[] | {name,protocol,port:.containerPort}]|sort)==
  ([$main.ports[], $openapi.ports[], $technical.ports[]] | map(del(.targetPort)) | sort) and
$policy.podSelector=={matchLabels:$selector} and
($policy.ingress|sortedIngress)==($expectedIngress|sortedIngress) and
([$policy.egress[] | .ports |= sort] | sort) == ([
  {ports:[{port:53,protocol:"TCP"},{port:53,protocol:"UDP"}],
   to:[{namespaceSelector:{matchLabels:{"kubernetes.io/metadata.name":"kube-system"}},podSelector:{matchLabels:{"k8s-app":"kube-dns"}}}]},
  {ports:[{port:8443,protocol:"TCP"}],to:[peer("kube-system";"traefik";null)]},
  {ports:[{port:443,protocol:"TCP"}]},
  {ports:[{port:80,protocol:"TCP"}], to:[
    {ipBlock:{cidr:"0.0.0.0/0",except:[
      "0.0.0.0/8","10.0.0.0/8","100.64.0.0/10","127.0.0.0/8","169.254.0.0/16","172.16.0.0/12",
      "192.0.0.0/24","192.0.2.0/24","192.31.196.0/24","192.52.193.0/24","192.88.99.0/24",
      "192.168.0.0/16","192.175.48.0/24","198.18.0.0/15","198.51.100.0/24","203.0.113.0/24",
      "224.0.0.0/4","240.0.0.0/4"]}},
    {ipBlock:{cidr:"2000::/3",except:["2001::/23","2001:db8::/32","2002::/16","2620:4f:8000::/48","3fff::/20"]}}
  ]}
] | sort)
