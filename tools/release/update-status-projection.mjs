import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { isAbsolute, join } from "node:path";

const configMapName = "kodex-release-update-status";
const namespace = "kodex-system";
const statusKey = "status.json";
const schema = "kodex.release-update-projection/v1";
const uidPattern = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/u;

function assertProjection(condition, code) {
  if (!condition) throw new Error(code);
}

function validTargetText(value, limit) {
  return typeof value === "string" && value.length > 0 && value.length <= limit &&
    value.trim() === value && !/[\u0000-\u001f\u007f]/u.test(value);
}

// Конфигурация закрепляет существующий объект. Выбора контекста по умолчанию нет.
export function updateStatusTarget(target) {
  assertProjection(target && !Array.isArray(target) &&
    Object.keys(target).length === 3 &&
    ["context", "kubeconfig", "configMapUID"].every((key) => Object.hasOwn(target, key)) &&
    validTargetText(target.context, 254) && validTargetText(target.kubeconfig, 4096) &&
    isAbsolute(target.kubeconfig) && typeof target.configMapUID === "string" &&
    uidPattern.test(target.configMapUID) && target.configMapUID.trim() === target.configMapUID,
  "UPDATE_STATUS_TARGET_REJECTED");
  return target;
}

function runKubectl(target, args) {
  const result = spawnSync("kubectl", [
    "--kubeconfig=" + target.kubeconfig,
    "--context=" + target.context,
    "--namespace=" + namespace,
    "--insecure-skip-tls-verify=false",
    "--request-timeout=5s",
    ...args,
  ], {
    encoding: "utf8",
    maxBuffer: 64 * 1024,
    timeout: 6500,
  });
  assertProjection(result.status === 0, "UPDATE_STATUS_CLUSTER_UNAVAILABLE");
  try {
    return JSON.parse(result.stdout);
  } catch {
    throw new Error("UPDATE_STATUS_CLUSTER_RESPONSE_REJECTED");
  }
}

function kubectlRequest(target, args, patch) {
  if (patch === undefined) return runKubectl(target, args);
  const directory = mkdtempSync(join(tmpdir(), "kodex-release-update-status-"));
  try {
    const path = join(directory, "patch.json");
    writeFileSync(path, patch, { flag: "wx", mode: 0o600 });
    return runKubectl(target, [...args, "--patch-file=" + path]);
  } finally {
    rmSync(directory, { force: true, recursive: true });
  }
}

function requireConfigMap(resource, target) {
  const metadata = resource?.metadata;
  assertProjection(resource?.apiVersion === "v1" && resource.kind === "ConfigMap" &&
    metadata?.namespace === namespace && metadata.name === configMapName &&
    metadata.uid === target.configMapUID && !metadata.deletionTimestamp &&
    validTargetText(metadata.resourceVersion, 128) && !resource.immutable &&
    !Object.keys(resource.binaryData ?? {}).length &&
    Object.keys(resource.data ?? {}).every((key) => key === statusKey),
  "UPDATE_STATUS_OBJECT_MISMATCH");
  return resource;
}

function readPreviousCheck(stored) {
  if (stored === undefined) return 0;
  try {
    const report = JSON.parse(stored);
    const date = Date.parse(report.checkedAt);
    assertProjection(report.schema === schema && Number.isFinite(date) &&
      new Date(date).toISOString() === report.checkedAt, "UPDATE_STATUS_PREIMAGE_REJECTED");
    return date;
  } catch {
    throw new Error("UPDATE_STATUS_PREIMAGE_REJECTED");
  }
}

// Публикует только безопасные поля завершённой проверки. CAS и повторное
// чтение исключают замену объекта, откат наблюдения и повтор записи при потере ACK.
export function publishUpdateStatus(report, target, request = kubectlRequest) {
  updateStatusTarget(target);
  const projected = {
    schema,
    checkedAt: report.checkedAt,
    status: report.status,
    channel: report.channel,
    currentTag: report.currentTag ?? "",
    candidateTag: report.status === "NO_NEWER_RELEASE" ? "" : (report.candidate?.tag ?? ""),
    ...(report.selectedTag ? { selectedTag: report.selectedTag } : {}),
  };
  // Строковое экранирование совпадает с encoding/json читателя проекции.
  const content = JSON.stringify(projected).replace(/[<>&\u2028\u2029]/gu,
    (character) => "\\u" + character.charCodeAt(0).toString(16).padStart(4, "0"));
  const read = () => requireConfigMap(request(target, ["get", "configmap", configMapName, "-o", "json"]), target);
  const before = read();
  const previous = before.data?.[statusKey];
  if (previous === content) return;
  assertProjection(readPreviousCheck(previous) < Date.parse(report.checkedAt), "UPDATE_STATUS_NEWER_OBSERVATION");
  const operations = [
    { op: "test", path: "/metadata/uid", value: before.metadata.uid },
    { op: "test", path: "/metadata/resourceVersion", value: before.metadata.resourceVersion },
    before.data
      ? { op: "add", path: "/data/" + statusKey, value: content }
      : { op: "add", path: "/data", value: { [statusKey]: content } },
  ];
  try {
    request(target, [
      "patch", "configmap", configMapName, "--type=json", "-o", "json",
    ], JSON.stringify(operations));
  } catch {
    // Потеря ответа не даёт права на повтор изменения.
  }
  assertProjection(read().data?.[statusKey] === content, "UPDATE_STATUS_PUBLICATION_UNVERIFIED");
}
