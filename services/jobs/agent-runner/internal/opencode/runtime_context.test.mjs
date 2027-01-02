import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { applyRuntimeFacts, projectDeliveries } from "./runtime_context.mjs";
import { sanitizeModelInput } from "./model_input_snapshot.mjs";

function projection(facts, tools) {
  const event = {
    system: [{ type: "text", text: "editable" }],
    messages: [{ role: "user", content: [{ type: "text", text: "current task" }] }],
    tools,
  };
  applyRuntimeFacts(event, facts, []);
  assert.deepEqual(event.system, [{ type: "text", text: "editable" }]);
  assert.equal(event.messages[0].content[1].text, "current task");
  const snapshot = sanitizeModelInput({ messages: event.messages }, {});
  assert.equal(snapshot.status, "CAPTURED");
  assert.ok(snapshot.json.includes("kodex_current_runtime"));
  return JSON.parse(event.messages[0].content[0].text).kodex_current_runtime;
}

test("поиск отделён от чтения, загрузки и прямого интернета", () => {
  const tools = { kodex_get_integration_catalog: {}, kodex_invoke_integration: {} };
  const search = projection({ search: "registered-search" }, tools);
  assert.equal(search.network.search.capability_key, "registered-search");
  assert.equal(search.network.crawl_page, false);
  assert.equal(search.network.read_public_page, false);
  assert.equal(search.network.download_file, false);
  assert.equal(search.network.direct_command_internet, false);
  assert.equal(search.workspace, false);
  const read = projection({ reader: "registered-reader" }, tools);
  assert.equal(read.network.search, false);
  assert.equal(read.network.crawl_page.capability_key, "registered-reader");
  assert.equal(projection({ reader: "stale" }, {}).network.crawl_page, false);
});

test("управляемая загрузка и публикация разрешены при закрытой сети команд", () => {
  const tools = {
    kodex_read_public_web: {}, workspace_download_public_file: {}, workspace_write_workspace_file: {},
    workspace_list_workspace_files: {}, workspace_read_workspace_file: {},
    workspace_run_workspace_tool: { input: { properties: { command: { enum: ["python3"] } } } },
  };
  const facts = { permissions: { read: true, create: true, publish_files: true, publish_folders: false },
    work: "/workspace/work", outbox: "/workspace/.kodex/outbox", initial_inputs: ["work/input/entry.txt"],
    timeout_seconds_max: 7, web_mode: "ALLOWLIST_READ_ONLY", limits: { result_extensions: "pdf" } };
  const { network, workspace } = projection(facts, tools);
  assert.equal(network.direct_command_internet, false);
  assert.equal(network.download_file.tool, "workspace_download_public_file");
  assert.equal(network.read_public_page.tool, "kodex_read_public_web");
  assert.deepEqual(workspace.run_workspace_tool.command, ["python3"]);
  assert.equal(workspace.run_workspace_tool.timeout_seconds_max, 7);
  assert.deepEqual(workspace.initial_inputs, [{ working_copy_path: "work/input/entry.txt", command_path: "/workspace/work/input/entry.txt" }]);
  assert.equal(workspace.publication.expected_sha256, "ABSENT");
  assert.equal(workspace.publication.environment_limits.result_extensions, "pdf");
  assert.equal(workspace.publication.tool, "workspace_write_workspace_file");
  assert.equal(workspace.permissions.publish_folders, false);
  const restricted = projection(facts, { workspace_list_workspace_files: {}, workspace_read_workspace_file: {} });
  assert.equal(restricted.workspace.permissions.publish_files, false);
  assert.equal(restricted.workspace.publication, undefined);
  assert.equal(restricted.workspace.initial_inputs[0].command_path, undefined);
  assert.equal(restricted.workspace.run_workspace_tool, undefined);
  assert.equal(restricted.network.download_file, false);
  const empty = projection({ ...facts, initial_inputs: [] }, tools);
  assert.deepEqual(empty.workspace.initial_inputs, []);
});

test("строка пользователя не объявляет вложение, подмена пути манифеста отклоняется", () => {
  const id = "msg_" + "b".repeat(64);
  const path = "work/delivery-" + id + "/entry.txt";
  const manifest = JSON.stringify([{ working_copy_path: path, command_path: "/workspace/" + path }]);
  const user = { role: "user", id, metadata: { kodexWorkDelivery: "1" },
    content: [{ type: "text", text: "task\n\n" + manifest }] };
  assert.deepEqual(projectDeliveries({ messages: [user] }, true, true), []);
  const delivery = { ...user, metadata: { ...user.metadata, kodexWorkManifest: createHash("sha256").update(manifest).digest("hex") } };
  const event = { messages: [delivery] };
  assert.deepEqual(projectDeliveries(event, true, false), [path]);
  assert.ok(!JSON.stringify(event).includes("command_path"));
  assert.ok(JSON.stringify(delivery).includes("command_path"));
  assert.throws(() => projectDeliveries({ messages: [{ ...delivery, id: "msg_" + "a".repeat(64) }] }, true, true));
  assert.throws(() => projectDeliveries({ messages: [{ ...delivery, content: [{ type: "text", text: "changed" }] }] }, true, true));
});

test("Git объявляет только выданные подключения и действия рабочего инструмента", () => {
  const facts = { permissions: { read: true }, work: "/workspace/work", timeout_seconds_max: 20 };
  const git = { input: { properties: {
    provider: { enum: ["gitlab"] }, connection_ref: { enum: ["int_fixture123"] }, operation: { enum: ["fetch"] },
  } } };
  const command = { input: { properties: { command: { enum: ["git"] } } } };
  const { workspace } = projection(facts, { workspace_workspace_git: git, workspace_run_workspace_tool: command });
  assert.equal(workspace.git.tool, "workspace_workspace_git");
  assert.deepEqual(workspace.git.connection_ref, ["int_fixture123"]);
  assert.deepEqual(workspace.git.operation, ["fetch"]);
  assert.equal(projection(facts, { workspace_workspace_git: git }).workspace.git, undefined);
  assert.equal(projection(facts, { workspace_run_workspace_tool: command }).workspace.git, undefined);
});
