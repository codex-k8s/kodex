import assert from "node:assert/strict";
import { test } from "node:test";
import { readPublishedUpdate } from "./update-release-source.mjs";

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
