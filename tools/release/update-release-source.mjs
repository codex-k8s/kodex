import { isUpdateTag, updateLockLimit, updateManifestLimit, updateRepository } from "./update-manifest.mjs";

const origin = "https://github.com";
const releaseAssetOrigin = "https://release-assets.githubusercontent.com";
export const updateAssets = Object.freeze({
  bytes: Object.freeze({ name: "release-manifest.json", limit: updateManifestLimit }),
  signature: Object.freeze({ name: "release-manifest.sig", limit: 64 }),
  releaseLock: Object.freeze({ name: "release-lock.json", limit: updateLockLimit }),
});

async function readAssetBytes(response, limit) {
  if (response.status !== 200 || !response.body) {
    await response.body?.cancel();
    throw new Error(response.status === 404 ? "UPDATE_RELEASE_ASSET_MISSING" : "UPDATE_RELEASE_ASSET_UNAVAILABLE");
  }
  const reader = response.body.getReader();
  const chunks = [];
  let length = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      length += value.byteLength;
      if (length > limit) throw new Error("UPDATE_RELEASE_ASSET_TOO_LARGE");
      chunks.push(value);
    }
    return Buffer.concat(chunks, length);
  } finally {
    await reader.cancel();
  }
}

async function fetchReleaseAsset(tag, file, limit, fetcher, signal) {
  const request = { redirect: "manual", signal };
  const path = "/" + updateRepository + "/releases/download/" + tag.split("/").map(encodeURIComponent).join("/") + "/" + file;
  const response = await fetcher(new URL(path, origin), request);
  if (response.status !== 302) return readAssetBytes(response, limit);

  await response.body?.cancel();
  let download;
  try {
    download = new URL(response.headers.get("location") ?? "");
  } catch {
    throw new Error("UPDATE_RELEASE_REDIRECT_REJECTED");
  }
  if (download.origin !== releaseAssetOrigin || download.username || download.password || download.hash) {
    throw new Error("UPDATE_RELEASE_REDIRECT_REJECTED");
  }
  return readAssetBytes(await fetcher(download, request), limit);
}

// URL строится из закрытых значений. Один redirect ведёт на выделенный
// GitHub origin, а загрузки используют общий срок и отдельные лимиты байтов.
export async function readPublishedUpdate(tag, { fetcher = fetch, signal = AbortSignal.timeout(10000) } = {}) {
  if (!isUpdateTag(tag)) throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  const controller = new AbortController();
  const deadline = AbortSignal.any([signal, controller.signal]);
  const downloads = Object.entries(updateAssets).map(async ([key, { name, limit }]) => [
    key, await fetchReleaseAsset(tag, name, limit, fetcher, deadline),
  ]);
  try {
    return Object.fromEntries(await Promise.all(downloads));
  } catch (error) {
    controller.abort();
    await Promise.allSettled(downloads);
    if (error instanceof Error && /^UPDATE_[A-Z_]+$/.test(error.message)) throw error;
    throw new Error("UPDATE_RELEASE_ASSET_UNAVAILABLE");
  }
}
