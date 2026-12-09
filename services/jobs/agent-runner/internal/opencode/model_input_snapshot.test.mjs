import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import test from "node:test";

import { sanitizeModelInput } from "./model_input_snapshot.mjs";

test("keeps exact request structure while masking credentials and binary data", () => {
  const headers = { authorization: "Bearer a-header-secret", cookie: "session=strong-cookie-value" };
  const binary = "data:image/png;base64,ZmFrZS1iaW5hcnk=";
  const request = {
    model: "model-test",
    previous_response_id: "resp_fixture",
    reasoning: { effort: "low" },
    input: [
      { role: "system", content: "public instruction; KODEX_DIAGNOSTIC_SECRET=private-synthetic-marker" },
      { role: "tool", content: "public result a-header-secret strong-cookie-value\nCookie: application_session=private-cookie-marker; other=private-other-marker" },
      { type: "input_image", image_url: binary },
      { type: "function_call", arguments: '{"query":"fixture","password":"private-nested-marker"}' },
      { type: "input_file", file_url: "https://example.test/a?token=private-url-marker&format=text" },
    ],
    tools: [{ type: "function", name: "read_fixture", parameters: { type: "object" } }],
    binary_file: { data: "ZmFrZS1iaW5hcnk=", type: "base64" },
  };
  const result = sanitizeModelInput(request, headers);
  assert.equal(result.status, "CAPTURED");
  assert.equal(result.sha256, createHash("sha256").update(result.json).digest("hex"));
  assert.equal(result.bytes, Buffer.byteLength(result.json));
  assert.doesNotMatch(result.json, /private-(synthetic|nested|url|cookie|other)-marker|a-header-secret|strong-cookie-value|ZmFrZS1iaW5hcnk/);
  const snapshot = JSON.parse(result.json);
  assert.equal(snapshot.model, request.model);
  assert.equal(snapshot.previous_response_id, request.previous_response_id);
  assert.deepEqual(snapshot.reasoning, request.reasoning);
  assert.deepEqual(snapshot.tools, request.tools);
  assert.equal(snapshot.binary_file.data.omitted, "INLINE_DATA");
  assert.equal(snapshot.input[0].role, "system");
  assert.match(snapshot.input[0].content, /public instruction/);
  assert.deepEqual(snapshot.input[2].image_url, {
    omitted: "INLINE_DATA", media_type: "image/png", encoded_bytes: Buffer.byteLength(binary),
    sha256: createHash("sha256").update(binary).digest("hex"),
  });
  assert.deepEqual(JSON.parse(snapshot.input[3].arguments), { query: "fixture", password: "[REDACTED]" });
});

test("marks oversized and excessively nested requests without showing a prefix", () => {
  const huge = sanitizeModelInput({ input: "x".repeat(2 * 1024 * 1024) });
  assert.equal(huge.status, "SIZE_LIMIT");
  assert.ok(huge.bytes > 2 * 1024 * 1024);
  assert.equal(huge.json, undefined);
  let structure = "fixture";
  for (let depth = 0; depth < 60; depth++) structure = { child: structure };
  assert.deepEqual(sanitizeModelInput(structure), { status: "STRUCTURE_LIMIT" });
});
