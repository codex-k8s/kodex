import { isUpdateTag, latestUpdateTag, updateLockLimit, updateManifestLimit, updateRepository } from "./update-manifest.mjs";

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
  return readDownload(response, limit, fetcher, signal);
}

async function readDownload(response, limit, fetcher, signal) {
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
  return readAssetBytes(await fetcher(download, { redirect: "manual", signal }), limit);
}

// URL строится из закрытых значений. Один redirect ведёт на выделенный
// GitHub origin, а загрузки используют общий срок и отдельные лимиты байтов.
export async function readPublishedUpdate(tag, { fetcher = fetch, signal = AbortSignal.timeout(10000), profile } = {}) {
  if (!isUpdateTag(tag)) throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  const controller = new AbortController();
  const deadline = AbortSignal.any([signal, controller.signal]);
  const assets = profile ? await organizationAssets(profile, tag, fetcher, deadline) : undefined;
  const downloads = Object.entries(updateAssets).map(async ([key, { name, limit }]) => [
    key, assets ? await assets(name, limit) : await fetchReleaseAsset(tag, name, limit, fetcher, deadline),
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

// Заголовок авторизации отправляется только API GitHub. Адреса из метаданных
// релиза не используются. Переход на сервер файлов выполняется без заголовков.
function organizationAPI(profile, fetcher, signal) {
  if (process.env.NODE_TLS_REJECT_UNAUTHORIZED === "0") throw new Error("UPDATE_SOURCE_TLS_REJECTED");
  const headers = profile.headers();
  return async (path, binary = false) => {
    const url = new URL("/repos/" + profile.repository + "/" + path, "https://api.github.com");
    const accept = binary ? "application/octet-stream" : "application/vnd.github+json";
    const response = await fetcher(url, { signal, redirect: "manual", headers: { ...headers, accept } });
    if (binary) return response;
    const bytes = await readAssetBytes(response, 1024 * 1024);
    return JSON.parse(new TextDecoder("utf-8", { fatal: true }).decode(bytes));
  };
}

async function organizationAssets(profile, tag, fetcher, signal) {
  const api = organizationAPI(profile, fetcher, signal);
  const release = await api("releases/tags/" + encodeURIComponent(tag));
  if (release?.draft !== false || release.tag_name !== tag || !Array.isArray(release.assets))
    throw new Error("UPDATE_RELEASE_ASSET_MISSING");
  return async (name, limit) => {
    const matches = release.assets.filter((entry) => entry?.name === name);
    const id = matches[0]?.id;
    if (matches.length !== 1 || !Number.isSafeInteger(id) || id < 1)
      throw new Error("UPDATE_RELEASE_ASSET_MISSING");
    return readDownload(await api("releases/assets/" + id, true), limit, fetcher, signal);
  };
}

function revision(value) {
  if (typeof value !== "string" || !/^(?!0{40}$)[a-f0-9]{40}$/u.test(value))
    throw new Error("UPDATE_GIT_REFS_REJECTED");
  return value;
}

// Полный список ограничен тем же бюджетом, что и ls-remote. Для ручного
// выбора сразу читаем точный ref. У аннотированного тега проверяем и объект.
export async function discoverOrganizationTag(profile, selectedTag, fetcher = fetch) {
  const api = organizationAPI(profile, fetcher, AbortSignal.timeout(10000));
  let tag = selectedTag;
  let listed;
  if (tag === undefined) {
    const tags = new Map();
    for (let page = 1; ; page++) {
      const rows = await api("tags?per_page=100&page=" + page);
      if (!Array.isArray(rows) || rows.length > 100 || tags.size + rows.length > 10000)
        throw new Error("UPDATE_GIT_REFS_REJECTED");
      for (const row of rows) {
        if (!isUpdateTag(row?.name) || tags.has(row.name)) throw new Error("UPDATE_GIT_REFS_REJECTED");
        tags.set(row.name, revision(row.commit?.sha));
      }
      if (rows.length < 100) break;
    }
    tag = latestUpdateTag([...tags.keys()], profile.channel);
    if (!tag) return { status: "NO_RELEASE_TAGS" };
    listed = tags.get(tag);
  }
  if (!isUpdateTag(tag)) throw new Error("UPDATE_RELEASE_TAG_REJECTED");
  const ref = await api("git/ref/tags/" + tag.split("/").map(encodeURIComponent).join("/"));
  if (ref?.ref !== "refs/tags/" + tag) throw new Error("UPDATE_GIT_REFS_REJECTED");
  const objectSHA = revision(ref.object?.sha);
  let target = ref.object;
  if (target.type === "tag") {
    const annotated = await api("git/tags/" + objectSHA);
    if (annotated?.sha !== objectSHA || annotated.tag !== tag) throw new Error("UPDATE_GIT_REFS_REJECTED");
    target = annotated.object;
  }
  if (target?.type !== "commit") throw new Error("UPDATE_GIT_REFS_REJECTED");
  const sourceSHA = revision(target.sha);
  if (listed && listed !== sourceSHA) throw new Error("UPDATE_TAG_CHANGED");
  return { status: "TAG_DISCOVERED", tag, sourceSHA, objectSHA };
}
