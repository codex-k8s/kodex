import {
  isNewerRelease,
  isUpdateTag,
  releaseVersion,
} from "@/shared/lib/release-update-tag";

type Selection = "stable" | "rc";

// Как в check-update.mjs select, учитываем только стабильные версии и RC.
// Пустой результат отличается от несогласованного или повреждённого списка.
export function latestTag(raw: unknown, channel: Selection) {
  if (!Array.isArray(raw) || raw.length > 10_000)
    throw Error("UPDATE_TAG_LIST_REJECTED");
  const seen = new Set<string>();
  let latest: { tag: string; version: bigint[] } | undefined;
  for (const tag of raw) {
    if (typeof tag !== "string" || tag.length > 1024)
      throw Error("UPDATE_TAG_LIST_REJECTED");
    if (!isUpdateTag(tag)) continue;
    const version = releaseVersion(tag);
    if (!version || (channel === "stable" && version[3] === 0n)) continue;
    if (seen.has(tag)) throw Error("UPDATE_TAG_LIST_REPEATED");
    seen.add(tag);
    if (!latest || isNewerRelease(version, latest.version))
      latest = { tag, version };
  }
  return latest?.tag;
}
