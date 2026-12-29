import { catalogPath, readCatalog } from "./integration-catalog";
import { inflateSync } from "fflate";
import { maxPackageBytes, previewPackageFile } from "./package-file";

const maxArchiveBytes = 8 * 1024 * 1024;
const maxEntries = 2048;
const utf8 = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true });

// ZIP от git archive содержит полный идентификатор коммита в комментарии.
// Это метка, которую можно заменить. Дайджест выбранного файла оператор
// получает независимо, до разбора и применения содержимого.
export interface GitPackageArchive {
  commit: string;
  paths: string[];
  catalog?: string;
  readIndex(
    path: string,
    commit: string,
    digest: string,
  ): ReturnType<typeof readCatalog>;
  preview(
    path: string,
    commit: string,
    digest: string,
  ): ReturnType<typeof previewPackageFile>;
}

function requireArchive(valid: boolean): asserts valid {
  if (!valid) throw new Error("Invalid Git ZIP");
}

function safePath(name: string) {
  const path = name.replace(/\/$/, "");
  return (
    !!path &&
    !/[\\:\p{Cc}\p{Cf}]/u.test(path) &&
    path
      .split("/")
      .every(
        (part) =>
          part.trim() && part.trim() === part && part !== "." && part !== "..",
      )
  );
}

// Читаем один диск ZIP32. Не извлекаем файлы на диск и не раскрываем другие
// записи. Сверяем локальные заголовки с каталогом, исключаем ссылки и дубли.
export async function openGitPackageArchive(
  file: File,
): Promise<GitPackageArchive> {
  requireArchive(
    /\.zip$/i.test(file.name) && file.size > 62 && file.size <= maxArchiveBytes,
  );
  const buffer = await file.arrayBuffer();
  requireArchive(buffer.byteLength === file.size);
  const data = new Uint8Array(buffer);
  const view = new DataView(buffer);
  const u16 = (offset: number) => view.getUint16(offset, true);
  const u32 = (offset: number) => view.getUint32(offset, true);
  const end = [40, 64]
    .map((length) => data.length - 22 - length)
    .find(
      (offset) =>
        offset > 0 &&
        u32(offset) === 0x06054b50 &&
        u16(offset + 20) === data.length - offset - 22,
    );
  requireArchive(end !== undefined);
  const commit = utf8.decode(data.subarray(end + 22));
  requireArchive(/^[a-f0-9]{40}(?:[a-f0-9]{24})?$/.test(commit));
  const count = u16(end + 10);
  const directory = u32(end + 16);
  requireArchive(
    u32(end + 4) === 0 &&
      u16(end + 8) === count &&
      count <= maxEntries &&
      directory + u32(end + 12) === end,
  );
  const paths = new Set<string>();
  const entries = new Map<string, () => File>();
  let cursor = directory;
  for (let i = 0; i < count; i++) {
    requireArchive(cursor + 46 <= end && u32(cursor) === 0x02014b50);
    const flags = u16(cursor + 8);
    const method = u16(cursor + 10);
    const packed = u32(cursor + 20);
    const size = u32(cursor + 24);
    const length = u16(cursor + 28);
    const local = u32(cursor + 42);
    const kind = u16(cursor + 40) & 0xf000;
    const nameEnd = cursor + 46 + length;
    requireArchive(
      length > 0 &&
        length <= 512 &&
        nameEnd <= end &&
        !(flags & ~0x080e) &&
        (method === 0 || method === 8) &&
        u16(cursor + 34) === 0 &&
        (kind === 0 || kind === 0x8000 || kind === 0x4000),
    );
    const name = utf8.decode(data.subarray(cursor + 46, nameEnd));
    const key = name.normalize("NFC").toLowerCase().replace(/\/$/, "");
    requireArchive(safePath(name) && !paths.has(key));
    paths.add(key);
    requireArchive(
      local + 30 + length <= directory &&
        u32(local) === 0x04034b50 &&
        flags === u16(local + 6) &&
        method === u16(local + 8) &&
        length === u16(local + 26) &&
        utf8.decode(data.subarray(local + 30, local + 30 + length)) === name,
    );
    const start = local + 30 + length + u16(local + 28);
    requireArchive(
      start + packed <= directory && (method !== 0 || packed === size),
    );
    if (!(flags & 8))
      requireArchive(u32(local + 18) === packed && u32(local + 22) === size);
    if (
      kind !== 0x4000 &&
      /\.json$/i.test(name) &&
      size > 0 &&
      size <= maxPackageBytes &&
      packed > 0 &&
      packed <= 2 * maxPackageBytes
    ) {
      entries.set(name, () => {
        const input = data.subarray(start, start + packed);
        // Лишний байт позволяет отличить заниженный размер от ровно заполненного буфера.
        const output =
          method === 0
            ? input
            : inflateSync(input, { out: new Uint8Array(size + 1) });
        requireArchive(output.length === size);
        return new File([output], "package.json");
      });
    }
    cursor = nameEnd + u16(cursor + 30) + u16(cursor + 32);
  }
  requireArchive(cursor === end && entries.size > 0);
  const indexes = [...entries.keys()].filter(
    (name) =>
      name === catalogPath ||
      (name.endsWith("/" + catalogPath) && name.split("/").length === 2),
  );
  const catalog = indexes.length === 1 ? indexes[0] : undefined;
  return {
    commit,
    paths: [...entries.keys()],
    catalog,
    async readIndex(path, expectedCommit, digest) {
      const read = entries.get(path);
      requireArchive(
        !!read &&
          catalog === path &&
          commit === expectedCommit &&
          /^[a-f0-9]{64}$/.test(digest),
      );
      const prefix = path.slice(0, -catalogPath.length);
      const index = await readCatalog(read(), digest);
      requireArchive(index.every((entry) => entries.has(prefix + entry.path)));
      return index.map((entry) => ({ ...entry, path: prefix + entry.path }));
    },
    async preview(path, expectedCommit, digest) {
      const read = entries.get(path);
      requireArchive(
        !!read && commit === expectedCommit && /^[a-f0-9]{64}$/.test(digest),
      );
      return previewPackageFile(read(), digest);
    },
  };
}
