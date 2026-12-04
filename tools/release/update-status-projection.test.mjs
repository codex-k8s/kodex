import assert from "node:assert/strict";
import test from "node:test";
import { publishUpdateStatus, updateStatusTarget } from "./update-status-projection.mjs";

const target = {
  kubeconfig: "/operator/synthetic-kubeconfig",
  context: "test-installation",
  configMapUID: "68a3a934-2b4c-44ca-856f-e11bd908088d",
};
const name = "kodex-release-update-status";
const report = {
  checkedAt: "2026-12-01T10:00:00.000Z",
  status: "SAME_SCHEMA_CANDIDATE",
  channel: "rc",
  currentTag: "v1.2.3",
  installationSHA256: "1".repeat(64),
  signerSHA256: "2".repeat(64),
  candidate: { tag: "v1.3.0-rc.2", sourceSHA: "a".repeat(40), releaseLockSHA256: "3".repeat(64) },
};

function cluster({ loseAcknowledgement = false, changeAfterRead = false } = {}) {
  const resource = {
    apiVersion: "v1", kind: "ConfigMap",
    metadata: {
      name, namespace: "kodex-system", uid: target.configMapUID, resourceVersion: "50",
    },
  };
  const calls = [];
  function request(actualTarget, args, input) {
    assert.deepEqual(actualTarget, target);
    calls.push(args[0]);
    assert.deepEqual(args.slice(1, 3), ["configmap", name]);
    if (args[0] === "get") return structuredClone(resource);
    assert.equal(args[0], "patch");
    const [uid, version, add] = JSON.parse(input);
    assert.deepEqual(uid, { op: "test", path: "/metadata/uid", value: target.configMapUID });
    assert.deepEqual(version, { op: "test", path: "/metadata/resourceVersion", value: resource.metadata.resourceVersion });
    if (changeAfterRead) throw new Error("CONFLICT");
    if (add.path === "/data") resource.data = add.value;
    else {
      assert.equal(add.path, "/data/status.json");
      resource.data["status.json"] = add.value;
    }
    resource.metadata.resourceVersion = String(Number(resource.metadata.resourceVersion) + 1);
    if (loseAcknowledgement) throw new Error("DISCONNECTED_AFTER_WRITE");
    return structuredClone(resource);
  }
  return { resource, calls, request };
}

test("проекция сверяет фактические байты и сохраняет только публичные сведения о релизе", () => {
  const fixture = cluster();
  publishUpdateStatus(report, target, fixture.request);
  const projection = JSON.parse(fixture.resource.data["status.json"]);
  assert.deepEqual(projection, {
    schema: "kodex.release-update-projection/v1",
    checkedAt: report.checkedAt,
    status: report.status,
    channel: report.channel,
    currentTag: report.currentTag,
    candidateTag: report.candidate.tag,
  });
  publishUpdateStatus(report, target, fixture.request);
  assert.deepEqual(fixture.calls, ["get", "patch", "get", "get"]);
  publishUpdateStatus({
    ...report, checkedAt: "2026-12-01T11:00:00.000Z", status: "CHECK_FAILED", candidate: null,
  }, target, fixture.request);
  assert.equal(JSON.parse(fixture.resource.data["status.json"]).candidateTag, "");
  assert.throws(() => publishUpdateStatus(report, target, fixture.request), /UPDATE_STATUS_NEWER_OBSERVATION/u);
});

test("потерянный ответ разрешается чтением без повторной записи", () => {
  const acknowledged = cluster({ loseAcknowledgement: true });
  publishUpdateStatus(report, target, acknowledged.request);
  assert.deepEqual(acknowledged.calls, ["get", "patch", "get"]);
  const conflict = cluster({ changeAfterRead: true });
  assert.throws(() => publishUpdateStatus(report, target, conflict.request), /UPDATE_STATUS_PUBLICATION_UNVERIFIED/u);
  assert.deepEqual(conflict.calls, ["get", "patch", "get"]);
});

test("чужой, удаляемый или незакреплённый объект отклоняется до записи", () => {
  for (const change of [
    { uid: "b0e27ab4-7f6a-4f4e-9fd8-69cf626a2f21" },
    { namespace: "foreign" },
    { deletionTimestamp: "2026-12-01T09:00:00.000Z" },
  ]) {
    const fixture = cluster();
    Object.assign(fixture.resource.metadata, change);
    assert.throws(() => publishUpdateStatus(report, target, fixture.request), /UPDATE_STATUS_OBJECT_MISMATCH/u);
    assert.deepEqual(fixture.calls, ["get"]);
  }
  assert.throws(() => updateStatusTarget({ ...target, kubeconfig: "relative" }), /UPDATE_STATUS_TARGET_REJECTED/u);
  assert.throws(() => updateStatusTarget({ ...target, configMapUID: "latest" }), /UPDATE_STATUS_TARGET_REJECTED/u);
});
