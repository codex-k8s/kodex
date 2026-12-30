#!/usr/bin/env node
// Только безопасный контроль CP-owned Unix scanner, вне писем и файлов агента.
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { resolve } from "node:path";
import { isDeepStrictEqual } from "node:util";
import { pathToFileURL } from "node:url";
import { withOperatorSnapshot } from "../release/portable-kubernetes-transport.mjs";

const fail = (ok, code) => { if (!ok) throw Error(code); };
const configPath = "/etc/kodex-skill-scanner/clamd.conf";
const namespace = "kodex-system";
const eicar = "X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + "EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*";

export function verifyScannerControl(clean, infected) {
  fail(clean.status === 0 && /(?:^|\n)(?:stdin|stream): OK(?:\r?\n|$)/.test(clean.stdout ?? ""), "ANTIVIRUS_CLEAN_CONTROL_FAILED");
  fail(infected.status === 1 && /(?:EICAR|Eicar)[^\r\n]* FOUND/.test(infected.stdout ?? ""), "ANTIVIRUS_EICAR_CONTROL_FAILED");
  return { clean: "PASS", eicar: "PASS" };
}

function deploymentState(get) {
  const { metadata, spec, status } = get("deployment", "control-plane");
  const count = spec?.replicas;
  const rolling = spec?.strategy?.rollingUpdate;
  fail(metadata?.uid && !metadata.deletionTimestamp && Number.isSafeInteger(metadata.generation) && metadata.generation > 0 &&
    !spec?.paused && Number.isSafeInteger(count) && count >= 2 && count <= 16 &&
    spec.strategy?.type === "RollingUpdate" && rolling?.maxUnavailable === 0 &&
    Number.isSafeInteger(rolling.maxSurge) && rolling.maxSurge > 0 && status?.observedGeneration === metadata.generation &&
    status.replicas === count && status.readyReplicas === count && status.updatedReplicas === count &&
    status.availableReplicas === count, "ANTIVIRUS_DEPLOYMENT_NOT_READY");
  return { uid: metadata.uid, generation: metadata.generation, count };
}

function ownedBy(row, kind, uid) {
  return row.metadata?.ownerReferences?.some(owner => owner.controller === true && owner.kind === kind && owner.uid === uid);
}

function scannerInstance(pod, ownerUID) {
  const status = pod.status?.containerStatuses?.find(container => container.name === "skill-scanner");
  fail(pod.metadata?.name && pod.metadata.uid && !pod.metadata.deletionTimestamp && ownedBy(pod, "ReplicaSet", ownerUID) &&
    pod.status?.phase === "Running" && pod.status.conditions?.some(condition => condition.type === "Ready" && condition.status === "True") &&
    status?.ready === true && status.containerID && status.imageID && Number.isSafeInteger(status.restartCount) && status.restartCount >= 0, "ANTIVIRUS_SCANNER_NOT_READY");
  return { name: pod.metadata.name, uid: pod.metadata.uid, containerID: status.containerID, imageID: status.imageID, restartCount: status.restartCount };
}

function scannerInstances(get, deployment) {
  const active = get("replicasets").items.filter(row => ownedBy(row, "Deployment", deployment.uid) && row.spec?.replicas !== 0);
  fail(active.length === 1 && active[0].spec?.replicas === deployment.count &&
    active[0].metadata.uid && !active[0].metadata.deletionTimestamp, "ANTIVIRUS_REPLICASET_NOT_READY");
  const ownerUID = active[0].metadata.uid;
  const pods = get("pods").items;
  fail(pods.length === deployment.count && new Set(pods.map(pod => pod.metadata?.uid)).size === deployment.count &&
    new Set(pods.map(pod => pod.metadata?.name)).size === deployment.count, "ANTIVIRUS_POD_CARDINALITY_INVALID");
  const instances = pods.map(pod => scannerInstance(pod, ownerUID)).sort((a, b) => a.name.localeCompare(b.name));
  return { ownerUID, instances };
}

export function probe(context, run) {
  fail(typeof context === "string" && /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/.test(context), "EXACT_KUBERNETES_CONTEXT_REQUIRED");
  if (!run) {
    // Список экземпляров, оба потока и последующая сверка должны обращаться
    // к одному кластеру, даже если исходный файл подключения заменён.
    const original = resolve(process.env.KUBECONFIG || resolve(homedir(), ".kube", "config"));
    return withOperatorSnapshot(original, context, snapshot => {
      const env = {...process.env, KUBECONFIG:snapshot};
      return probe(context, (binary, args, options) => spawnSync(binary, args, {...options, env}));
    });
  }
  const execute = (args, input, maxBuffer = 1 << 20) => run("kubectl", ["--context", context, "-n", namespace, ...args],
    { encoding: "utf8", input, timeout: 90000, maxBuffer, stdio: ["pipe", "pipe", "pipe"] });
  const get = (kind, name) => {
    // Завершённые Pod не участвуют в проверке; фильтруем их до ограниченного чтения ответа.
    const phase = !name && kind === "pods" ? ["--field-selector", "status.phase!=Succeeded,status.phase!=Failed"] : [];
    const args = ["get", kind, ...(name ? [name] : ["-l", "app.kubernetes.io/name=control-plane"]), ...phase, "-o", "json"];
    // В списке до 16 Pod с состоянием основных и вспомогательных контейнеров.
    const result = execute(args, undefined, kind === "pods" ? 4 << 20 : 1 << 20);
    fail(result.status === 0, "ANTIVIRUS_KUBERNETES_READ_FAILED");
    try { return JSON.parse(result.stdout); }
    catch { throw Error("ANTIVIRUS_KUBERNETES_RESPONSE_INVALID"); }
  };
  const deployment = deploymentState(get);
  const snapshot = scannerInstances(get, deployment);
  const checkDeployment = () => fail(isDeepStrictEqual(deploymentState(get), deployment), "ANTIVIRUS_DEPLOYMENT_CHANGED");
  const expected = createHash("sha256").update(readFileSync(new URL("../../deploy/k8s/base/control-plane/skill-scanner/clamd.conf", import.meta.url))).digest("hex");
  const results = [];
  for (const pod of snapshot.instances) {
    checkDeployment();
    const exec = (args, input) => execute(["exec", ...(input === undefined ? [] : ["-i"]), pod.name, "-c", "skill-scanner", "--", ...args], input);
    const hash = exec(["sha256sum", configPath]);
    fail(hash.status === 0 && hash.stdout.trim().split(/\s+/)[0] === expected, "ANTIVIRUS_CONFIGURATION_DRIFT");
    // Готовность Pod уже не доказывает свежесть загруженных сигнатур.
    const loadedVersion = () => {
      const version = exec(["clamdscan", `--config-file=${configPath}`, "--version"]);
      fail(version.status === 0 && /^ClamAV [0-9.]+\/[1-9][0-9]*\/[A-Za-z0-9 :]{20,32}\r?\n?$/.test(version.stdout),
        "ANTIVIRUS_VERSION_UNAVAILABLE");
      const stamp = version.stdout.trim().split("/")[2];
      const age = Math.floor(Date.now() / 1000) - Date.parse(stamp + " UTC") / 1000;
      fail(age <= 604800 && age >= -86400, "ANTIVIRUS_DATABASE_STALE");
      return version.stdout.trim();
    };
    const engine = loadedVersion();
    const command = ["clamdscan", `--config-file=${configPath}`, "--stream", "--no-summary", "-"];
    const controls = verifyScannerControl(exec(command, "Harmless bounded antivirus control.\n"), exec(command, eicar));
    fail(loadedVersion() === engine, "ANTIVIRUS_DATABASE_CHANGED");
    const after = get("pod", pod.name);
    fail(isDeepStrictEqual(scannerInstance(after, snapshot.ownerUID), pod), "ANTIVIRUS_INSTANCE_CHANGED");
    results.push({ pod: pod.name, podUID: pod.uid, imageID: pod.imageID,
      engine, configurationSHA256: expected, ...controls });
  }
  // Пока проверялись следующие реплики, могла смениться уже проверенная.
  fail(isDeepStrictEqual(scannerInstances(get, deployment), snapshot), "ANTIVIRUS_INSTANCE_CHANGED");
  checkDeployment();
  return { status: "PASS", scope: "live-clamd-unix-controls-only", deploymentUID: deployment.uid, results };
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  try {
    fail(process.argv.length === 4 && process.argv[2] === "--context", "USAGE_PROBE_ARTIFACT_ANTIVIRUS_CONTEXT");
    process.stdout.write(`${JSON.stringify(await probe(process.argv[3]))}\n`);
  } catch (error) {
    const code = /^[A-Z_]+$/.test(error.message) ? error.message : "ANTIVIRUS_PROBE_FAILED";
    process.stderr.write(`Artifact antivirus probe failed: ${code}\n`);
    process.exitCode = 1;
  }
}
