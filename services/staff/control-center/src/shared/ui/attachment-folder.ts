import type {
  Artifact,
  AttachmentSet,
} from "@/shared/api/generated/openapi/types.gen";
import type { AttachmentUploadQueueItem } from "./attachment-composer";

export const folderLabels = {
  ru: {
    choose: "Выбрать папку на устройстве",
    title: "Пути файлов по номерам вложений",
    remove: (name: string) => `Убрать «${name}» из вложений`,
    hint: "Проверьте все файлы. Оригиналы будут загружены в проект по отдельности. Этот список, включая имя папки, станет частью сообщения перед вашим текстом.",
    confirm: "Загрузить файлы и добавить список к сообщению",
    cancel: "Убрать папку",
    invalid:
      "Не удалось однозначно определить пути. Уберите повторы и файлы с недопустимыми именами.",
    tooLong:
      "Сообщение вместе со списком превышает 32 768 символов. Сократите текст или уберите часть файлов.",
    changed: "Набор вложений изменился. Уберите папку и выберите её заново.",
    missing:
      "После перезагрузки выберите папку заново. Пути и файлы папки не восстановлены.",
    skip: "Продолжить без папки",
  },
  en: {
    choose: "Choose a folder on this device",
    title: "File paths by attachment number",
    remove: (name: string) => `Remove “${name}” from attachments`,
    hint: "Review all files. The originals will be uploaded separately to the project. This list, including the folder name, will appear before your message text.",
    confirm: "Upload files and include the list in the message",
    cancel: "Remove folder",
    invalid:
      "Some paths are ambiguous. Remove duplicates and files with invalid names.",
    tooLong:
      "The message and list exceed 32,768 characters. Shorten the message or remove some files.",
    changed: "The attachments changed. Remove the folder and select it again.",
    missing:
      "Select the folder again after reloading. Its paths and files were not restored.",
    skip: "Continue without folder",
  },
};

// Каждая строка начинается с позиции вложения. В имени запрещены переносы строк.
export function folderAttachmentMap(
  items: readonly AttachmentUploadQueueItem[],
  title: string,
): string | undefined {
  const paths = new Set<string>();
  const entries = [];
  let root: string | undefined;
  for (const [index, item] of items.entries()) {
    const path = item.relativePath;
    if (
      !path ||
      path !== item.file.webkitRelativePath ||
      /[\\\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/u.test(path)
    )
      return;
    const parts = path.split("/");
    root ??= parts[0];
    if (
      parts.length < 2 ||
      parts[0] !== root ||
      parts.at(-1) !== item.name ||
      parts.some(
        (part) =>
          !part ||
          part !== part.trim() ||
          part === "." ||
          part === ".." ||
          /^[a-z]:/iu.test(part) ||
          new TextEncoder().encode(part).length > 255,
      ) ||
      paths.has(path)
    )
      return;
    paths.add(path);
    entries.push(`${String(index + 1)}. ${path}`);
  }
  if (
    !entries.length ||
    [...paths].some((path) => {
      let slash = path.lastIndexOf("/");
      while (slash > 0) {
        if (paths.has(path.slice(0, slash))) return true;
        slash = path.lastIndexOf("/", slash - 1);
      }
      return false;
    })
  )
    return;
  return [title, ...entries].join("\n");
}

export function messageWithFolder(task: string, map?: string): string {
  if (!map) return task.trim();
  // Граница блока длиннее любой последовательности тильд в имени.
  let length = 3;
  for (const match of map.matchAll(/~+/gu))
    length = Math.max(length, match[0].length + 1);
  const fence = "~".repeat(length);
  return [fence, map, fence, "", task.trim()].join("\n");
}

// Заголовок из задания остаётся в пределах 240 байт даже для четырёхбайтовых символов.
export function folderRunTitle(task: string): string {
  return Array.from(task.trim().replace(/\s+/gu, " ")).slice(0, 60).join("");
}

// Сверяем локальные байты с результатом штатной загрузки до включения в набор.
export async function folderFileDigest(file: File): Promise<string> {
  const hash = await crypto.subtle.digest("SHA-256", await file.arrayBuffer());
  return (
    "sha256:" +
    Array.from(new Uint8Array(hash), (byte) =>
      byte.toString(16).padStart(2, "0"),
    ).join("")
  );
}

export function folderMatchesSet(
  items: readonly AttachmentUploadQueueItem[],
  pins: WeakMap<File, Artifact>,
  set: AttachmentSet | undefined,
  project: string | undefined,
  ref: string | undefined,
): boolean {
  if (
    !project ||
    !ref ||
    !set ||
    set.ref !== ref ||
    set.state !== "FINALIZED" ||
    set.superseded ||
    set.purpose !== "RUN_INPUT" ||
    set.source !== "CONTROL_CENTER" ||
    set.projectRef !== project ||
    !set.manifestDigest ||
    !/^[a-f0-9]{64}$/u.test(set.manifestDigest) ||
    !items.length ||
    set.itemCount !== items.length ||
    !Array.isArray(set.items) ||
    set.items.length !== items.length ||
    set.totalSizeBytes !==
      items.reduce((total, item) => total + item.size, 0) ||
    new Set(items.map((item) => item.artifactRef)).size !== items.length
  )
    return false;
  return items.every((item, index) => {
    const pin = pins.get(item.file);
    const saved = set.items[index];
    return (
      !!pin &&
      !!saved &&
      !!item.artifactRef &&
      item.state === "UPLOADED" &&
      pin.projectRef === project &&
      Number.isSafeInteger(pin.revision) &&
      pin.revision > 0 &&
      Number.isSafeInteger(pin.version) &&
      pin.version > 0 &&
      pin.ref === item.artifactRef &&
      saved.artifactRef === pin.ref &&
      saved.position === index + 1 &&
      saved.artifactRevision === pin.revision &&
      saved.artifactVersion === pin.version &&
      saved.displayName === item.name &&
      saved.sizeBytes === item.size &&
      saved.digest === pin.digest
    );
  });
}
