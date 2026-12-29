import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, writeFileSync, rmSync } from "node:fs";
import { createServer } from "node:https";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { pathToFileURL } from "node:url";
import {
  input,
  connection,
  page,
  submission,
} from "../../../services/staff/control-center/src/shared/api/kubernetes-port-forward-fixtures.test-support.ts";
import { encodePortForwardInput } from "../../../services/staff/control-center/src/shared/lib/kubernetes-port-forward-frame.ts";

// Общий одноразовый стенд для CLI и окна мастера. Никаких внешних подключений.
export async function tunnelService(t) {
  const dir = mkdtempSync(join(tmpdir(), "kodex-pf-cli-"));

  t.after(() => rmSync(dir, { recursive: true, force: true }));
  execFileSync(
    "openssl",
    [
      "req",
      "-x509",
      "-nodes",
      "-newkey",
      "rsa:2048",
      "-days",
      "1",
      "-subj",
      "/CN=localhost",
      "-addext",
      "subjectAltName=DNS:localhost",
      "-keyout",
      join(dir, "key.pem"),
      "-out",
      join(dir, "ca.pem"),
    ],
    { stdio: "ignore", timeout: 10000 },
  );
  const marker = "synthetic-owner-token-".repeat(4),
    tokenFile = join(dir, "token.json"),
    stateFile = join(dir, "session.json");
  let denied = false;
  let view = {
      ...input(),
      maximumStagedBytes: 1073741824,
      maximumStagedObjects: 32768,
      hardDeadline: new Date(Date.now() + 60000).toISOString(),
    },
    conn = { ...connection(), hardDeadline: view.hardDeadline },
    submitted = 0,
    opens = 0,
    logins = 0,
    ordinal = 0n,
    outputs = [],
    lastCursor = 0n;
  const loginCookies = [
    "__Host-kodex-session=v1." +
      "1".repeat(64) +
      "; Path=/; Max-Age=1800; HttpOnly; Secure; SameSite=Strict",
    "__Host-kodex-csrf=" +
      "1".repeat(43) +
      "; Path=/; Max-Age=1800; Secure; SameSite=Strict",
  ];
  function emit(action, body = new Uint8Array()) {
    const wire = Buffer.from(
      encodePortForwardInput(
        conn,
        action === 2 ? body : new Uint8Array(),
        action !== 2,
      ),
    );
    wire[4] = action;
    wire.writeBigUInt64BE(++ordinal, 43);
    outputs.push(wire);
  }
  const server = createServer(
    {
      key: readFileSync(join(dir, "key.pem")),
      cert: readFileSync(join(dir, "ca.pem")),
      minVersion: "TLSv1.3",
    },
    async (req, res) => {
      const url = new URL(req.url, "https://localhost");
      res.setHeader("Cache-Control", "no-store");
      res.setHeader("Content-Type", "application/json");
      const now = Date.now();
      assert.equal(req.socket.getProtocol(), "TLSv1.3");
      if (denied) {
        res.writeHead(403);
        res.end(JSON.stringify({ message: "private-fixture-denial" }));
        return;
      }
      if (url.pathname === "/api/v1/session" && req.method === "POST") {
        assert.equal(req.headers.authorization, "Bearer " + marker);
        logins++;
        res.setHeader("Set-Cookie", loginCookies);
        res.writeHead(204);
        res.end();
        return;
      }
      assert.ok(req.headers.cookie?.includes("__Host-kodex-session="));
      assert.equal(req.headers.authorization, undefined);
      if (url.pathname === "/api/v1/session") {
        res.end(
          JSON.stringify({
            generation: "11111111-1111-4111-8111-111111111111",
            version: 1,
            sessionRevision: 1,
            renewalMode: "BACKEND_REFRESH",
            serverTime: new Date(now).toISOString(),
            accessExpiresAt: new Date(now + 300000).toISOString(),
            expiresAt: new Date(now + 1800000).toISOString(),
            absoluteExpiresAt: new Date(now + 3600000).toISOString(),
            renewAfter: new Date(now + 180000).toISOString(),
          }),
        );
        return;
      }
      if (url.pathname.endsWith("/kubernetes-stream-inputs")) {
        assert.equal(req.method, "GET");
        assert.equal(
          url.pathname,
          "/api/v1/runs/" +
            view.runRef +
            "/nodes/" +
            view.nodeRef +
            "/kubernetes-stream-inputs",
        );
        const token = url.searchParams.get("pageToken");
        assert.ok(token === null || token === "private-fixture-page");
        res.end(
          JSON.stringify({
            items: [token ? view : { ...view, streamRef: "kst_otherstream" }],
            nextPageToken: token ? "" : "private-fixture-page",
          }),
        );
        return;
      }
      let raw = "";
      for await (const chunk of req) raw += chunk;
      const body = raw ? JSON.parse(raw) : undefined;
      if (req.method === "POST") {
        assert.equal(req.headers["x-csrf-token"], "1".repeat(43));
        assert.ok(req.headers["idempotency-key"]);
        assert.equal(req.headers["if-match"], '"' + view.version + '"');
      }
      if (
        url.pathname.endsWith("/port-forward-connections") &&
        req.method === "GET"
      ) {
        res.end(
          JSON.stringify({
            ...page(),
            items: [],
            profile: { ...page().profile, activeConnections: 0 },
          }),
        );
        return;
      }
      if (
        url.pathname.endsWith("/port-forward-connections") &&
        req.method === "POST"
      ) {
        opens++;
        assert.deepEqual(body, { slot: 0 });
        view = { ...view, version: view.version + 1 };
        conn = { ...conn, inputVersion: view.version };
        res.writeHead(201);
        res.end(
          JSON.stringify({
            connection: conn,
            input: view,
            submission: { ...submission(), state: "ACKNOWLEDGED" },
          }),
        );
        return;
      }
      if (url.pathname.endsWith("/port-forward-connection")) {
        res.end(
          JSON.stringify({
            connection: { ...conn, inputVersion: view.version },
          }),
        );
        return;
      }
      if (url.pathname.endsWith("/input") && req.method === "GET") {
        res.end(
          JSON.stringify({
            view,
            ...(url.searchParams.has("submissionIdempotencyKey")
              ? {
                  submission: {
                    ...submission(),
                    sequence: submitted + 1,
                    state: "ACKNOWLEDGED",
                  },
                }
              : {}),
          }),
        );
        return;
      }
      if (url.pathname.endsWith("/input") && req.method === "POST") {
        const wire = Buffer.from(body.payloadBase64, "base64");
        assert.equal(
          createHash("sha256").update(wire).digest("hex"),
          body.payloadDigest,
        );
        assert.equal(body.endOfInput, false);
        submitted++;
        if (wire[4] === 2)
          emit(
            2,
            Uint8Array.from(wire.subarray(51), (b) =>
              b >= 97 && b <= 122 ? b - 32 : b,
            ),
          );
        else {
          emit(3);
          emit(4);
          conn = {
            ...conn,
            state: "CLOSED",
            nativeJoined: true,
            readEndObserved: true,
          };
        }
        view = { ...view, version: view.version + 1 };
        res.writeHead(201);
        res.end(
          JSON.stringify({
            view,
            submission: {
              ...submission(),
              sequence: submitted + 1,
              byteCount: wire.length,
              payloadDigest: body.payloadDigest,
              state: "ACKNOWLEDGED",
            },
          }),
        );
        wire.fill(0);
        return;
      }
      if (url.pathname.endsWith("/output")) {
        const after = BigInt(url.searchParams.get("afterSequence"));
        lastCursor = after;
        const wire = outputs[Number(after)];
        res.end(
          JSON.stringify({
            invocationRef: view.invocationRef,
            streamRef: view.streamRef,
            generation: String(view.generation),
            afterSequence: String(after),
            outputWatermark: String(outputs.length),
            droppedBytes: "0",
            status: wire ? "FRAME" : "WAITING",
            authorizedUntil: new Date(now + 4000).toISOString(),
            nativeTerminalKnown: false,
            transportJoined: false,
            ...(wire
              ? {
                  frame: {
                    stageRef: "kof_synthetic",
                    sequence: String(after + 1n),
                    channel: "PORT_FORWARD",
                    payloadDigest: createHash("sha256")
                      .update(wire)
                      .digest("hex"),
                    payloadBase64: wire.toString("base64"),
                  },
                }
              : {}),
          }),
        );
        return;
      }
      assert.fail("unexpected endpoint");
    },
  );
  server.on("tlsClientError", () => {});
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(
    () =>
      new Promise((resolve) => {
        server.closeAllConnections();
        for (const wire of outputs) wire.fill(0);
        server.close(resolve);
      }),
  );
  const origin = "https://localhost:" + server.address().port,
    auth = [
      "--origin",
      origin,
      "--session-file",
      stateFile,
      "--ca-file",
      join(dir, "ca.pem"),
    ];
  writeFileSync(tokenFile, JSON.stringify({ origin, accessToken: marker }), {
    mode: 0o600,
  });
  return {
    view,
    auth,
    tokenFile,
    stateFile,
    marker,
    get opens() {
      return opens;
    },
    get logins() {
      return logins;
    },
    get submitted() {
      return submitted;
    },
    get lastCursor() {
      return lastCursor;
    },
    deny(value) {
      denied = value;
    },
    drift() {
      view = { ...view, targetRevision: view.targetRevision + 1 };
    },
  };
}

// Через отдельный канал тест получает только адрес, пути и счётчики синтетического сервера.
if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  const cleanups = [];
  try {
    const service = await tunnelService({
      after(fn) {
        cleanups.push(fn);
      },
    });
    const { auth, tokenFile } = service;
    console.log(
      JSON.stringify({
        origin: auth[1],
        session: auth[3],
        ca: auth[5],
        tokenFile,
      }),
    );
    for await (const line of createInterface({ input: process.stdin })) {
      if (line === "deny") service.deny(true);
      else if (line === "allow") service.deny(false);
      else if (line === "drift") service.drift();
      else assert.equal(line, "state");
      console.log(
        JSON.stringify({
          opens: service.opens,
          logins: service.logins,
          submitted: service.submitted,
          cursor: Number(service.lastCursor),
        }),
      );
    }
  } finally {
    for (const cleanup of cleanups) await cleanup();
  }
}
