import type { RuntimeSelection } from "@/shared/api/generated/openapi/types.gen";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";

export function runtimeProfileOptions(
  profiles: readonly RuntimeSelection[],
): AsyncEntityOption[] {
  return profiles.map((profile) => ({
    ref: profile.ref,
    title: profile.name,
    description: `${profile.provider} · ${profile.model}`,
    meta: profile.revision,
  }));
}

export function selectedOrUnavailable(
  ref: string,
  options: readonly AsyncEntityOption[],
  unavailable: string,
): AsyncEntityOption | undefined {
  if (!ref) return undefined;
  return (
    options.find((item) => item.ref === ref) ?? {
      ref,
      title: ref,
      description: unavailable,
      disabled: true,
    }
  );
}

export function localOptionPage(
  options: readonly AsyncEntityOption[],
  query: string,
  cursor?: string,
  pageSize = 20,
): AsyncEntityOptionPage {
  const normalized = query.trim().toLocaleLowerCase();
  const filtered = normalized
    ? options.filter((item) =>
        [item.title, item.description, item.meta]
          .filter(Boolean)
          .some((value) => value?.toLocaleLowerCase().includes(normalized)),
      )
    : [...options];
  const offset = Number.parseInt(cursor ?? "0", 10);
  const safeOffset = Number.isSafeInteger(offset) && offset >= 0 ? offset : 0;
  const items = filtered.slice(safeOffset, safeOffset + pageSize);
  const nextOffset = safeOffset + items.length;
  return {
    items,
    ...(nextOffset < filtered.length
      ? { nextPageToken: String(nextOffset) }
      : {}),
  };
}
