import { test } from "node:test";
import assert from "node:assert/strict";
import { bindModelFileAuthorization, releaseModelFileAuthorization } from "./model_attachment_access.mjs";

const key = "a".repeat(64);
const id = "msg_" + "b".repeat(64);
const sessionID = "ses_fixture";
const scope = { sessionID, kind: "primary" };

function markedMessage() {
  const request = { sessionID, system: [{ type: "text", text: "Current owner instructions." }],
    messages: [{ role: "user", id, metadata: { kodexWorkDeliveryFiles: "1" } }] };
  bindModelFileAuthorization(request, key, scope.kind);
  return request.system[0].text;
}

test("связки прав удаляются из форматов provider request", () => {
  const marked = markedMessage();
  const variants = [
    { messages: [{ role: "system", content: marked }] },
    { input: [{ role: "developer", content: [{ type: "input_text", text: marked }] }] },
    { system: [{ type: "text", text: marked }] },
  ];
  for (const body of variants) {
    assert.deepEqual(releaseModelFileAuthorization(body, key, scope), [id]);
    assert.ok(JSON.stringify(body).includes("Current owner instructions."));
    assert.ok(!JSON.stringify(body).includes("KODEX_FILE_ACCESS"));
  }
});

test("неопознанный, подменённый и повторный scope закрывают запрос", () => {
  assert.throws(() => releaseModelFileAuthorization({ system: "Instructions" }, key, scope));
  assert.throws(() => releaseModelFileAuthorization({ system: markedMessage() }, "c".repeat(64), scope));
  assert.throws(() => releaseModelFileAuthorization({ system: markedMessage() }, key, { ...scope, kind: "compaction" }));
  assert.throws(() => releaseModelFileAuthorization({ system: [markedMessage(), markedMessage()] }, key, scope));
});

test("восстановленное текстовое вложение распознаётся по закреплённому native ID", () => {
  const request = { sessionID, system: [{ type: "text", text: "Current owner instructions." }],
    messages: [{ role: "user", id, metadata: { kodexIntent: "retained" },
      content: [{ type: "text", text: "\n\nAttached file: fixture\n\nbytes" }] }] };
  bindModelFileAuthorization(request, key, scope.kind);
  const body = { system: request.system };
  assert.deepEqual(releaseModelFileAuthorization(body, key, scope), [id]);
});


test("текст платформы получает MODEL scope без включения исходного запроса", () => {
  const unrelated = "msg_" + "c".repeat(64);
  const request = { sessionID, system: [{ type: "text", text: "Owner instructions" }], messages: [
    { role: "user", id, metadata: { kodexWorkDelivery: "1" }, content: [{ type: "text", text: "Queued user text" }] },
    { role: "user", id: unrelated, metadata: { kodexIntent: "original execution input" } },
  ] };
  bindModelFileAuthorization(request, key, scope.kind);
  assert.deepEqual(releaseModelFileAuthorization({ system: request.system }, key, scope), [id]);
});
