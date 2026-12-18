import { detect } from "jschardet";
import {
  canonicalEncoding,
  excelEncodings,
} from "@/shared/lib/preview-encoding";

// До BIFF8 строки LABEL хранятся как байты. У части экспортёров отсутствует
// CODEPAGE. Служебные поля и числовые ячейки исказили бы статистику.
export function legacyExcelPage(
  stream: Uint8Array,
  override?: string,
): number | undefined {
  const view = new DataView(
    stream.buffer,
    stream.byteOffset,
    stream.byteLength,
  );
  if (
    stream.length < 8 ||
    view.getUint16(0, true) !== 0x0809 ||
    view.getUint16(4, true) !== 0x0500
  )
    return;
  const forced = excelEncodings.get(override ?? "");
  const sample = new Uint8Array(16384);
  let used = 0,
    declared: number | undefined;
  const offsets: number[] = [];
  for (let pos = 0; pos + 4 <= stream.length; ) {
    const type = view.getUint16(pos, true);
    const size = view.getUint16(pos + 2, true);
    pos += 4;
    if (pos + size > stream.length) break;
    if (type === 0x42 && size === 2) {
      declared = view.getUint16(pos, true);
      offsets.push(pos);
    }
    if (!forced && type === 0x204 && size > 8 && used < sample.length - 1) {
      const len = Math.min(
        sample.length - used - 1,
        view.getUint16(pos + 6, true),
        size - 8,
      );
      sample.set(stream.subarray(pos + 8, pos + 8 + len), used);
      used += len;
      sample[used++] = 32;
    }
    pos += size;
  }
  let page = forced ?? declared;
  if (!page && used) {
    const guess = detect(sample.subarray(0, used));
    const label = canonicalEncoding(guess.encoding);
    if (label && guess.confidence >= 0.3) page = excelEncodings.get(label);
  }
  // Копия потока существует только в worker. Переключение всегда начинает
  // с исходного Blob. Остальные потоки контейнера не переупаковываются.
  if (forced)
    for (const offset of offsets) view.setUint16(offset, forced, true);
  return page;
}
