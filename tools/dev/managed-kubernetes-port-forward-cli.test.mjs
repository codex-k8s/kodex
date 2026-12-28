import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { readFileSync } from "node:fs";
import { connect } from "node:net";
import { setTimeout as delay } from "node:timers/promises";
import { test } from "node:test";
import { tunnelService } from "./fixtures/managed-kubernetes-port-forward-service.mjs";
import { parsePortForwardArguments } from "./managed-kubernetes-port-forward.mjs";

const command = new URL(
  "./managed-kubernetes-port-forward.mjs",
  import.meta.url,
).pathname;
async function child(t, args) {
  const process = spawn(globalThis.process.execPath, [command, ...args], {
    stdio: ["pipe", "pipe", "pipe"],
  });
  let out = "",
    err = "";
  const lines = [];
  let waiter;
  process.stdout.setEncoding("utf8");
  process.stderr.setEncoding("utf8");
  process.stdout.on("data", (body) => {
    out += body;
    while (out.includes("\n")) {
      const end = out.indexOf("\n"),
        line = out.slice(0, end);
      out = out.slice(end + 1);
      lines.push(line);
      waiter?.();
    }
  });
  process.stderr.on("data", (body) => {
    err += body;
  });
  const exited = once(process, "exit");
  let joined = false;
  exited.then(() => (joined = true));
  t.after(async () => {
    if (joined) return;
    process.kill("SIGTERM");
    await Promise.race([exited, delay(1000)]);
    if (!joined) process.kill("SIGKILL");
    await exited;
  });
  return {
    process,
    exited,
    async line() {
      while (!lines.length) {
        await Promise.race([
          new Promise((resolve) => {
            waiter = resolve;
          }),
          exited.then(() => {
            throw Error("owned CLI exited before metadata");
          }),
        ]);
      }
      return JSON.parse(lines.shift());
    },
    diagnostics: () => err,
  };
}

test(
  "CLI argument boundary rejects remote addresses, raw token flags and ambiguous mapping",
  { timeout: 1000 },
  () => {
    const valid = [
      "forward",
      "--origin",
      "https://control.invalid",
      "--session-file",
      "/private/session",
      "--run-ref",
      "run_synthetic",
      "--node-ref",
      "nod_synthetic",
      "--invocation-ref",
      "inv_synthetic",
      "--stream-ref",
      "kst_synthetic",
      "--map",
      "0:0",
    ];
    assert.equal(parsePortForwardArguments(valid).mappings[0].localPort, 0);
    for (const extras of [
      ["--host", "0.0.0.0"],
      ["--remote-port", "22"],
      ["--token", "private"],
      ["--map", "0:1"],
      ["--map", "16:1"],
      ["--map", "1:65536"],
      ["--desktop-profile", "invalid"],
    ])
      assert.throws(() => parsePortForwardArguments([...valid, ...extras]));
  },
);

test(
  "actual CLI token-file→session→HTTPS owner APIs→loopback TCP round-trip",
  { timeout: 15000 },
  async (t) => {
    const service = await tunnelService(t);
    const { view, auth, tokenFile, stateFile, marker } = service;
    const login = await child(t, ["login", ...auth, "--token-file", tokenFile]);
    assert.deepEqual(await login.line(), { sessionCreated: true });
    assert.equal((await login.exited)[0], 0);
    assert.equal(service.logins, 1);
    assert.ok(!readFileSync(stateFile, "utf8").includes(marker));
    const profileCLI = await child(t, [
      "profile",
      ...auth,
      "--run-ref",
      view.runRef,
      "--node-ref",
      view.nodeRef,
      "--invocation-ref",
      view.invocationRef,
      "--stream-ref",
      view.streamRef,
    ]);
    const selectedProfile = await profileCLI.line();
    assert.equal(selectedProfile.profile.protocol, "PORT_FORWARD_SPDY_V1");
    assert.deepEqual(selectedProfile.profile.ports, [
      { port: 18080, targetPort: 8080 },
    ]);
    assert.equal(service.opens, 0);
    assert.equal((await profileCLI.exited)[0], 0);
    const forward = [
      "forward",
      ...auth,
      "--run-ref",
      view.runRef,
      "--node-ref",
      view.nodeRef,
      "--invocation-ref",
      view.invocationRef,
      "--stream-ref",
      view.streamRef,
      "--map",
      "0:0",
      "--desktop-profile",
    ];
    const stale = await child(t, [...forward, "0".repeat(64)]);
    assert.equal((await stale.exited)[0], 2);
    assert.equal(service.opens, 0);
    const digest = createHash("sha256")
      .update(JSON.stringify(selectedProfile))
      .digest("hex");
    const cli = await child(t, [...forward, digest]);
    const announced = await cli.line();
    assert.equal(announced.listening[0].host, "127.0.0.1");
    const socket = connect({
        host: "127.0.0.1",
        port: announced.listening[0].localPort,
        allowHalfOpen: true,
      }),
      chunks = [];
    socket.on("data", (chunk) => chunks.push(chunk));
    await once(socket, "connect");
    socket.end("hello");
    await once(socket, "close");
    while (service.lastCursor < 3n) await delay(5);
    cli.process.stdin.end();
    const result = await cli.line();
    assert.equal(result.deliveryComplete, true);
    assert.equal(result.nativeConnectionsJoined, true);
    assert.equal((await cli.exited)[0], 0);
    assert.equal(Buffer.concat(chunks).toString(), "HELLO");
    assert.equal(service.opens, 1);
    assert.equal(service.submitted, 2);
    assert.equal(cli.diagnostics(), "");
  },
);
