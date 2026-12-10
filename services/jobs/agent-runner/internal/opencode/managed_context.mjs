import { closeSync, constants, fstatSync, openSync, readFileSync, readSync } from "node:fs";
import { createHash } from "node:crypto";
import { join } from "node:path";

// Текст из текущей ревизии существует только в приватном каталоге экземпляра.
export function readCurrentMemory(home, filename) {
  if (!home || filename !== join(home, "current-memory.txt")) {
    throw new Error("Managed memory path is invalid");
  }
  const memory = readFileSync(filename, "utf8");
  if (Buffer.byteLength(memory) > 10 * 1024 * 1024 || memory.includes("\0")) {
    throw new Error("Managed memory is invalid");
  }
  return memory;
}

// Граница model context меняет временную копию сообщения. Native transcript и
// compaction получают исходный пользовательский текст.
export function applyCurrentMemory(event, memory) {
  if (memory.length === 0) return;
  const index = event.messages.findLastIndex(message => message.role === "user");
  if (index < 0) return;
  const message = event.messages[index];
  event.messages[index] = {
    ...message,
    content: [{ type: "text", text: memory }, ...message.content],
  };
}

// Нативная выдача ссылается на имена текущих навыков, а точные пути остаются в процессе.
export function readCurrentSkills(home, filename) {
  if (!home || filename !== join(home, "current-skills.json")) {
    throw new Error("Managed skill catalog path is invalid");
  }
  const raw = readFileSync(filename, "utf8");
  if (Buffer.byteLength(raw) > 10 * 1024 * 1024) throw new Error("Managed skill catalog is invalid");
  const catalog = JSON.parse(raw);
  if (!Array.isArray(catalog) || catalog.length > 32) throw new Error("Managed skill catalog is invalid");
  const files = new Map(), entries = [];
  for (const { id, name, description, manifest, files: resources } of catalog) {
    if (id !== "skill-" + (entries.length + 1) || typeof name !== "string" ||
        typeof description !== "string" || manifest?.path !== "SKILL.md" || !Array.isArray(resources)) {
      throw new Error("Managed skill entry is invalid");
    }
    let content;
    try {
      content = readSkillResource(manifest);
      if (content.trim() === "") throw new Error("Empty skill manifest");
    } catch {
      throw new Error("Managed skill manifest is invalid");
    }
    const names = resources.map(resource => resource.path);
    files.set(id, new Map(resources.map(resource => [resource.path, resource])));
    entries.push({ id, name, description, path: "skill://" + id + "/SKILL.md", content:
      content + (names.length === 0 ? "" : "\n\nRead a listed resource with read_skill_file, using id " + id +
        " and its exact relative path. Script resources are source text. Execution requires separately authorized workspace commands. Available paths: " + JSON.stringify(names)) });
  }
  const selector = {
    type: "string", enum: entries.map(entry => entry.id),
    description: "Use an ID from the available skills list. The name is its display label.",
  };
  const isSkillTool = name => name === "skill" || name === "read_skill_file";
  const isTool = name => entries.length > 0 && isSkillTool(name);
  // При повторном запросе в том же процессе остаются только действительно
  // возвращённые этим каталогом результаты. После rejoin каталог начинается заново.
  const observed = new Set();
  const receipt = (tool, text) => tool + ":" + createHash("sha256").update(text).digest("hex");
  const observe = event => {
    if (!isTool(event.tool) || event.status !== "completed") return;
    const text = skillResultText(event.result.content);
    if (text !== undefined) observed.add(receipt(event.tool, text));
  };
  const filterHistory = (event, current) => {
    for (const message of event.messages) {
      message.content = message.content.map(part => {
        if (part.type !== "tool-result" || !isSkillTool(part.name)) return part;
        const text = skillResultText(part.result?.value);
        const error = part.result?.type === "error";
        if (!error && current && text !== undefined && observed.has(receipt(part.name, text))) return part;
        return { type: "tool-result", id: part.id, name: part.name, namespace: part.namespace,
          result: { type: "text", value: error ? "Managed skill access is invalid or unavailable."
            : "Load the currently available skill before using its contents." } };
      });
    }
  };
  const allows = (name, input) => {
    if (!input || typeof input !== "object" || Array.isArray(input)) return false;
    const keys = Object.keys(input).sort().join(",");
    return name === "skill" ? keys === "id" && files.has(input.id)
      : keys === "id,path" && files.get(input.id)?.has(input.path) === true;
  };
  return { entries, selector, isTool, allows, observe, filterHistory, fileTool: (Effect, Tool) => ({
    name: "read_skill_file",
    description: "Read a UTF-8 resource from a current skill by its id and exact relative path from the skill tool.",
    options: { codemode: false },
    input: { type: "object", properties: { id: selector, path: { type: "string" } },
      required: ["id", "path"], additionalProperties: false },
    execute: input => Effect.try({
      try: () => {
        if (!allows("read_skill_file", input)) throw new Error("Managed skill resource is unavailable");
        const resource = files.get(input.id).get(input.path);
        const text = readSkillResource(resource);
        return { content: [{ type: "text", text }] };
      },
      catch: () => new Tool.Error({ message: "Managed skill resource is unavailable or not bounded UTF-8 text" }),
    }),
  }) };
}

function skillResultText(content) {
  if (typeof content === "string") return content;
  if (Array.isArray(content) && content.length === 1 && content[0]?.type === "text"
      && typeof content[0].text === "string") return content[0].text;
  return undefined;
}

// Дайджест и предел действуют на фактически прочитанные байты. Бинарные ресурсы не интерпретируются как текст.
function readSkillResource({ path, source, bytes, digest }) {
  const shellSource = path.startsWith("scripts/") && /\.sh$/i.test(path) && /\.sh$/i.test(source);
  if (!Number.isSafeInteger(bytes) || bytes < 0 || bytes > 256 * 1024 ||
      !/^sha256:[a-f0-9]{64}$/.test(digest) || (!shellSource && !/\.(md|txt|json|csv)$/i.test(source))) {
    throw new Error("Managed skill resource is invalid");
  }
  const fd = openSync(source, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
  try {
    const stat = fstatSync(fd);
    if (!stat.isFile() || stat.nlink !== 1 || stat.size !== bytes) throw new Error("Managed skill resource changed");
    const buffer = Buffer.alloc(bytes + 1);
    let read = 0;
    while (read < buffer.length) {
      const count = readSync(fd, buffer, read, buffer.length - read, null);
      if (count === 0) break;
      read += count;
    }
    const content = buffer.subarray(0, read);
    if (read !== bytes || "sha256:" + createHash("sha256").update(content).digest("hex") !== digest) {
      throw new Error("Managed skill resource changed");
    }
    const text = new TextDecoder("utf-8", { fatal: true }).decode(content);
    if (text.includes("\0") || (shellSource && text.startsWith("#!"))) {
      throw new Error("Managed skill resource is not allowed source text");
    }
    return text;
  } finally {
    closeSync(fd);
  }
}
