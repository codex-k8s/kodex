<script setup lang="ts">
import { opaqueRefPattern, workflowRefPattern } from "@/shared/ui/safe-summary";
import { useServerMessage } from "@/shared/ui/server-message";
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import {
  internalRunHref,
  plainRunAddress,
  redactBrokenRunTargets,
  redactRejectedRunAddresses,
  runAddressCandidate,
} from "./run-links";

import type { InlineToken } from "@/shared/ui/safe-markdown";
import SafeMarkdownInline from "@/shared/ui/SafeMarkdownInline.vue";
import SafeStructuredData from "@/shared/ui/SafeStructuredData.vue";

type MarkdownBlock =
  | { type: "paragraph" | "quote"; tokens: InlineToken[] }
  | { type: "heading"; level: number; tokens: InlineToken[] }
  | { type: "code"; text: string }
  | { type: "unordered-list" | "ordered-list"; items: InlineToken[][] }
  | { type: "table"; header: InlineToken[][]; rows: InlineToken[][][] };

const props = defineProps<{
  content: string;
  literal?: boolean;
  hideEffectMarker?: boolean;
  preview?: boolean;
}>();

const { t } = useI18n();

function safeText(value: string): string {
  if (props.literal) return value;
  // Публичное имя команды совпадает с формой служебной ссылки на запуск.
  return redactRejectedRunAddresses(value).replace(opaqueRefPattern, (ref) =>
    ref === "run_workspace_tool" ? ref : "—",
  );
}

function executionLocalPath(raw: string): string | undefined {
  let path = raw.trim().split(/[?#]/, 1)[0] ?? "";
  if (path.startsWith("file:")) {
    try {
      const url = new URL(path);
      if (url.hostname) return undefined;
      path = url.pathname;
    } catch {
      return undefined;
    }
  }
  if (path.startsWith("//") || /^[a-z][a-z0-9+.-]*:/i.test(path))
    return undefined;
  try {
    const decoded = decodeURIComponent(path);
    const normalized = new URL(decoded, "https://execution.invalid/").pathname;
    if (
      /^\/?workspace(?:\/|$)/.test(decoded) ||
      /^\/workspace(?:\/|$)/.test(normalized) ||
      /^(?:\.\/)*\.kodex\/outbox(?:\/|$)/.test(decoded)
    )
      return path;
  } catch {
    return undefined;
  }
  return undefined;
}

function safeHref(raw: string): string | undefined {
  const href = raw.trim();
  if (href.includes("/runs/run_")) return internalRunHref(href);
  // У версии и заявки процесса нет маршрута для прямого перехода.
  if (workflowRefPattern.test(href)) return undefined;
  if (
    (href.startsWith("/") && !href.startsWith("//") && !href.includes("\\")) ||
    href.startsWith("#")
  )
    return href;
  try {
    const parsed = new URL(href);
    return ["https:", "http:", "mailto:"].includes(parsed.protocol)
      ? parsed.toString()
      : undefined;
  } catch {
    return undefined;
  }
}

// Короткие значения занимают ширину текста, а длинные сохраняют место для переноса.
function compactCell(tokens: InlineToken[]): boolean {
  return tokens.reduce((length, token) => length + token.text.length, 0) <= 14;
}

function appendText(tokens: InlineToken[], value: string): void {
  if (props.literal) {
    tokens.push({ type: "text", text: value });
    return;
  }
  let offset = 0;
  for (const match of value.matchAll(plainRunAddress)) {
    const address = match[0].replace(/[.,!?;:…]+$/u, "");
    const href = internalRunHref(address);
    if (match.index > offset)
      tokens.push({
        type: "text",
        text: safeText(value.slice(offset, match.index)),
      });
    if (href) {
      const text = t("runs.openSourceRun");
      tokens.push(
        props.preview ? { type: "text", text } : { type: "link", text, href },
      );
    } else {
      tokens.push({
        type: "text",
        text: /[@?#]/.test(address) ? "—" : safeText(address),
      });
    }
    offset = match.index + address.length;
  }
  if (offset < value.length)
    tokens.push({ type: "text", text: safeText(value.slice(offset)) });
}

const markup =
  /(!?)\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)|`([^`]+)`|\*\*([^*]+)\*\*|(?<![\p{L}\p{N}_])__([^_]+)__(?![\p{L}\p{N}_])|(?<!\*)\*([^*]+)\*(?!\*)|(?<![\p{L}\p{N}_])_([^_]+)_(?![\p{L}\p{N}_])/u;
// В base64url есть и дефис, и подчёркивание. Пропускаем адрес или ссылку
// целиком при поиске разметки, чтобы appendText проверил исходную цель.
const inlinePattern = new RegExp(
  `(${plainRunAddress.source}|${opaqueRefPattern.source})|${markup.source}|(${runAddressCandidate.source})`,
  "gu",
);

function parseInline(raw: string): InlineToken[] {
  const source = props.literal ? raw : redactBrokenRunTargets(raw);
  const tokens: InlineToken[] = [];
  let cursor = 0;
  for (const match of source.matchAll(inlinePattern)) {
    const [
      ,
      reference,
      image,
      label,
      address,
      code,
      strong,
      bold,
      emphasis,
      italic,
      candidate,
    ] = match;
    if (reference || candidate) continue;
    const index = match.index;
    if (index > cursor) appendText(tokens, source.slice(cursor, index));

    if (label !== undefined) {
      if (image === "!") {
        // У изображений показываем только альтернативный текст.
        tokens.push({ type: "text", text: safeText(label) });
      } else {
        const localPath = executionLocalPath(address ?? "");
        if (localPath) {
          // Локальный путь не доказывает привязку к опубликованному artifact.
          tokens.push(
            { type: "text", text: safeText(label) + " " },
            { type: "code", text: safeText(localPath) },
          );
        } else {
          const href = safeHref(address ?? "");
          tokens.push(
            href && !props.preview
              ? { type: "link", text: safeText(label), href }
              : { type: "text", text: safeText(label) },
          );
        }
      }
    } else if (code !== undefined) {
      tokens.push({ type: "code", text: safeText(code) });
    } else if (strong !== undefined || bold !== undefined) {
      tokens.push({
        type: "strong",
        text: safeText(strong ?? bold ?? ""),
      });
    } else {
      tokens.push({
        type: "emphasis",
        text: safeText(emphasis ?? italic ?? ""),
      });
    }
    cursor = index + match[0].length;
  }
  if (cursor < source.length) appendText(tokens, source.slice(cursor));
  return tokens.length ? tokens : [{ type: "text", text: safeText(source) }];
}

function tableCells(line: string): string[] {
  return line
    .trim()
    .replace(/^\||\|$/g, "")
    .split("|")
    .map((cell) => cell.trim());
}

function isTableDivider(line: string): boolean {
  const cells = tableCells(line);
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}

function standaloneEffectMarker(line: string): boolean {
  return (
    props.hideEffectMarker &&
    /^ {0,3}<!-- kodex-effect:eff_[0-9a-f]{32} -->[ \t]*$/.test(line)
  );
}

function parseBlocks(source: string): MarkdownBlock[] {
  const lines = source.replace(/\r\n?/g, "\n").split("\n");
  const blocks: MarkdownBlock[] = [];
  for (let index = 0; index < lines.length; ) {
    const line = lines[index] ?? "";
    if (!line.trim() || standaloneEffectMarker(line)) {
      index += 1;
      continue;
    }
    const fence = /^(`{3,}|~{3,})/.exec(line.trim())?.[0];
    if (fence) {
      const code: string[] = [];
      index += 1;
      while (index < lines.length) {
        const codeLine = lines[index] ?? "";
        const trimmed = codeLine.trim();
        if (trimmed.startsWith(fence) && /^(`+|~+)$/.test(trimmed)) break;
        code.push(codeLine);
        index += 1;
      }
      if (index < lines.length) index += 1;
      blocks.push({ type: "code", text: safeText(code.join("\n")) });
      continue;
    }
    const heading = /^(#{1,4})\s+(.+)$/.exec(line);
    if (heading) {
      blocks.push({
        type: "heading",
        level: heading[1]?.length ?? 2,
        tokens: parseInline(heading[2] ?? ""),
      });
      index += 1;
      continue;
    }
    if (
      line.includes("|") &&
      index + 1 < lines.length &&
      isTableDivider(lines[index + 1] ?? "")
    ) {
      const header = tableCells(line).map(parseInline);
      const rows: InlineToken[][][] = [];
      index += 2;
      while (index < lines.length && (lines[index] ?? "").includes("|")) {
        rows.push(tableCells(lines[index] ?? "").map(parseInline));
        index += 1;
      }
      blocks.push({ type: "table", header, rows });
      continue;
    }
    if (/^\s*[-*]\s+/.test(line)) {
      const items: InlineToken[][] = [];
      while (index < lines.length && /^\s*[-*]\s+/.test(lines[index] ?? "")) {
        items.push(
          parseInline((lines[index] ?? "").replace(/^\s*[-*]\s+/, "")),
        );
        index += 1;
      }
      blocks.push({ type: "unordered-list", items });
      continue;
    }
    if (/^\s*\d+[.)]\s+/.test(line)) {
      const items: InlineToken[][] = [];
      while (
        index < lines.length &&
        /^\s*\d+[.)]\s+/.test(lines[index] ?? "")
      ) {
        items.push(
          parseInline((lines[index] ?? "").replace(/^\s*\d+[.)]\s+/, "")),
        );
        index += 1;
      }
      blocks.push({ type: "ordered-list", items });
      continue;
    }
    if (/^\s*>\s?/.test(line)) {
      const quote: string[] = [];
      while (index < lines.length && /^\s*>\s?/.test(lines[index] ?? "")) {
        quote.push((lines[index] ?? "").replace(/^\s*>\s?/, ""));
        index += 1;
      }
      blocks.push({ type: "quote", tokens: parseInline(quote.join(" ")) });
      continue;
    }

    const paragraph = [line.trim()];
    index += 1;
    while (index < lines.length && (lines[index] ?? "").trim()) {
      const next = lines[index] ?? "";
      if (
        standaloneEffectMarker(next) ||
        /^\s*(?:`{3,}|~{3,})|^#{1,4}\s|^\s*[-*]\s+|^\s*\d+[.)]\s+|^\s*>\s?/.test(
          next,
        ) ||
        (next.includes("|") && isTableDivider(lines[index + 1] ?? ""))
      )
        break;
      paragraph.push(next.trim());
      index += 1;
    }
    blocks.push({
      type: "paragraph",
      tokens: parseInline(paragraph.join(" ")),
    });
  }
  return blocks;
}

function parseStructuredResult(source: string): object | undefined {
  let candidate = source.trim();
  const fenced = /^```json\s*([\s\S]*?)\s*```$/i.exec(candidate);
  if (fenced) candidate = fenced[1] ?? "";
  if (!candidate.startsWith("{") && !candidate.startsWith("["))
    return undefined;
  try {
    const parsed: unknown = JSON.parse(candidate);
    return typeof parsed === "object" && parsed !== null ? parsed : undefined;
  } catch {
    return undefined;
  }
}

const structuredResult = computed(() =>
  props.literal ? undefined : parseStructuredResult(props.content),
);
const blocks = computed(() =>
  structuredResult.value === undefined
    ? parseBlocks(props.literal ? props.content : serverMessage(props.content))
    : [],
);
const serverMessage = useServerMessage();
</script>

<template>
  <div class="safe-markdown">
    <SafeStructuredData
      v-if="structuredResult !== undefined"
      :value="structuredResult"
    />
    <template v-else>
      <template v-for="(block, blockIndex) in blocks" :key="blockIndex">
        <component :is="`h${block.level}`" v-if="block.type === 'heading'">
          <SafeMarkdownInline :tokens="block.tokens" />
        </component>
        <pre
          v-else-if="block.type === 'code'"
          :tabindex="preview ? -1 : undefined"
        ><code>{{ block.text }}</code></pre>
        <component
          :is="block.type === 'ordered-list' ? 'ol' : 'ul'"
          v-else-if="
            block.type === 'ordered-list' || block.type === 'unordered-list'
          "
        >
          <li v-for="(item, itemIndex) in block.items" :key="itemIndex">
            <SafeMarkdownInline :tokens="item" />
          </li>
        </component>
        <blockquote v-else-if="block.type === 'quote'">
          <SafeMarkdownInline :tokens="block.tokens" />
        </blockquote>
        <div
          v-else-if="block.type === 'table'"
          class="markdown-table-wrap"
          :tabindex="preview ? -1 : 0"
        >
          <table>
            <thead>
              <tr>
                <th
                  v-for="(cell, cellIndex) in block.header"
                  :key="cellIndex"
                  :class="{ 'markdown-table-compact': compactCell(cell) }"
                >
                  <SafeMarkdownInline :tokens="cell" />
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(row, rowIndex) in block.rows" :key="rowIndex">
                <td
                  v-for="(cell, cellIndex) in row"
                  :key="cellIndex"
                  :class="{ 'markdown-table-compact': compactCell(cell) }"
                >
                  <SafeMarkdownInline :tokens="cell" />
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else-if="block.type === 'paragraph'">
          <SafeMarkdownInline :tokens="block.tokens" />
        </p>
      </template>
    </template>
  </div>
</template>

<style scoped>
.safe-markdown {
  min-width: 0;
  overflow-wrap: anywhere;
}
.safe-markdown :where(h1, h2, h3, h4) {
  margin: 14px 0 7px;
  font-size: 1rem;
  letter-spacing: 0;
}
.safe-markdown :where(p, ul, ol, blockquote) {
  margin: 7px 0;
}
.safe-markdown :where(ul, ol) {
  padding-left: 22px;
}
.safe-markdown blockquote {
  padding-left: 12px;
  border-left: 3px solid var(--border-strong, var(--border));
  color: var(--muted);
}
.safe-markdown code,
.safe-markdown :deep(code:where(.markdown-inline-code)) {
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--panel);
  font-family: "IBM Plex Mono", monospace;
}
.safe-markdown pre {
  max-width: 100%;
  padding: 12px;
  overflow: auto;
  border-radius: 6px;
  background: var(--panel);
  white-space: pre-wrap;
}
.safe-markdown pre code {
  padding: 0;
  background: transparent;
}
.markdown-table-wrap {
  min-width: 0;
  max-width: 100%;
  overflow-x: auto;
}
.safe-markdown table {
  width: 100%;
  border-collapse: collapse;
}
.safe-markdown :where(th, td) {
  min-width: 10rem;
  padding: 7px 9px;
  border: 1px solid var(--border);
  text-align: left;
  vertical-align: top;
}
/* Длинный заголовок может переноситься над короткими значениями. */
.safe-markdown :where(th) {
  min-width: 6rem;
  text-wrap: balance;
}
.safe-markdown .markdown-table-compact {
  min-width: 0;
  white-space: nowrap;
}
</style>
