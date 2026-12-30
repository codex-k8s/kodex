import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { probe, verifyScannerControl } from "./probe-artifact-antivirus.mjs";

test("AV control requires real clean and positive EICAR exit statuses", () => {
  const clean = { status: 0, stdout: "stdin: OK\n" };
  const infected = { status: 1, stdout: "stdin: Win.Test.EICAR_HDB-1 FOUND\n" };
  assert.deepEqual(verifyScannerControl(clean, infected), { clean: "PASS", eicar: "PASS" });
  for (const result of [{status:2,stdout:"stdin: OK\n"},{status:0,stdout:""},{status:0,stdout:"other: OK\n"}])
    assert.throws(() => verifyScannerControl(result, infected), /CLEAN_CONTROL_FAILED/);
  for (const result of [{status:0,stdout:infected.stdout},{status:1,stdout:"stdin: other FOUND\n"},{status:2,stdout:infected.stdout}])
    assert.throws(() => verifyScannerControl(clean, result), /EICAR_CONTROL_FAILED/);
});

const [weekday, day, month, year, time] = new Date().toUTCString().replace(",", "").split(" ");
const current = `ClamAV 1.5.4/28226/${weekday} ${month} ${day} ${time} ${year}`;
const expected = createHash("sha256").update(readFileSync(new URL("../../deploy/k8s/base/control-plane/skill-scanner/clamd.conf", import.meta.url))).digest("hex");

// Ответы API и clamdscan полностью синтетические. Оба потока проверки остаются в памяти.
function fixture(replicas, maxSurge = 2) {
  const owner = (kind, uid) => [{ controller: true, kind, uid }];
  const deployment = {
    metadata: { uid: "cp", generation: 7 },
    spec: { replicas, strategy: { type: "RollingUpdate", rollingUpdate: { maxUnavailable: 0, maxSurge } } },
    status: { observedGeneration: 7, replicas, readyReplicas: replicas, updatedReplicas: replicas, availableReplicas: replicas }
  };
  const sets = ["current", "old"].map((uid, i) => ({
    metadata: { uid, ownerReferences: owner("Deployment", "cp") },
    spec: { replicas: i ? 0 : replicas }
  }));
  const pods = Array.from({ length: replicas }, (_, i) => ({
    metadata: { uid: "uid-" + i, name: "cp-" + String(i).padStart(2, "0"), ownerReferences: owner("ReplicaSet", "current") },
    status: {
      phase: "Running", conditions: [{ type: "Ready", status: "True" }],
      containerStatuses: [{ name: "skill-scanner", ready: true, containerID: "scanner-" + i, imageID: "img", restartCount: 0 }]
    }
  }));
  const controls = [];
  function run(binary, command, { input }) {
    assert.equal(binary, "kubectl");
    assert.deepEqual(command.slice(0, 4), ["--context", "isolated", "-n", "kodex-system"]);
    const [verb, kind, name] = command.slice(4);
    if (verb === "get") {
      const ok = value => ({ status: 0, stdout: JSON.stringify(value) });
      switch (kind) {
        case "deployment": return ok(deployment);
        case "replicasets": return ok({ items: sets });
        case "pods":
          assert.equal(command[command.indexOf("--field-selector") + 1], "status.phase!=Succeeded,status.phase!=Failed");
          return ok({ items: pods });
        case "pod": return ok(pods.find(pod => pod.metadata.name === name));
        default: assert.fail("Unexpected resource");
      }
    }
    assert.equal(verb, "exec");
    assert.equal(command[command.indexOf("-c") + 1], "skill-scanner");
    if (command.includes("sha256sum")) return { status: 0, stdout: expected + "  clamd.conf\n" };
    assert.ok(command.includes("clamdscan"));
    if (command.includes("--version")) return { status: 0, stdout: current + "\n" };
    assert.equal(kind, "-i");
    const positive = input.includes("EICAR-STANDARD");
    controls.push([name, positive]);
    return positive ? { status: 1, stdout: "stdin: Eicar FOUND\n" } : { status: 0, stdout: "stdin: OK\n" };
  }
  return { deployment, sets, pods, controls, run };
}

test("Проверяет оба потока на каждой реплике штатных профилей и на верхней границе", () => {
  for (const [size, surge] of [[3, 2], [2, 1], [2, 2], [16, 1]]) {
    const { run, controls, pods } = fixture(size, surge);
    const result = probe("isolated", run);
    assert.equal(result.status, "PASS");
    assert.deepEqual(result.results.map(row => row.podUID), pods.map(pod => pod.metadata.uid));
    assert.deepEqual(controls, pods.flatMap(({ metadata }) => [[metadata.name, false], [metadata.name, true]]));
  }
});

test("Отказывает до первого потока при неподтверждённой готовности или лишних Pod", () => {
  for (const size of [0, 1, 17]) {
    const { run } = fixture(size);
    assert.throws(() => probe("isolated", run), /ANTIVIRUS_DEPLOYMENT_NOT_READY/);
  }
  for (const key of ["observedGeneration", "replicas", "availableReplicas", "readyReplicas", "updatedReplicas"]) {
    const { deployment, run, controls } = fixture(3);
    deployment.status[key]--;
    assert.throws(() => probe("isolated", run), /ANTIVIRUS_DEPLOYMENT_NOT_READY/, key);
    assert.deepEqual(controls, []);
  }
  for (const change of [
    ({ deployment }) => { deployment.metadata.deletionTimestamp = "2026-01-01"; },
    ({ deployment }) => { deployment.spec.paused = true; },
    ({ deployment }) => { deployment.spec.strategy.type = "Recreate"; },
    ({ deployment }) => { deployment.spec.strategy.rollingUpdate.maxSurge = "25%"; },
    ({ deployment }) => { deployment.spec.strategy.rollingUpdate.maxSurge = 0; },
    ({ deployment }) => { deployment.spec.strategy.rollingUpdate.maxSurge = 1.5; },
    ({ deployment }) => { deployment.spec.strategy.rollingUpdate.maxUnavailable = "0"; },
    ({ deployment }) => { deployment.spec.strategy.rollingUpdate.maxUnavailable = 1; },
    ({ sets }) => { sets[1].spec.replicas = 1; },
    ({ sets }) => { sets[0].metadata.ownerReferences[0].uid = "foreign"; },
    ({ pods }) => { pods[1].metadata.ownerReferences[0].uid = "old"; },
    ({ pods }) => { pods[2].status.conditions[0].status = "False"; },
    ({ pods }) => { pods[2].status.containerStatuses[0].ready = false; },
    ({ pods }) => { pods[2].metadata.deletionTimestamp = "2026-01-01"; },
    ({ pods }) => { pods[1].status.phase = "Pending"; },
    ({ pods }) => { pods.pop(); },
    ({ pods }) => { pods.push(fixture(4).pods[3]); },
    ({ pods }) => { pods[2] = pods[1]; }
  ]) {
    const model = fixture(3);
    change(model);
    assert.throws(() => probe("isolated", model.run), /ANTIVIRUS_(?:DEPLOYMENT|REPLICASET|SCANNER|POD)_/);
    assert.deepEqual(model.controls, []);
  }
});

test("Не подтверждает смену поколения, владельца или уже проверенной реплики", () => {
  for (const change of [
    ({ deployment }) => { deployment.metadata.uid = "new-cp"; },
    ({ deployment }) => { deployment.status.observedGeneration = ++deployment.metadata.generation; },
    ({ deployment }) => { deployment.status.availableReplicas--; },
    ({ sets, pods }) => {
      sets[0].metadata.uid = "new-set";
      for (const pod of pods) pod.metadata.ownerReferences[0].uid = "new-set";
    },
    ({ pods }) => { pods[0].metadata.uid = "new-pod"; },
    ({ pods }) => { pods[0].status.containerStatuses[0].restartCount++; },
    ({ pods }) => { pods[0].status.containerStatuses[0].containerID = "new-container"; },
    ({ pods }) => { pods[0].status.containerStatuses[0].imageID = "new-image"; },
    ({ pods }) => { pods.push(fixture(4).pods[3]); }
  ]) {
    const model = fixture(3);
    const run = (...args) => {
      const result = model.run(...args);
      if (model.controls.length === 4 && args[1][5] === "pod") change(model);
      return result;
    };
    assert.throws(() => probe("isolated", run), /ANTIVIRUS_(?:DEPLOYMENT|INSTANCE|POD|SCANNER)_/);
    assert.ok(model.controls.length >= 4);
  }
});

test("Обрыв чтения списка Pod не раскрывает ответ и запрещает продолжение", () => {
  for (const [status, code] of [[null, "READ_FAILED"], [0, "RESPONSE_INVALID"]]) {
    const model = fixture(3);
    const run = (binary, command, options) => {
      if (command[5] === "pods") return { status, stdout: '{"items": [unexpected diagnostic' };
      return model.run(binary, command, options);
    };
    assert.throws(() => probe("isolated", run), { message: "ANTIVIRUS_KUBERNETES_" + code });
    assert.deepEqual(model.controls, []);
  }
});

test("Подмена kubeconfig после просмотра Pod не меняет цель exec", t => {
  const root = mkdtempSync(join(tmpdir(), "kodex-probe-"));
  t.after(() => rmSync(root, {recursive:true, force:true}));
  const config = join(root, "operator.json");
  const profile = {
    "current-context":"isolated",
    contexts:[{name:"isolated", context:{cluster:"model", user:"reader"}}],
    clusters:[{name:"model", cluster:{server:"https://first.invalid"}}],
    users:[{name:"reader", user:{token:"fixture-private-value"}}],
  };
  const {deployment, sets, pods} = fixture(2);
  const documents = {deployment, replicasets:{items:sets}, pods:{items:pods},
    ...Object.fromEntries(pods.map(pod => [pod.metadata.name, pod])), original:profile, "operator.json":profile,
    other:{...profile, clusters:[{name:"model", cluster:{server:"https://other.invalid"}}]}};
  for (const [name, value] of Object.entries(documents)) {
    writeFileSync(join(root, name), JSON.stringify(value), {mode:0o600});
  }
  writeFileSync(join(root, "kubectl"), `#!/bin/bash
set -eu
cd "$HOME"
if [[ "$1" == --kubeconfig ]]; then
  [[ "$2" == "$HOME/operator.json" && "$*" == *"config view --minify --flatten --raw -o json" ]]
  /bin/cat "$2"
  exit
fi
if ! /usr/bin/cmp -s "$KUBECONFIG" original; then
  : >wrong-target
  exit 1
fi
if [[ "$KUBECONFIG" != "$HOME/operator.json" ]]; then
  [[ "$KUBECONFIG" == /proc/*/fd/* && $(/usr/bin/stat -Lc '%a:%h' "$KUBECONFIG") == 400:0 ]]
fi
case "$5 $6" in
  "get deployment"|"get replicasets") /bin/cat "$6" ;;
  "get pods") /bin/cat other >operator.json; /bin/cat pods ;;
  "get pod") /bin/cat "$7" ;;
  "exec -i") read -r line || true
    if [[ "$line" == *EICAR-STANDARD* ]]; then echo "stdin: Eicar FOUND"; exit 1; fi
    echo "stdin: OK" ;;
  "exec "*) if [[ "$*" == *sha256sum* ]]; then echo "${expected}  clamd.conf"; else echo "${current}"; fi ;;
  *) exit 1 ;;
esac
`, {mode:0o700});
  const cli = fileURLToPath(new URL("./probe-artifact-antivirus.mjs", import.meta.url));
  const run = () => spawnSync(process.execPath, [cli, "--context", "isolated"], {
    encoding:"utf8", timeout:15000, env:{HOME:root, PATH:root, TMPDIR:root, KUBECONFIG:config},
  });
  const clean = readdirSync(root);
  const result = run();
  assert.ok(!existsSync(join(root, "wrong-target")));
  assert.equal(result.status, 0);
  assert.equal(JSON.parse(result.stdout).results.length, 2);
  assert.ok(readFileSync(config).equals(readFileSync(join(root, "other"))));
  assert.ok(!(result.stdout + result.stderr).includes("fixture-private-value"));
  const reject = () => {
    const denied = run();
    assert.equal(denied.status, 1);
    assert.match(denied.stderr, /PORTABLE_KUBERNETES_CONNECTION_REJECTED/);
    assert.ok(!(denied.stdout + denied.stderr).includes("fixture-private-value"));
    assert.deepEqual(readdirSync(root), clean);
  };
  writeFileSync(config, JSON.stringify(profile));
  chmodSync(config, 0o644);
  reject();
  chmodSync(config, 0o600);
  profile.users[0].user.exec = {command:"forbidden"};
  writeFileSync(config, JSON.stringify(profile));
  reject();
});

test("Требует свежую неизменную базу при готовом Pod", () => {
  for (const [value, code] of [
    ["ClamAV 1.5.4", "VERSION_UNAVAILABLE"],
    ["ClamAV 1.5.4/123/Wed Jan 01 00:00:00 2020", "DATABASE_STALE"],
    ["ClamAV 1.5.4/123/Wed Jan 01 00:00:00 2098", "DATABASE_STALE"],
    [current.replace("/28226/", "/28227/"), "DATABASE_CHANGED"],
  ]) {
    const model = fixture(2);
    const run = (...args) => {
      if (args[1].includes("--version") && (code !== "DATABASE_CHANGED" || model.controls.length)) {
        return { status: 0, stdout: value };
      }
      return model.run(...args);
    };
    assert.throws(() => probe("isolated", run), { message: "ANTIVIRUS_" + code });
    assert.equal(model.controls.length, code === "DATABASE_CHANGED" ? 2 : 0);
  }
});
