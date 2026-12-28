import { appendChatReturn } from "@/shared/lib/chat-return";

const pathPattern =
  /^\/(?:projects\/prj_[A-Za-z0-9_-]{1,124}\/)?runs\/run_[A-Za-z0-9_-]{1,124}\/?$/;

// Разбираем весь адрес, чтобы не принять хвост чужого URL за относительную ссылку.
// Пунктуация после адреса остаётся в исходном абзаце.
export const plainRunAddress =
  /(?:^|(?<=[\s(«“"'<>]))(?:[a-zA-Z][\w.+-]*:\/\/[^\s/"'<>]+|[\w.-]+(?::\d+)?)?\/(?:projects\/[^\s/"'<>]+\/)?runs\/run_[^\s"'<>«»“”)]*/gu;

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
  return value.replace(plainRunAddress, (match) => {
    const address = match.replace(/[.,!?;:…]+$/u, "");
    return /[@?#]/.test(address) && !internalRunHref(address)
      ? "—" + match.slice(address.length)
      : match;
  });
}
