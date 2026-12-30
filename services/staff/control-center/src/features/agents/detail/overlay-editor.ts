import { parse, stringify } from "smol-toml";
import type {
  ConfigOverlayField,
  ConfigOverlaySchema,
} from "@/shared/api/generated/openapi/types.gen";
import type {
  CodeEditorCompletionContext,
  CodeEditorCompletionItem,
  CodeEditorHover,
} from "./code-editor";

function validPreference(
  field: ConfigOverlayField,
  value: unknown,
): value is string | boolean | number {
  if (field.valueType === "integer")
    return (
      typeof value === "number" &&
      Number.isSafeInteger(value) &&
      field.minimum !== undefined &&
      field.maximum !== undefined &&
      value >= field.minimum &&
      value <= field.maximum
    );
  return (
    typeof value === field.valueType &&
    field.allowedValues.includes(String(value))
  );
}
function parsedOverlay(content: string, schema: ConfigOverlaySchema) {
  if (
    new TextEncoder().encode(content).length > schema.maximumBytes ||
    content.includes("\0") ||
    new TextDecoder().decode(new TextEncoder().encode(content)) !== content
  )
    throw new Error("Overlay size or encoding is invalid");
  try {
    // The parser preserves TOML integer kinds here; floats must not become integer settings.
    const exact = parse(content, { integersAsBigInt: true });
    function checkNumericKind(value: unknown): void {
      if (
        typeof value === "number" ||
        (typeof value === "bigint" &&
          (value > BigInt(Number.MAX_SAFE_INTEGER) ||
            value < BigInt(Number.MIN_SAFE_INTEGER)))
      )
        throw new Error("Overlay integer is invalid");
      if (value && typeof value === "object")
        for (const item of Object.values(value)) checkNumericKind(item);
    }
    checkNumericKind(exact);
    return parse(content);
  } catch {
    throw new Error("Overlay TOML syntax is invalid");
  }
}
export function overlayEffort(
  content: string,
  schema: ConfigOverlaySchema,
): string | undefined {
  try {
    const value = parsedOverlay(content, schema).model_reasoning_effort;
    return value === undefined
      ? ""
      : typeof value === "string"
        ? value
        : undefined;
  } catch {
    return undefined;
  }
}
export function changeOverlayEffort(
  content: string,
  schema: ConfigOverlaySchema,
  effort: string,
): string {
  return changeOverlayPreference(
    content,
    schema,
    "model_reasoning_effort",
    effort,
  );
}
const localWindows = "context.local_windows";
function validLocalKey(key: string) {
  return /^opencode-[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\/[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u.test(
    key,
  );
}
function checkLocalWindows(value: unknown) {
  if (!value || typeof value !== "object" || Array.isArray(value))
    throw new Error("Local windows table required");
  const entries = Object.entries(value);
  if (
    !entries.length ||
    entries.length > 128 ||
    entries.some(
      ([key, n]) =>
        !validLocalKey(key) ||
        typeof n !== "number" ||
        !Number.isSafeInteger(n) ||
        n < 1025 ||
        n > 2000000,
    )
  )
    throw new Error("Invalid local window");
}
export function overlayPreference(
  content: string,
  schema: ConfigOverlaySchema,
  key: string,
  selection?: string,
): string | undefined {
  try {
    const field = schema.fields.find((item) => item.key === key);
    if (!field) return undefined;
    let value: unknown = parsedOverlay(content, schema);
    for (const part of key.split(".")) {
      if (value === undefined) return "";
      if (!value || typeof value !== "object" || Array.isArray(value))
        return undefined;
      value = (value as Record<string, unknown>)[part];
    }
    if (key === localWindows && value !== undefined) {
      if (!selection || !validLocalKey(selection)) return undefined;
      checkLocalWindows(value);
      value = (value as Record<string, unknown>)[selection];
    }
    if (value === undefined) return "";
    return validPreference(field, value) ? String(value) : undefined;
  } catch {
    return undefined;
  }
}
export function changeOverlayPreference(
  content: string,
  schema: ConfigOverlaySchema,
  key: string,
  value: string,
  selection?: string,
): string {
  const field = schema.fields.find((item) => item.key === key);
  if (
    !field ||
    (value &&
      (field.valueType === "integer"
        ? !/^[1-9][0-9]*$/.test(value) || !validPreference(field, Number(value))
        : !field.allowedValues.includes(value)))
  )
    throw new Error("Overlay preference is unavailable");
  const parsed = parsedOverlay(content, schema);
  function check(value: unknown, prefix: string): void {
    if (!value || typeof value !== "object" || Array.isArray(value))
      throw new Error("Overlay field is invalid");
    for (const [key, item] of Object.entries(value)) {
      const path = prefix + key;
      if (prefix === "context." && key === "local_windows") {
        checkLocalWindows(item);
        continue;
      }
      if (path === localWindows) throw new Error("Invalid local table");
      if (path === field?.key) continue;
      const descriptor = schema.fields.find((entry) => entry.key === path);
      if (descriptor) {
        if (!validPreference(descriptor, item))
          throw new Error("Overlay field is invalid");
      } else if (
        schema.fields.some((entry) => entry.key.startsWith(`${path}.`))
      )
        check(item, `${path}.`);
      else throw new Error("Overlay field is forbidden");
    }
  }
  check(parsed, "");
  const parts = key.split(".");
  const leaf = parts.pop();
  if (!leaf || parts.length > 1) throw new Error("Overlay field is invalid");
  let target = parsed;
  for (const part of parts) {
    if (!target[part]) target[part] = {};
    const table = target[part];
    if (!table || typeof table !== "object" || Array.isArray(table))
      throw new Error("Overlay field is invalid");
    target = table as typeof parsed;
  }
  if (key === localWindows) {
    if (!selection || !validLocalKey(selection))
      throw new Error("Invalid local model");
    const windows = { ...(target[leaf] as Record<string, number> | undefined) };
    if (value) windows[selection] = Number(value);
    else Reflect.deleteProperty(windows, selection);
    if (Object.keys(windows).length) {
      checkLocalWindows(windows);
      target[leaf] = windows;
    } else Reflect.deleteProperty(target, leaf);
    return stringify(parsed);
  }
  if (value)
    target[leaf] =
      field.valueType === "integer"
        ? Number(value)
        : field.valueType === "boolean"
          ? value === "true"
          : value;
  else Reflect.deleteProperty(target, leaf);
  return stringify(parsed);
}
function markerPath(content: string): string | undefined {
  const marker = "__kodex_completion_probe__";
  try {
    const parsed = parse(`${content}\n${marker} = true\n`);
    const paths: string[] = [];
    function visit(value: unknown, path: string): void {
      if (!value || typeof value !== "object" || Array.isArray(value)) return;
      for (const [key, item] of Object.entries(value)) {
        if (key === marker && item === true) paths.push(path);
        else visit(item, `${path}${key}.`);
      }
    }
    visit(parsed, "");
    return paths.length === 1 ? paths[0] : undefined;
  } catch {
    return undefined;
  }
}
function fieldPath(key: string): string | undefined {
  try {
    let value: unknown = parse(`${key} = true`);
    const path: string[] = [];
    while (value !== true) {
      if (!value || typeof value !== "object" || Array.isArray(value))
        return undefined;
      const entries = Object.entries(value);
      if (entries.length !== 1 || !entries[0]) return undefined;
      path.push(entries[0][0]);
      value = entries[0][1];
    }
    return path.join(".");
  } catch {
    return undefined;
  }
}
export function overlayCompletions(
  schema: ConfigOverlaySchema,
  query: string,
  context?: CodeEditorCompletionContext,
): CodeEditorCompletionItem[] {
  if (!context) return [];
  const start = context.content.lastIndexOf("\n", context.cursor - 1) + 1;
  const scope = markerPath(context.content.slice(0, start));
  if (scope === undefined) return [];
  const line = context.content.slice(start, context.cursor);
  const separator = line.indexOf("=");
  if (separator >= 0) {
    const key = fieldPath(line.slice(0, separator).trim());
    const field = schema.fields.find(
      (item) => item.key === scope + (key ?? ""),
    );
    return (
      field?.allowedValues.map((value) => ({
        label: value,
        apply: field.valueType === "string" ? JSON.stringify(value) : value,
        detail: field.description,
        type: "constant",
      })) ?? []
    );
  }
  return schema.fields
    .filter(
      (field) =>
        field.key.startsWith(scope) &&
        field.key.slice(scope.length).startsWith(query.replace(/^"/, "")),
    )
    .map((field) => ({
      label: field.key.slice(scope.length),
      apply: field.completion.startsWith(scope)
        ? field.completion.slice(scope.length)
        : field.completion,
      detail: field.description,
      type: "property",
    }));
}
export function overlayHover(
  schema: ConfigOverlaySchema,
  content: string,
  position: number,
): CodeEditorHover | undefined {
  const start = content.lastIndexOf("\n", position - 1) + 1;
  const end = content.indexOf("\n", position);
  const line = content.slice(start, end < 0 ? undefined : end);
  const separator = line.indexOf("=");
  if (separator < 0 || position > start + separator) return undefined;
  const key = fieldPath(line.slice(0, separator).trim());
  const scope = markerPath(content.slice(0, start));
  if (!key || scope === undefined) return undefined;
  const field = schema.fields.find((item) => item.key === scope + key);
  return field
    ? {
        from: start,
        to: start + separator,
        text: `${field.description}\n${field.hover}\n${field.allowedValues.join(" · ")}`,
      }
    : undefined;
}
