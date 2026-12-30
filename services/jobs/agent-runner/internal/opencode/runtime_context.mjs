import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";

// Временные сведения принадлежат конкретному процессу и не попадают в экспорт сессии.
export function readRuntimeFacts(home) {
  const raw = readFileSync(join(home, "current-runtime.json"), "utf8");
  if (Buffer.byteLength(raw) > 10 * 1024 * 1024) throw new Error("Runtime projection is too large");
  const facts = JSON.parse(raw);
  if (!facts || typeof facts !== "object" || Array.isArray(facts)) throw new Error("Invalid runtime projection");
  return facts;
}

// Наличие сервера интеграций само по себе не подтверждает доступ к поиску или чтению страниц.
function networkFacts(tools, facts) {
  const integrations = tools.kodex_get_integration_catalog && tools.kodex_invoke_integration;
  const network = {
    direct_command_internet: false,
    search: integrations && facts.search ? { capability_key: facts.search, input: "query.q" } : false,
    crawl_page: integrations && facts.reader ? { capability_key: facts.reader, input: "query.url" } : false,
    read_public_page: tools.kodex_read_public_web && facts.web_mode
      ? { tool: "kodex_read_public_web", input: "url", mode: facts.web_mode } : false,
    download_file: tools.workspace_download_public_file && facts.web_mode
      ? { tool: "workspace_download_public_file", url: "public GET", mode: facts.web_mode, path: "work/<new file>" } : false,
  };
  if (integrations && (facts.search || facts.reader)) {
    network.integration_lookup = "kodex_get_integration_catalog({}) → grant_ref → kodex_get_integration_catalog({grant_ref}) → kodex_invoke_integration({grant_ref,input})";
  }
  return network;
}

// Пути в параметрах MCP относительные. Программы получают тот же файл через рабочее монтирование.
function workspaceFacts(tools, facts) {
  const rights = facts.permissions;
  if (!rights || !facts.work || !Object.keys(tools).some(name => name.startsWith("workspace_"))) return false;
  const write = tools.workspace_write_workspace_file;
  const permissions = {
    read: !!tools.workspace_read_workspace_file && rights.read,
    create: !!write && rights.create,
    update: !!write && rights.update,
    remove: !!tools.workspace_remove_workspace_entry && rights.remove,
    publish_files: !!write && rights.publish_files,
    publish_folders: !!write && rights.publish_folders,
  };
  const workspace = { directory: "work", path: facts.work, permissions,
    max_bytes: facts.max_bytes, max_entries: facts.max_entries };
  const command = tools.workspace_run_workspace_tool?.input?.properties;
  if (command && facts.timeout_seconds_max) {
    workspace.run_workspace_tool = {
      directory: "work", arguments: "argv", command: command.command?.enum ?? facts.command_policy,
      timeout_seconds_max: facts.timeout_seconds_max,
    };
  }
  const git = tools.workspace_workspace_git?.input?.properties;
  if (workspace.run_workspace_tool && git) {
    workspace.git = { tool: "workspace_workspace_git", provider: git.provider.enum,
      connection_ref: git.connection_ref.enum, operation: git.operation.enum,
      local: "workspace_run_workspace_tool", directory: "work/<repository>" };
  }
  if (permissions.read) {
    if (tools.workspace_list_workspace_files) workspace.list = { tool: "workspace_list_workspace_files", path: "work" };
    if (facts.initial_inputs) workspace.initial_inputs = facts.initial_inputs.map(path => ({
      working_copy_path: path, ...(command && { command_path: facts.work + path.slice("work".length) }),
    }));
  }
  if (facts.outbox && (permissions.publish_files || permissions.publish_folders)) {
    workspace.publication = {
      outbox: facts.outbox, tool: "workspace_write_workspace_file",
      source_path: "work/<existing path>", path: "outbox/<name>", expected_sha256: "ABSENT",
      explanation: "required", STAGED: "local copy, publication on successful completion",
      max_file_bytes: facts.max_file_bytes, max_completion_bytes: facts.max_completion_bytes,
      ...(facts.limits && { environment_limits: facts.limits }),
    };
  }
  return workspace;
}

// Сводка меняет только временную копию сообщения. Системные инструкции остаются в шаблоне.
export function applyRuntimeFacts(event, facts, deliveries) {
  const index = event.messages.findLastIndex(message => message.role === "user");
  if (index < 0) return;
  const tools = event.tools ?? {};
  const runtime = { tools: Object.keys(tools).sort(), network: networkFacts(tools, facts),
    workspace: workspaceFacts(tools, facts) };
  if (runtime.workspace && deliveries.length > 0) runtime.workspace.delivery_inputs = deliveries;
  const message = event.messages[index];
  event.messages[index] = { ...message,
    content: [{ type: "text", text: JSON.stringify({ kodex_current_runtime: runtime }) }, ...message.content] };
}

// В текст сообщения попадает отдельный манифест после проверки и размещения файлов.
// Отделяем его от пользовательского текста по метке отправителя и точному хешу.
// Список отражает исходную выдачу. Текущее содержимое каталога доступно через MCP.
export function projectDeliveries(event, readable, commands) {
  const paths = [];
  for (const [position, message] of event.messages.entries()) {
    const digest = message.metadata?.kodexWorkManifest;
    if (message.role !== "user" || message.metadata?.kodexWorkDelivery !== "1" || !digest) continue;
    if (!/^msg_[a-f0-9]{64}$/.test(message.id)) throw new Error("Invalid workspace delivery identity");
    const content = [...message.content];
    const index = content.findLastIndex(part => part.type === "text");
    const text = content[index]?.text ?? "";
    const split = text.lastIndexOf("\n\n");
    const raw = split < 0 ? text : text.slice(split + 2);
    if (createHash("sha256").update(raw).digest("hex") !== digest) throw new Error("Invalid workspace delivery manifest");
    const files = JSON.parse(raw);
    const prefix = "work/delivery-" + message.id + "/";
    for (const file of files) {
      const path = file.working_copy_path;
      if (typeof path !== "string" || !path.startsWith(prefix) ||
          !/^[^/\\\x00-\x1f]+$/.test(path.slice(prefix.length)) || [".", ".."].includes(path.slice(prefix.length))) {
        throw new Error("Invalid workspace delivery path");
      }
      if (readable) paths.push(path);
      if (!commands) delete file.command_path;
    }
    const original = split < 0 ? "" : text.slice(0, split);
    const visible = readable ? JSON.stringify(files) : "[Attachment access denied]";
    content[index] = { ...content[index], text: original ? original + "\n\n" + visible : visible };
    event.messages[position] = { ...message, content };
  }
  return paths;
}
