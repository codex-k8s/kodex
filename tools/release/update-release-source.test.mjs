import assert from "node:assert/strict";
import { test } from "node:test";
import { discoverOrganizationTag, readPublishedUpdate } from "./update-release-source.mjs";

const tag = "v1.7.0-rc.2";
const prefix = "/codex-k8s/kodex/releases/download/" + tag + "/";

test("загрузка получает три точных артефакта, включая один redirect GitHub", async () => {
  const calls = new Set();
  const manifest = Buffer.from('{"schema":"fixture"}');
  const signature = Buffer.alloc(64, 1);
  const lock = Buffer.from('{"lock":"fixture"}');
  const files = await readPublishedUpdate(tag, {
    fetcher: (url, options) => {
      calls.add(url.origin + url.pathname);
      assert.equal(options.redirect, "manual");
      assert.ok(options.signal instanceof AbortSignal);
      if (url.pathname === prefix + "release-manifest.json") return new Response(manifest);
      if (url.pathname === prefix + "release-manifest.sig") {
        return Response.redirect("https://release-assets.githubusercontent.com/github-production-release-asset/a", 302);
      }
      if (url.pathname === "/github-production-release-asset/a") return new Response(signature);
      assert.equal(url.pathname, prefix + "release-lock.json");
      return new Response(lock);
    },
  });
  assert.deepEqual(files, { bytes: manifest, signature, releaseLock: lock });
  assert.equal(calls.size, 4);
});

test("точный тег с вложенным именем кодируется в пределах GitHub Release", async () => {
  const requests = [];
  await readPublishedUpdate("preview/team#12", {
    fetcher: (url) => {
      requests.push(url);
      return new Response(Buffer.from("fixture"));
    },
  });
  assert.equal(requests.length, 3);
  assert.ok(requests.every((url) => url.origin === "https://github.com" &&
    url.pathname.startsWith("/codex-k8s/kodex/releases/download/preview/team%2312/") &&
    !url.search && !url.hash));
});

test("перенаправление за разрешённый origin и второе перенаправление блокируются", async () => {
  for (const target of [
    "https://example.invalid/fixture",
    "https://name@release-assets.githubusercontent.com/fixture",
    "https://release-assets.githubusercontent.com:8443/fixture",
  ]) {
    const calls = [];
    await assert.rejects(readPublishedUpdate(tag, {
      fetcher: (url) => {
        calls.push(url.origin);
        return new Response(null, { status: 302, headers: { location: target } });
      },
    }), /UPDATE_RELEASE_REDIRECT_REJECTED/);
    assert.deepEqual(calls, Array(3).fill("https://github.com"));
  }
  await assert.rejects(readPublishedUpdate(tag, {
    fetcher: (url) => Response.redirect(url.hostname === "github.com"
      ? "https://release-assets.githubusercontent.com/fixture"
      : "https://example.invalid/fixture", 302),
  }), /UPDATE_RELEASE_ASSET_UNAVAILABLE/);
});

test("слишком большой артефакт, отсутствующий файл и недопустимое имя тега закрываются", async () => {
  await assert.rejects(readPublishedUpdate(tag, {
    fetcher: (url) => new Response(url.pathname.endsWith(".sig") ? Buffer.alloc(65, 1) : Buffer.from("ok")),
  }), /UPDATE_RELEASE_ASSET_TOO_LARGE/);
  await assert.rejects(readPublishedUpdate(tag, { fetcher: () => new Response(null, { status: 404 }) }), /UPDATE_RELEASE_ASSET_MISSING/);
  await assert.rejects(readPublishedUpdate("v1.7.0/../../other", {
    fetcher: () => assert.fail("Неверный тег не передаётся в транспорт"),
  }), /UPDATE_RELEASE_TAG_REJECTED/);
});

test("ошибка одной загрузки отменяет соседние запросы", async () => {
  const waiting = [];
  await assert.rejects(readPublishedUpdate(tag, {
    fetcher: (url, { signal }) => {
      if (url.pathname.endsWith(".sig")) return new Response(null, { status: 404 });
      waiting.push(signal);
      return new Promise((resolve, reject) => {
        signal.addEventListener("abort", () => reject(signal.reason), { once: true });
      });
    },
  }), /UPDATE_RELEASE_ASSET_MISSING/);
  assert.equal(waiting.length, 2);
  assert.ok(waiting.every((signal) => signal.aborted));
});

test("профиль организации сверяет последнюю страницу тегов с Git ref и исключает beta без точного выбора", async () => {
  const sha = "a".repeat(40);
  const profile = { channel: "rc", repository: "example-org/kodex-fork", headers: () => ({}) };
  const names = Array.from({ length: 100 }, (_, i) => ({ name: "v1.0." + i, commit: { sha } }));
  const next = "v2.0.0-rc.3";
  const requests = [];
  const page = async (url, options) => {
    assert.equal(url.origin, "https://api.github.com");
    assert.equal(options.redirect, "manual");
    assert.equal(options.headers.authorization, undefined);
    const path = url.pathname.substring(("/repos/" + profile.repository + "/").length) + url.search;
    requests.push(path);
    if (path === "tags?per_page=100&page=1") return Response.json(names);
    if (path === "tags?per_page=100&page=2")
      return Response.json([{ name: next, commit: { sha } }, { name: "v3.0.0-beta.1", commit: { sha } }]);
    if (path !== "git/ref/tags/" + next) throw new Error("Unexpected Git ref");
    return Response.json({ ref: "refs/tags/" + next, object: { type: "commit", sha } });
  };
  assert.deepEqual(await discoverOrganizationTag(profile, undefined, page),
    { status: "TAG_DISCOVERED", tag: next, sourceSHA: sha, objectSHA: sha });
  assert.equal(requests.length, 3);
  await assert.rejects(discoverOrganizationTag(profile, undefined, () => Response.json(names)), /UPDATE_GIT_REFS_REJECTED/);
  await assert.rejects(discoverOrganizationTag(profile, undefined, (url, options) =>
    url.pathname.endsWith("/tags") ? page(url, options) :
      Response.json({ ref: "refs/tags/" + next, object: { type: "commit", sha: "b".repeat(40) } })), /UPDATE_TAG_CHANGED/);
});
