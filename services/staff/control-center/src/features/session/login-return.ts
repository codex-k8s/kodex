import {
  appendChatOverlayReturn,
  appendChatReturn,
  homeChatReturn,
} from "@/shared/lib/chat-return";

const storageKey = "kodex.session.login-return";
const slug = /^[a-z][a-z-]{0,47}$/;
const reference = /^[A-Za-z0-9_-]{8,128}$/;
const queryPatterns = {
  tab: slug,
  section: slug,
  view: slug,
  connections: slug,
  artifactRef: reference,
  connectionRef: reference,
  draftRef: reference,
  gateRef: reference,
  planRef: reference,
  projectRef: reference,
  memberRef: reference,
  scheduleRef: reference,
};

export function safeLoginReturnPath(value?: string): string | undefined {
  if (!value || value.length > 4096) return;
  const [location = ""] = value.split("#", 1);
  const queryIndex = location.indexOf("?");
  const path = queryIndex < 0 ? location : location.slice(0, queryIndex);
  if (path === "/") return homeChatReturn(location.slice(path.length));
  if (
    path.length > 2048 ||
    !/^\/(?:[A-Za-z0-9_-]+\/)*[A-Za-z0-9_-]+\/?$/.test(path) ||
    /^\/(?:api|auth|oauth2)(?:\/|$)/i.test(path)
  )
    return;

  const input = new URLSearchParams(
    queryIndex < 0 ? "" : location.slice(queryIndex + 1),
  );
  const result = new URLSearchParams();
  appendChatOverlayReturn(input, result);
  appendChatReturn(path, input, result);
  for (const [key, pattern] of Object.entries(queryPatterns)) {
    const values = input.getAll(key);
    const candidate = values[0];
    if (values.length === 1 && candidate && pattern.test(candidate))
      result.set(key, candidate);
  }
  const query = result.toString();
  return query ? path + "?" + query : path;
}

export function recordLoginReturnPath(
  storage: Pick<Storage, "removeItem" | "setItem">,
  entry?: { state: string; path?: string },
): void {
  const path = safeLoginReturnPath(entry?.path);
  try {
    if (entry && path)
      storage.setItem(storageKey, JSON.stringify({ state: entry.state, path }));
    else storage.removeItem(storageKey);
  } catch {
    // Адрес после входа — подсказка навигации. Авторизация может продолжиться.
  }
}

export function takeLoginReturnPath(
  storage: Pick<Storage, "getItem" | "removeItem">,
  state: string,
): string | undefined {
  try {
    const raw = storage.getItem(storageKey);
    storage.removeItem(storageKey);
    if (!raw || raw.length > 4096) return;
    const entry: unknown = JSON.parse(raw);
    if (
      entry &&
      typeof entry === "object" &&
      "state" in entry &&
      entry.state === state &&
      "path" in entry &&
      typeof entry.path === "string"
    )
      return safeLoginReturnPath(entry.path);
  } catch {
    // При недоступной подсказке действует штатный маршрут после входа.
  }
}
