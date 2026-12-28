// Метка ограничивает запрос текущим режимом. Право проверяет сервер.
let view = "";
export const supportEndedEvent = "kodex:support-ended";
export function setSupportContext(ref: string): void {
  view = ref;
}
export function supportViewRef(): string {
  return view;
}
function scopedURL(path: string): URL | undefined {
  if (!view) return;
  let url: URL;
  try {
    url = new URL(path, window.location.origin);
  } catch {
    return;
  }
  if (
    url.origin !== window.location.origin ||
    !url.pathname.startsWith("/api/v1/") ||
    /^\/api\/v1\/(bootstrap|support|session)(\/|$)/.test(url.pathname)
  )
    return;
  return url;
}
export function supportViewURL(path: string): string {
  const url = scopedURL(path);
  if (!url || url.searchParams.has("supportViewRef")) return path;
  url.searchParams.set("supportViewRef", view);
  return url.pathname + url.search + url.hash;
}
export function scopeSupportRequest(request: Request): boolean {
  const url = scopedURL(request.url);
  if (!url) return true;
  if (!["GET", "HEAD"].includes(request.method)) return false;
  if (!url.searchParams.has("supportViewRef"))
    request.headers.set("X-Kodex-Support-View", view);
  return true;
}
