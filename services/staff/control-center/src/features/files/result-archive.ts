import { Zip, ZipPassThrough } from "fflate";
import type { VfsNode } from "@/shared/api/generated/openapi/types.gen";
import { downloadArtifactRevision } from "@/shared/api/generated/openapi/sdk.gen";
import { requestSignal } from "@/shared/api/client";
import { unwrap } from "@/shared/api/problem";
import { artifactContentAdmitted } from "@/shared/api/artifact-admission";
import { loadVfsPage } from "./vfs";
import { validSegment, type ResultFolder } from "./result-folder";

// Обход идёт по страницам авторизованного каталога. Нельзя строить ZIP
// из уже загруженных сообщений чата или пропускать недоступные версии.
async function* walk(
  folder: ResultFolder,
  signal: AbortSignal,
  path = folder.path,
  prefix = folder.name,
  depth = 1,
): AsyncGenerator<{ node: VfsNode; name: string }> {
  const tokens = new Set<string>();
  const names = new Set<string>();
  let pageToken: string | undefined;
  let total: number | undefined;
  do {
    signal.throwIfAborted();
    const page = await loadVfsPage({
      projectRef: folder.projectRef,
      path,
      query: "",
      pageToken,
      pageSize: 100,
      signal,
    });
    total ??= page.total;
    if (page.total !== total || !page.items.length)
      throw new Error("Result directory changed");
    for (const node of page.items) {
      const key = node.name.normalize("NFC").toLowerCase();
      if (
        !validSegment(node.name) ||
        /[. ]$|:/.test(node.name) ||
        names.has(key) ||
        node.lifecycleState !== "ACTIVE" ||
        node.parentPath !== path ||
        node.runRef !== folder.runRef ||
        node.projectRef !== folder.projectRef
      )
        throw new Error("Invalid or ambiguous result name");
      names.add(key);
      const name = prefix + "/" + node.name;
      if (node.directory) {
        if (
          depth >= 16 ||
          node.kind !== "DIRECTORY" ||
          node.path !== path + "/dir:" + node.name
        )
          throw new Error("Invalid directory boundary");
        yield* walk(folder, signal, node.path, name, depth + 1);
      } else {
        if (
          node.resourceKind !== "ARTIFACT" ||
          node.kind !== "RESULT" ||
          node.path !== path + "/" + node.entityRef ||
          !/^[a-zA-Z0-9_-]+$/.test(node.entityRef) ||
          !/^[a-zA-Z0-9_-]+$/.test(node.revisionRef) ||
          !/^sha256:[0-9a-f]{64}$/.test(node.digest) ||
          !node.nextActions.includes("DOWNLOAD") ||
          !artifactContentAdmitted(node.scanState)
        )
          throw new Error("Unavailable result revision");
        yield { node, name };
      }
    }
    pageToken = page.nextPageToken;
    if (pageToken && tokens.has(pageToken))
      throw new Error("Repeated result cursor");
    if (pageToken) tokens.add(pageToken);
  } while (pageToken);
  if (names.size !== total) throw new Error("Incomplete result directory");
}

// Храним только сведения, необходимые для сверки при нажатии «Скачать».
// За время сборки доступ к уже прочитанному файлу мог измениться.
function identity(node: VfsNode, name: string) {
  return JSON.stringify([name, node.revisionRef, node.digest, node.sizeBytes]);
}

function archiveCheck(folder: ResultFolder, files: Map<string, string>) {
  return async (signal: AbortSignal) => {
    const remaining = new Map(files);
    for await (const { node, name } of walk(folder, signal)) {
      if (remaining.get(node.entityRef) !== identity(node, name))
        throw new Error("Result archive changed");
      remaining.delete(node.entityRef);
    }
    signal.throwIfAborted();
    if (remaining.size) throw new Error("Incomplete result archive");
  };
}

export async function resultArchive(folder: ResultFolder, signal: AbortSignal) {
  if (
    !validSegment(folder.name) ||
    /[. ]$|:/.test(folder.name) ||
    folder.path !==
      `/projects/${folder.projectRef}/runs/${folder.runRef}/workspace/results/dir:${folder.name}`
  )
    throw new Error("Invalid result directory");
  const parts: Blob[] = [];
  let bytes = 0;
  const files = new Map<string, string>();
  const stream = { finished: false };
  const zip = new Zip((error, data, final) => {
    if (error) throw error;
    bytes += data.length;
    if (bytes >= 0xffffffff) throw new Error("ZIP64 required");
    parts.push(new Blob([data.slice()]));
    stream.finished = final;
  });
  try {
    for await (const { node, name } of walk(folder, signal)) {
      if (files.has(node.entityRef)) throw new Error("Repeated result file");
      files.set(node.entityRef, identity(node, name));
      if (files.size >= 65535 || node.sizeBytes + bytes >= 0xffffffff)
        throw new Error("ZIP64 required");
      const { data } = await unwrap(
        downloadArtifactRevision({
          path: { artifactRef: node.entityRef, revisionRef: node.revisionRef },
          query: { purpose: "DOWNLOAD" },
          parseAs: "blob",
          signal: requestSignal(signal),
        }),
      );
      signal.throwIfAborted();
      if (!(data instanceof Blob) || data.size !== node.sizeBytes)
        throw new Error("Invalid result revision size");
      // Размер сам по себе не подтверждает, что получена выбранная версия.
      // Проверяем один документ перед добавлением в ZIP, без кеша содержимого.
      const content = await data.arrayBuffer();
      signal.throwIfAborted();
      const digest = new Uint8Array(
        await crypto.subtle.digest("SHA-256", content),
      );
      signal.throwIfAborted();
      const hex = Array.from(digest, (byte) =>
        byte.toString(16).padStart(2, "0"),
      ).join("");
      if ("sha256:" + hex !== node.digest)
        throw new Error("Invalid result revision digest");
      const entry = new ZipPassThrough(name);
      zip.add(entry);
      for (let offset = 0; offset < data.size; offset += 1 << 20) {
        signal.throwIfAborted();
        entry.push(
          new Uint8Array(
            content,
            offset,
            Math.min(1 << 20, data.size - offset),
          ),
        );
      }
      entry.push(new Uint8Array(), true);
    }
    zip.end();
    signal.throwIfAborted();
    if (!stream.finished || !files.size)
      throw new Error("Incomplete result archive");
    return {
      body: new Blob(parts, { type: "application/zip" }),
      verify: archiveCheck({ ...folder }, files),
    };
  } finally {
    zip.terminate();
  }
}
