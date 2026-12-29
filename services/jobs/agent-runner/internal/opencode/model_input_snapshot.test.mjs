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
      { type: "input_file", file_url: "https://example.test/a?token=private-url-marker&passwd=private-url-marker&format=text" },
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

test("masks copied credentials and binary data inside tool result text", () => {
  const credential = 'tool excerpt:\n' + '```json\n{"token":"fixture-plain-token","api_key":"fixture-inline-key","state":"ok"}\n```';
  const file = 'linked image (data:image/png;base64,ZW1iZWRkZWQtYnl0ZXM=)';
  const {status, json} = sanitizeModelInput({messages:[{role:"tool", content: `${credential}\n${file}`}]}, {});
  assert.equal(status, "CAPTURED");
  assert.doesNotMatch(json, /fixture-plain-token|fixture-inline-key|ZW1iZWRkZWQtYnl0ZXM/);
  const content = JSON.parse(json).messages[0].content;
  assert.match(content, /"state":"ok"/);
  assert.match(content, /INLINE_DATA [0-9]+ bytes sha256:[a-f0-9]{64}/);
});

test("маскирует текстовые присваивания в ответах инструментов до сохранения", () => {
  for (const field of ["token", "private_key", "signature", "X_API_KEY", "accessToken", "KODEX_DIAGNOSTIC_SECRET"]) {
    const marker = "fixture-authorization-marker";
    const content = `result: ${field} = "${marker} with spaces"\npublic=visible`;
    const result = sanitizeModelInput({messages: [{role: "tool", content}]}, {});
    assert.equal(result.status, "CAPTURED");
    assert.equal(result.json.includes(marker), false, field);
    assert.ok(result.json.includes("public=visible"));
    assert.ok(result.json.includes("[REDACTED]"));
  }
});

test("скрывает многострочный ключ целиком, даже если конец фрагмента отсутствует", () => {
  for (const kind of ["PRIVATE KEY", "RSA PRIVATE KEY", "OPENSSH PRIVATE KEY"]) {
    const prefix = `private_key=-----BEGIN ${kind}-----\nfixture-key-body\n`;
    const content = `${prefix}-----END ${kind}-----\npublic=visible\n${prefix}`;
    const result = sanitizeModelInput({messages: [{role: "tool", content}]}, {});
    assert.equal(result.status, "CAPTURED");
    assert.doesNotMatch(result.json, /fixture-key-body/);
    assert.match(result.json, /public=visible/);
  }
});

test("скрывает многострочные, экранированные и оборванные реквизиты в тексте и полях окружения", () => {
  for (const field of ["token", "X_API_KEY", "signature", "password", "private_key", "OPENAI_API_KEY", "GITHUB_TOKEN", "AWS_SECRET_ACCESS_KEY", "cookie", "api.key"]) {
    for (const quote of ["'", '"']) {
      const prefix = quote + "line 1\\" + quote + "\r\nfixture-marker";
      for (const name of [field + "=", field + ": ", quote + field + quote + ": "]) {
        for (const suffix of [quote + "\npublic=visible", "", "\\"]) {
          const content = "tool result: " + name + prefix + suffix;
          const result = sanitizeModelInput({messages: [{role: "tool", content}]}, {});
          assert.equal(result.status, "CAPTURED");
          assert.doesNotMatch(result.json, /fixture-marker|line 1/, field);
          if (suffix.startsWith(quote)) assert.match(result.json, /public=visible/);
        }
      }
    }
    const result = sanitizeModelInput({[field]: "fixture-marker", text: field + "=fixture-marker"}, {});
    assert.doesNotMatch(result.json, /fixture-marker/, field);
  }
});
