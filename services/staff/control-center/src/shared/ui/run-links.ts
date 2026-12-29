import { appendChatReturn } from "@/shared/lib/chat-return";

const pathPattern =
  /^\/(?:projects\/prj_[A-Za-z0-9_-]{1,124}\/)?runs\/run_[A-Za-z0-9_-]{1,124}\/?$/;

// Закрывающая скобка может обрамлять ссылку в тексте. Если внутри адреса
// уже была открывающая скобка, проверяем и скрываем значение целиком,
// включая суффикс после неё, например token[]=(part)value.
const runAddressTail =
  /[^\s()\x60"'<>«»“”[\]]*(?:(?:[([]|[)\]](?=[^\s\x60"'<>«»“”.,;:!…)\]]))[^\s\x60"'<>«»“”]*)?/u
    .source;

// Разбираем весь адрес, чтобы не принять хвост чужого URL за относительную ссылку.
// Пунктуация после адреса остаётся в исходном абзаце.
export const plainRunAddress = new RegExp(
  /(?:^|(?<=[\s(«“"'<>]))(?:[a-zA-Z][\w.+-]*:\/\/[^\s/"'<>]+|[\w.-]+(?::\d+)?)?\/(?:projects\/[^\s/"'<>]+\/)?runs\/run_/u
    .source + runAddressTail,
  "gu",
);

// Для скрытия учитываем и адреса, непригодные для перехода. Начинаем с
// границы фрагмента, чтобы не искать суффикс заново на каждом символе.
export const runAddressCandidate = new RegExp(
  /(?:^|(?<=[\s()\x60"'<>«»“”[\]]))[^\s()\x60"'<>«»“”[\]]*\/runs\/run_/u
    .source + runAddressTail,
  "gu",
);

export function internalRunHref(address: string): string | undefined {
  if (typeof location === "undefined") return undefined;
  const { origin, host } = location;
  if (!origin || address.length > 1024 || /[\\%#\s]/.test(address))
    return undefined;
  const relative = address.startsWith(origin + "/")
    ? address.slice(origin.length)
    : address.startsWith(host + "/")
      ? address.slice(host.length)
      : address;
  const [path, query] = relative.split("?");
  if (!path || !pathPattern.test(path)) return undefined;
  if (query === undefined) return path;
  const input = new URLSearchParams(query);
  const validated = new URLSearchParams();
  appendChatReturn(path, input, validated);
  if (
    !validated.size ||
    validated.size !== input.size ||
    relative !== path + "?" + input.toString()
  )
    return undefined;
  return path + "?" + validated.toString();
}

// Подпись, код или краткая сводка не становятся ссылками. Удаляем только
// отклонённый адрес запуска с параметрами, фрагментом или учётными данными.
export function redactRejectedRunAddresses(value: string): string {
  if (!value.includes("/runs/run_") || !/[@?#]/.test(value)) return value;
  return value.replace(runAddressCandidate, (match) => {
    const address = match.replace(/[.,!?;:…]+$/u, "");
    if (!/[@?#]/.test(address) || internalRunHref(address)) return match;
    const assignment = /^[\p{L}_][\p{L}\p{N}_.-]*=/u.exec(address)?.[0] ?? "";
    return assignment + "—" + match.slice(address.length);
  });
}

// Разбор Markdown заканчивает адрес на первой «)». У недоверенной цели
// с параметрами после неё мог остаться видимый хвост. До разбора заменяем
// только такую цель на неактивную, сохраняя подпись и соседние ссылки.
export function redactBrokenRunTargets(value: string): string {
  if (!value.includes("/runs/run_") || !value.includes("](")) return value;
  return value.replace(
    /\]\(((?:(?!\]\(|\)!?\[)[^\s\x60"'<>«»“”])*)\)/gu,
    (match, address: string) => {
      const target = address.replace(/\)+$/u, "");
      return target.includes("/runs/run_") &&
        /[@?#]/.test(target) &&
        target.includes(")")
        ? "](—)"
        : match;
    },
  );
}
