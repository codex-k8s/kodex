export const taskMarker = "{{task_message}}";

export type InstructionLimitKind = "agent" | "plan" | "template";

// maxLength команды API учитывает кодовые точки. Отдельно проверяются байты
// исходного шаблона у рендера и меньший объём операции в плане помощника.
export function instructionSize(text: string, kind: InstructionLimitKind) {
  const bytes = new TextEncoder().encode(text).length;
  const byteLimit = kind === "plan" ? 65536 : 100000;
  const characterLimit = kind === "agent" ? 65536 : undefined;
  const characters =
    characterLimit && text.length > characterLimit
      ? Array.from(text).length
      : undefined;
  return {
    bytes,
    byteLimit,
    characterLimit,
    characters,
    valid:
      bytes <= byteLimit &&
      (!characters || !characterLimit || characters <= characterLimit),
  };
}

function* actions(source: string) {
  let index = 0;
  while ((index = source.indexOf("{{", index)) !== -1) {
    const start = index;
    index += 2;
    if (source[index] === "-" && /\s/.test(source[index + 1] ?? "")) index++;
    while (/\s/.test(source[index] ?? "")) index++;
    if (source.startsWith("/*", index)) {
      const close = source.indexOf("*/", index + 2);
      if (close < 0) return;
      index = close + 2;
      continue;
    }
    const body = index;
    let quote = "";
    for (; index < source.length; index++) {
      const ch = source[index];
      if (quote) {
        if (ch === quote) quote = "";
        else if (ch === "\\" && quote !== "`") index++;
      } else if (ch === "'" || ch === '"' || ch === "`") {
        quote = ch;
      } else if (source.startsWith("}}", index)) {
        const expression = source.slice(body, index).replace(/\s-$/, "").trim();
        index += 2;
        yield { start, body, expression };
        break;
      }
    }
  }
}

// Предварительная подсказка для редактора. Валидацию дерева шаблона и
// публикацию выполняет Control Plane. Текст самого задания сюда не передаётся.
export function taskPosition(source: string) {
  let depth = 0;
  let invalid = false;
  const markers: number[] = [];
  const previous: Array<{ start: number; end: number }> = [];
  for (const { start, body, expression } of actions(source)) {
    if (expression === "end") {
      depth = Math.max(0, depth - 1);
      continue;
    }
    if (/^(?:if|with|range|define|block)\b/.test(expression)) depth++;
    if (expression === "task_message") {
      markers.push(start);
      if (depth !== 0) invalid = true;
    } else if (/^(?:\.task|slot\s+(?:"PURPOSE"|`PURPOSE`))$/.test(expression)) {
      previous.push({ start: body, end: body + expression.length });
      if (depth !== 0) invalid = true;
    } else if (
      /\btask_message\b|(?:^|\s|\()\.task\b/.test(
        expression.replace(/"(?:\\.|[^"\\])*"|`[^`]*`/g, ""),
      )
    )
      invalid = true;
  }
  const first = markers[0];
  const valid = !invalid && markers.length === 1 && previous.length === 0;
  const replace =
    !invalid && !markers.length && previous.length === 1
      ? previous[0]
      : undefined;
  const missing = !markers.length && !previous.length && !invalid;
  return {
    valid,
    missing,
    replace,
    duplicate: markers.length + previous.length > 1,
    line:
      valid && first !== undefined
        ? source.slice(0, first).split("\n").length
        : undefined,
  };
}

export function insertTask(source: string) {
  const { replace, missing } = taskPosition(source);
  if (replace)
    return (
      source.slice(0, replace.start) +
      "task_message" +
      source.slice(replace.end)
    );
  return missing ? [source, taskMarker].filter(Boolean).join("\n\n") : source;
}

// Ориентир в байтах UTF-8 одинаков для локального текста и серверной сборки.
// Это не измерение провайдера и не основание для ограничения длины шаблона.
export function contextEstimate(text: string) {
  const bytes = new TextEncoder().encode(text).length;
  return { bytes, tokens: Math.ceil(bytes / 3) };
}
