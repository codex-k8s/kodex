// Настоящие API, Deployment и ReplicaSet. Только готовность Pod выдаёт
// стенд вместо kubelet. Образы приложений не загружаются и не запускаются.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import { scannerReleasePlan, reconcileScannerRelease } from "../../tools/deploy/artifact-scanner-release.mjs";

const image = process.env.KODEX_SCANNER_TEST_IMAGE ?? "";
assert.match(image, /^sha256:[0-9a-f]{64}$/);
const namespace = "kodex-system";
const podLabels = {
  "app.kubernetes.io/part-of": "kodex",
  "app.kubernetes.io/name": "control-plane",
  "app.kubernetes.io/component": "internal-service",
  "kodex.dev/profile": "web-only",
  "kodex.dev/environment": "staging",
};
const selector = { "app.kubernetes.io/name": "control-plane" };
const previous = "previous-scanner";
const configVolume = "skill-scanner-config";
const deployment = {
  apiVersion: "apps/v1",
  kind: "Deployment",
  metadata: { name: "control-plane", namespace, labels: podLabels },
  spec: {
    replicas: 3,
    minReadySeconds: 3,
    strategy: { type: "RollingUpdate", rollingUpdate: { maxUnavailable: 0, maxSurge: 2 } },
    selector: { matchLabels: selector },
    template: {
      metadata: { labels: podLabels },
      spec: {
        serviceAccountName: "control-plane",
        automountServiceAccountToken: false,
        containers: [
          { name: "control-plane", image: "fixture.invalid/not-run" },
          {
            name: "skill-scanner",
            image: "fixture.invalid/not-run",
            command: ["/usr/sbin/clamd"],
            args: ["--config-file=/etc/kodex-skill-scanner/clamd.conf"],
            volumeMounts: [{ name: configVolume, mountPath: "/etc/kodex-skill-scanner", readOnly: true }],
          },
        ],
        volumes: [
          { name: configVolume, configMap: { name: previous } },
          { name: "skill-scanner-tmp", emptyDir: { sizeLimit: "128Mi" } },
        ],
      },
    },
  },
};

const docker = (args, input) => spawnSync("docker", args, { input, encoding: "utf8", timeout: 15000 });
function checked(result, operation) {
  assert.equal(result.status, 0, operation);
  return result.stdout;
}
let id;
const request = (args, input) =>
  docker(["exec", "-i", id, "kubectl", "--request-timeout=8s", "-n", namespace, ...args], input);
const kube = (args, input) => checked(request(args, input), "kubectl " + args[0]);
const get = (kind, ...names) => JSON.parse(kube(["get", kind, ...names, "-o", "json"]));
const current = () => get("deployment", "control-plane");
const pods = () => get("pods").items.filter((pod) => !pod.metadata.deletionTimestamp);
const ready = (pod) => pod.status?.conditions?.some((c) => c.type === "Ready" && c.status === "True");
const source = (pod) => pod.spec.volumes.find((v) => v.name === configVolume).configMap.name;
async function until(label, fn) {
  const end = Date.now() + 45000;
  do {
    const result = fn();
    if (result) return result;
    await sleep(350);
  } while (Date.now() < end);
  throw Error("Timeout: " + label);
}
function reportReady(pod) {
  const patch = {
    metadata: { uid: pod.metadata.uid },
    status: {
      phase: "Running",
      conditions: [{ type: "Ready", status: "True", lastTransitionTime: new Date().toISOString() }],
    },
  };
  kube(
    ["patch", "pod", pod.metadata.name, "--subresource=status", "--type=merge", "--patch-file=/dev/stdin"],
    JSON.stringify(patch),
  );
}

// Независимый клиент одновременно меняет собственный счётчик и проверяет
// каждый ответ. Это проверка API Kubernetes, без HTTP-трафика приложения.
function startLoad() {
  kube(["create", "configmap", "counter", "--from-literal=value=0"]);
  const probe = `set -eu
    k() { kubectl --request-timeout=8s -n kodex-system "$@"; }
    n=0
    trap 'touch /tmp/stopped' EXIT
    while [ ! -e /tmp/stop ] && [ "$n" -lt 240 ]; do
      n=$((n + 1))
      k patch configmap counter --type=merge -p '{"data":{"value":"'"$n"'"}}' >/dev/null
      [ "$(k get configmap counter -o jsonpath='{.data.value}')" = "$n" ]
      available=$(k get deployment control-plane -o jsonpath='{.status.availableReplicas}')
      [ "$available" -ge 3 ]
      echo "$n $available" >> /tmp/samples
    done
    touch /tmp/passed`;
  checked(docker(["exec", "-d", id, "/bin/sh", "-c", probe]), "start load");
}
function readSamples() {
  const values = checked(
    docker(["exec", id, "/bin/sh", "-c", "if [ -f /tmp/samples ]; then cat /tmp/samples; fi"]),
    "load samples",
  ).trim();
  return values ? values.split("\n").map((row) => row.split(" ").map(Number)) : [];
}
async function finishLoad() {
  checked(docker(["exec", id, "touch", "/tmp/stop"]), "stop load");
  await until("load exit", () => docker(["exec", id, "test", "-f", "/tmp/stopped"]).status === 0);
  checked(docker(["exec", id, "test", "-f", "/tmp/passed"]), "load success");
  const samples = readSamples();
  for (const [i, [sequence, available]] of samples.entries()) {
    assert.equal(sequence, i + 1);
    assert.ok(available >= 3);
  }
  assert.equal(get("configmap", "counter").data.value, String(samples.length));
  return samples.length;
}

async function scenario() {
  await until("API readiness", () => request(["get", "--raw=/readyz"]).status === 0);
  kube(["create", "namespace", namespace]);
  kube(["create", "serviceaccount", "control-plane"]);
  kube(
    ["create", "-f", "-"],
    JSON.stringify({
      apiVersion: "v1",
      kind: "ConfigMap",
      metadata: { name: previous, namespace, labels: podLabels },
      immutable: true,
      data: { "clamd.conf": "previous" },
    }),
  );
  kube(["create", "-f", "-"], JSON.stringify(deployment));
  await until("first three pods", () => {
    const initial = pods();
    return initial.length === 3 && initial;
  }).then((initial) => initial.forEach(reportReady));
  const before = await until("initial availability", () => {
    const item = current();
    return item.status.availableReplicas === 3 && item;
  });
  const data = Object.fromEntries(
    ["clamd.conf", "healthcheck.sh"].map((file) => [
      file,
      readFileSync(new URL("../../deploy/k8s/base/control-plane/skill-scanner/" + file, import.meta.url), "utf8"),
    ]),
  );
  const plan = scannerReleasePlan(before, get("configmap", previous), data);
  const target = plan.configMap.metadata.name;
  const writes = [];
  function run(phase, lost, uid) {
    return reconcileScannerRelease(
      phase,
      plan,
      current(),
      (args, input) => {
        const result = kube(args, input);
        if (args[0] !== "get") writes.push(args[0]);
        if (lost === args[0]) throw Error("ACK_LOST");
        return result;
      },
      uid,
    );
  }
  startLoad();
  await until("initial traffic", () => readSamples().length);
  assert.equal(run("readback").status, "NOT_STARTED");
  assert.throws(() => run("apply", "create"), /ACK_LOST/);
  const prepared = run("readback");
  assert.equal(prepared.status, "PREPARED");
  const uid = prepared.configMapUID;
  assert.ok(uid);
  assert.throws(() => run("apply", null, randomUUID()), /SCANNER_CONFIGMAP_DRIFT/);
  assert.throws(() => run("apply", "patch", uid), /ACK_LOST/);
  assert.equal(run("readback", null, uid).status, "RUNNING");

  // Погасить одну новую реплику до готовности. Контроллеры должны
  // сохранить все три старые и выпустить замену с новой конфигурацией.
  const next = () => pods().filter((p) => source(p) === target);
  const failed = await until("two new pods", () => {
    const list = next();
    return list.length === 2 && list[0];
  });
  kube(["delete", "pod", failed.metadata.name, "--wait=false"]);
  const recovered = await until("replacement pod", () => {
    const list = next();
    return list.length === 2 && list.every((p) => p.metadata.uid !== failed.metadata.uid) && list;
  });
  assert.equal(pods().filter((p) => ready(p) && source(p) === previous).length, 3);
  assert.equal(run("apply", null, uid).status, "RUNNING");
  const progress = readSamples().length;
  await until("traffic after pod replacement", () => readSamples().length > progress);
  recovered.forEach(reportReady);
  const last = await until("third updated pod", () => {
    const list = pods();
    assert.ok(list.filter(ready).length >= 3);
    return list.find((p) => source(p) === target && !ready(p));
  });
  reportReady(last);
  await until("rollout completion", () => run("readback", null, uid).status === "PASS");
  for (const phase of ["readback", "apply"]) assert.equal(run(phase, null, uid).status, "PASS");
  assert.deepEqual(writes, ["create", "patch"]);
  assert.equal(current().metadata.generation, before.metadata.generation + 1);
  assert.equal(get("configmap", previous).metadata.uid, plan.previous.uid);
  assert.equal(next().filter(ready).length, 3);
  const samples = await finishLoad();
  console.log("Kubernetes API load cycles:", samples);
  console.log(
    "Scanner API PASS: create and patch acknowledged by readback, failed pod replaced, 3/3 ready; kubelet simulated",
  );
}

// При прерывании тоже удалить только собственный контейнер по полному ID.
function cleanup() {
  if (id && /^[a-f0-9]{64}$/.test(id)) {
    checked(docker(["rm", "-fv", id]), "K3s cleanup");
    id = undefined;
  }
}
for (const signal of ["SIGINT", "SIGTERM"])
  process.once(signal, () => {
    cleanup();
    process.exit(1);
  });
try {
  id = checked(
    docker([
      "run",
      "-d",
      "--pull=never",
      "--network=none",
      "--name",
      "kodex-scanner-api-" + randomUUID(),
      "--cpus=1",
      "--memory=1400m",
      "--memory-swap=1400m",
      "--read-only",
      "--log-driver=none",
      ...[
        "/run",
        "/tmp",
        "/etc/rancher",
        "/var/lib/rancher/k3s:exec",
        "/var/lib/cni",
        "/var/lib/kubelet",
        "/var/log",
      ].flatMap((path) => ["--tmpfs", path]),
      "--entrypoint",
      "/bin/k3s",
      image,
      "server",
      "--disable-agent",
      "--disable=traefik,servicelb,metrics-server,coredns,local-storage",
      "--disable-helm-controller",
      "--disable-network-policy",
      "--flannel-backend=none",
      "--node-ip=127.0.0.1",
      "--bind-address=127.0.0.1",
      "--advertise-address=127.0.0.1",
    ]),
    "K3s start",
  ).trim();
  assert.match(id, /^[a-f0-9]{64}$/);
  await scenario();
} finally {
  cleanup();
}
