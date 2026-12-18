import type { RunToolCall } from "@/shared/api/generated/openapi/types.gen";

// Совпадает с закрытой проекцией runtimecontract.ValidPublicWebActivity.
// URL и поисковая фраза выводятся как текст, без перехода и разбора Markdown.
export const privateField =
  /token|secret|passw|authorization|signature|credential|bearer|cookie|api[-_ ]?key|sk-|gh[pousr]_|[a-z0-9_-]{24,}|[=:?#@%]|\p{Cc}/iu;
const failureMessages = new Map([
  [
    "PUBLIC_WEB_INPUT_INVALID",
    ["Некорректный адрес HTTP или HTTPS.", "Invalid HTTP or HTTPS address."],
  ],
  [
    "PUBLIC_WEB_DENIED",
    [
      "Чтение запрещено правилами доступа.",
      "Access policy denied this request.",
    ],
  ],
  [
    "PUBLIC_WEB_CONTENT_UNSUPPORTED",
    [
      "Формат, размер ответа или цепочка перенаправлений не поддерживаются.",
      "Unsupported format, response size or redirect chain.",
    ],
  ],
  [
    "PUBLIC_WEB_UNAVAILABLE",
    ["Не удалось прочитать страницу.", "Could not read the page."],
  ],
]);
export function publicActivityAddress(raw: unknown) {
  if (
    typeof raw !== "string" ||
    !/^https?:\/\//u.test(raw) ||
    raw.length > 2048 ||
    /[?#@\\\s]/.test(raw)
  )
    return;
  try {
    const parsed = new URL(raw);
    const path = decodeURIComponent(parsed.pathname);
    if (
      parsed.username ||
      parsed.password ||
      parsed.port ||
      privateField.test(path) ||
      new TextEncoder().encode(path).length > 512
    )
      return;
    return parsed.href;
  } catch {
    return;
  }
}
export function webReadDetails(call: RunToolCall, locale: string) {
  const ru = locale.startsWith("ru");
  const { method, url, search } = call.safeParameters;
  const source = method === "GET" ? publicActivityAddress(url) : undefined;
  const query =
    source &&
    typeof search === "string" &&
    new TextEncoder().encode(search).length <= 512 &&
    !privateField.test(search) &&
    !/[\\/]/.test(search)
      ? search
      : undefined;
  const input = [
    source ? "GET " + source : "",
    query ? (ru ? "Поиск · " : "Search · ") + query : "",
  ]
    .filter(Boolean)
    .join("\n");
  const match =
    /^(application\/json|text\/(?:html|plain|markdown)) · (0|[1-9]\d{0,4}) B$/.exec(
      call.safeResult,
    );
  const output =
    call.state === "FAILED"
      ? failureMessages.get(call.safeResult)?.[ru ? 0 : 1]
      : call.state === "SUCCEEDED" && match && Number(match[2]) <= 32768
        ? String(match[1]) +
          " · " +
          String(match[2]) +
          (ru ? " байт" : " bytes")
        : undefined;
  return { input, output };
}
