import {
  docxPagesFromXml,
  paginateWordText,
  parseDocumentXml,
  maximumDocumentPreviewBytes,
} from "./document-preview";
import type { OfficeImportResult } from "./document-import.worker";

const formats = new Map([
  ["pdf", "application/pdf"],
  ["doc", "application/msword"],
  [
    "docx",
    "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
  ],
  ["xls", "application/vnd.ms-excel"],
  ["xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"],
  ["ods", "application/vnd.oasis.opendocument.spreadsheet"],
  ["odt", "application/vnd.oasis.opendocument.text"],
  [
    "pptx",
    "application/vnd.openxmlformats-officedocument.presentationml.presentation",
  ],
]);

export const documentImportLimit = 64 * 1024;
const maximumCharacters = 2 * 1024 * 1024;
const maximumParts = 500;

export function documentFormat(
  file: Pick<File, "name" | "type">,
): string | undefined {
  const extension = /\.([a-z0-9]+)$/i.exec(file.name)?.[1]?.toLowerCase();
  if (extension && formats.has(extension)) return extension;
  if (extension === "csv" && file.type === "application/vnd.ms-excel")
    return undefined;
  const type = file.type.split(";")[0]?.trim().toLowerCase();
  return [...formats].find(([, mime]) => type === mime)?.[0];
}

export function isUnsupportedArchive(
  file: Pick<File, "name" | "type">,
): boolean {
  if (documentFormat(file)) return false;
  return (
    /\.(zip|docm|xlsm|xlsb|ppt|pptm|odp|dotx|xltx|ppsx)$/i.test(file.name) ||
    /^application\/(?:zip|x-zip-compressed|vnd\.(?:ms-powerpoint|ms-(?:word|excel|powerpoint)\.|openxmlformats-officedocument\.|oasis\.opendocument\.))/i.test(
      file.type,
    )
  );
}

export interface DocumentPart {
  kind: "sheet" | "section" | "page" | "slide";
  name: string;
  text: string;
}

export class DocumentImportError extends Error {
  constructor(
    readonly reason:
      | "access"
      | "empty"
      | "restricted"
      | "large"
      | "invalid"
      | "timeout",
  ) {
    super("Document import failed");
  }
}

async function pdfText(
  bytes: ArrayBuffer,
  signal: AbortSignal,
): Promise<DocumentPart[]> {
  const [
    { GlobalWorkerOptions, getDocument, PermissionFlag },
    { default: workerUrl },
  ] = await Promise.all([
    import("pdfjs-dist"),
    import("pdfjs-dist/build/pdf.worker.min.mjs?url"),
  ]);
  signal.throwIfAborted();
  GlobalWorkerOptions.workerSrc = workerUrl;
  const task = getDocument({
    data: bytes,
    enableXfa: false,
    useWasm: false,
    useWorkerFetch: false,
    maxImageSize: 8_000_000,
    stopAtErrors: true,
    verbosity: 0,
  });
  const destroy = () => {
    void task.destroy().catch(() => undefined);
  };
  signal.addEventListener("abort", destroy, { once: true });
  try {
    const pdf = await task.promise;
    const permissions = await pdf.getPermissions();
    if (permissions && !permissions.has(PermissionFlag.COPY))
      throw new DocumentImportError("restricted");
    if (pdf.numPages > maximumParts) throw new DocumentImportError("large");
    const parts: DocumentPart[] = [];
    let remaining = maximumCharacters;
    for (let index = 1; index <= pdf.numPages; index++) {
      signal.throwIfAborted();
      const page = await pdf.getPage(index);
      const stream = page.streamTextContent() as ReadableStream<
        Awaited<ReturnType<typeof page.getTextContent>>
      >;
      const reader = stream.getReader();
      let text = "";
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const item of value.items) {
          if (!("str" in item)) continue;
          remaining -= item.str.length + 1;
          if (remaining < 0) throw new DocumentImportError("large");
          text += item.str + (item.hasEOL ? "\n" : " ");
        }
      }
      parts.push({ kind: "page", name: String(index), text });
      page.cleanup();
    }
    return parts;
  } finally {
    signal.removeEventListener("abort", destroy);
    destroy();
  }
}

function officeText(bytes: ArrayBuffer, format: string, signal: AbortSignal) {
  return new Promise<OfficeImportResult>((resolve, reject) => {
    const worker = new Worker(
      new URL("./document-import.worker.ts", import.meta.url),
      { type: "module" },
    );
    function stop() {
      signal.removeEventListener("abort", cancel);
      worker.terminate();
    }
    function cancel() {
      stop();
      reject(new DocumentImportError("timeout"));
    }
    signal.addEventListener("abort", cancel, { once: true });
    worker.onerror = () => {
      stop();
      reject(new DocumentImportError("invalid"));
    };
    worker.onmessage = ({ data }: MessageEvent<OfficeImportResult>) => {
      stop();
      resolve(data);
    };
    worker.postMessage({ bytes, format }, [bytes]);
  });
}

function sections(pages: string[]): DocumentPart[] {
  return pages.map((text, index) => ({
    kind: "section",
    name: String(index + 1),
    text,
  }));
}

function paragraphText(nodes: Iterable<Element>): string {
  const lines: string[] = [];
  let remaining = maximumCharacters;
  for (const node of nodes) {
    const text = node.textContent;
    remaining -= text.length + 1;
    if (remaining < 0) throw new DocumentImportError("large");
    lines.push(text);
  }
  return lines.join("\n");
}

function officeParts(result: OfficeImportResult): DocumentPart[] {
  switch (result.kind) {
    case "error":
      throw new DocumentImportError(result.reason);
    case "sheets":
      return result.parts;
    case "doc":
      return sections(paginateWordText(result.text));
    case "docx":
      return sections(docxPagesFromXml(parseDocumentXml(result.xml)));
    case "odt": {
      const doc = parseDocumentXml(result.xml);
      const body = doc.getElementsByTagNameNS(
        "urn:oasis:names:tc:opendocument:xmlns:office:1.0",
        "text",
      )[0];
      if (!body) throw new DocumentImportError("invalid");
      const lines = [
        ...body.getElementsByTagNameNS(
          "urn:oasis:names:tc:opendocument:xmlns:text:1.0",
          "*",
        ),
      ].filter((node) => node.localName === "p" || node.localName === "h");
      return sections(paginateWordText(paragraphText(lines)));
    }
    case "pptx": {
      let remaining = maximumCharacters;
      return result.slides.flatMap(({ name, xml }) => {
        const doc = parseDocumentXml(xml);
        if (
          ["0", "false"].includes(
            doc.documentElement.getAttribute("show") ?? "",
          )
        )
          return [];
        const paragraphs = doc.getElementsByTagNameNS(
          "http://schemas.openxmlformats.org/drawingml/2006/main",
          "p",
        );
        const text = paragraphText(paragraphs);
        remaining -= text.length;
        if (remaining < 0) throw new DocumentImportError("large");
        return [{ kind: "slide", name, text }];
      });
    }
  }
}

export async function importDocument(
  file: File,
  controller: AbortController,
): Promise<DocumentPart[]> {
  if (file.size > maximumDocumentPreviewBytes)
    throw new DocumentImportError("large");
  const format = documentFormat(file);
  if (!file.size || !format) throw new DocumentImportError("invalid");
  const timer = setTimeout(() => controller.abort(), 15_000);
  const { signal } = controller;
  try {
    const bytes = await file.arrayBuffer();
    signal.throwIfAborted();
    const parts =
      format === "pdf"
        ? await pdfText(bytes, signal)
        : officeParts(await officeText(bytes, format, signal));
    signal.throwIfAborted();
    let remaining = maximumCharacters;
    if (parts.length > maximumParts) throw new DocumentImportError("large");
    for (const part of parts) {
      remaining -= part.text.length;
      if (remaining < 0) throw new DocumentImportError("large");
      part.text = part.text
        .replace(/\r\n?/g, "\n")
        .replace(/[\p{Cc}]/gu, (char) =>
          char === "\n" || char === "\t" ? char : " ",
        )
        .trimEnd();
    }
    if (!parts.some((part) => part.text.trim()))
      throw new DocumentImportError("empty");
    return parts;
  } catch (error) {
    if (signal.aborted) throw new DocumentImportError("timeout");
    throw error;
  } finally {
    clearTimeout(timer);
  }
}
