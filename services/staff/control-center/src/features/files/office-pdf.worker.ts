import type { OfficePdfKind } from "@/shared/lib/document-preview";
import { renderOfficePdf } from "./office-pdf-render";

// Блокируем сетевые интерфейсы до передачи документа конвертеру.
// Модули и шрифты уже находятся в составе этого Worker.
for (const name of [
  "fetch",
  "XMLHttpRequest",
  "WebSocket",
  "WebTransport",
  "EventSource",
  "Worker",
  "SharedWorker",
  "importScripts",
])
  Object.defineProperty(globalThis, name, {
    value: undefined,
    configurable: false,
    writable: false,
  });

self.onmessage = async ({
  data,
}: MessageEvent<{ kind: OfficePdfKind; bytes: ArrayBuffer }>) => {
  self.onmessage = null;
  try {
    const pdf = await renderOfficePdf(data.kind, new Uint8Array(data.bytes));
    self.postMessage(pdf, { transfer: [pdf] });
  } catch {
    // Исключения библиотек могут включать фрагменты документа.
    self.postMessage(null);
  }
};
