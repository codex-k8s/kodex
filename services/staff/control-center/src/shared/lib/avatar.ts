import type { InjectionKey } from "vue";

export const chatAgentAvatarLookup: InjectionKey<
  (agentRef: string) => string | undefined
> = Symbol("chat-agent-avatar");

export function avatarInitials(name: string): string {
  const words = name.trim().split(/\s+/u).filter(Boolean);
  return (
    words
      .slice(0, 2)
      .map((word) => Array.from(word)[0] ?? "")
      .join("")
      .toLocaleUpperCase("ru-RU") || "AI"
  );
}

export function avatarTone(seed: string): number {
  let hash = 0;
  for (const character of seed)
    hash = (hash * 31 + (character.codePointAt(0) ?? 0)) | 0;
  return Math.abs(hash) % 6;
}

export function chatAvatarPath(value?: string | null): string | undefined {
  const path = value?.trim();
  return path &&
    /^\/api\/v1\/artifacts\/[A-Za-z0-9_-]{8,96}(?:\/revisions\/[A-Za-z0-9_-]{8,96})?\/content\?purpose=PREVIEW$/u.test(
      path,
    )
    ? path
    : undefined;
}

export function resourceIconPath(value?: string): string | undefined {
  return value &&
    /^\/api\/v1\/artifacts\/[A-Za-z0-9_-]{8,96}\/revisions\/[A-Za-z0-9_-]{8,96}\/content\?purpose=PREVIEW$/.test(
      value,
    )
    ? value
    : undefined;
}
