import { unzipSync } from "fflate";
import { NO_FONT, Ream, resolveFamilyKey, type FontProvider } from "reamkit";
import {
  maximumDocumentPreviewBytes,
  type OfficePdfKind,
} from "@/shared/lib/document-preview";

// Шрифты входят только в файл конвертера. Ни имя шрифта, ни язык документа
// не должны влиять на сетевые запросы, в том числе к собственному серверу.
const sources = import.meta.glob<string>(
  "/node_modules/@pages-js/fonts/fonts/{Carlito,LiberationSans,LiberationSerif,LiberationMono}-*.ttf",
  { eager: true, import: "default", query: "?inline" },
);
const families = {
  arimo: "LiberationSans",
  tinos: "LiberationSerif",
  cousine: "LiberationMono",
  carlito: "Carlito",
  // У Caladea нет кириллицы.
  caladea: "LiberationSerif",
  notoserif: "LiberationSerif",
};

function previewFonts(): FontProvider {
  const fonts = new Map<string, Uint8Array>();
  return {
    id: "bundled",
    resolve({ family, script, bold, italic }) {
      if (script) return Promise.resolve(NO_FONT);
      const faceName = families[resolveFamilyKey(family)];
      const style =
        (bold ? "Bold" : "") + (italic ? "Italic" : "") || "Regular";
      const file = faceName + "-" + style + ".ttf";
      let bytes = fonts.get(file);
      if (!bytes) {
        const source = sources["/node_modules/@pages-js/fonts/fonts/" + file];
        if (!source?.startsWith("data:") || !source.includes(";base64,"))
          throw new Error("Missing bundled preview font");
        bytes = Uint8Array.from(
          atob(source.slice(source.indexOf(",") + 1)),
          (c) => c.charCodeAt(0),
        );
        fonts.set(file, bytes);
      }
      return Promise.resolve({
        kind: "bytes" as const,
        bytes,
        faceName,
        providerId: "bundled",
      });
    },
  };
}

function checkSource(kind: OfficePdfKind, bytes: Uint8Array) {
  if (bytes.length === 0 || bytes.length > maximumDocumentPreviewBytes)
    throw new Error("Office preview size out of range");
  if (kind === "doc" || kind === "ppt") {
    if (![208, 207, 17, 224, 161, 177, 26, 225].every((v, i) => bytes[i] === v))
      throw new Error("Expected compound document");
    return;
  }
  // Читаем только каталог ZIP, без распаковки. Ограничиваем расход памяти
  // строже серверной проверки и исключаем неоднозначный выбор документа.
  const entries = new Set<string>();
  let total = 0;
  unzipSync(bytes, {
    filter: ({ name, originalSize }) => {
      const key = name.toLowerCase();
      total += originalSize;
      if (
        entries.size >= 512 ||
        originalSize > maximumDocumentPreviewBytes ||
        total > 64 * 1024 * 1024 ||
        entries.has(key) ||
        /(^\/|\\|(?:^|\/)\.\.(?:\/|$)|vbaproject\.bin$|\/activex\/)/.test(key)
      )
        throw new Error("Invalid Office preview package");
      entries.add(key);
      return false;
    },
  });
  if (
    !entries.has(kind === "docx" ? "word/document.xml" : "ppt/presentation.xml")
  )
    throw new Error("Office preview body missing");
}

// Вызывается одноразовым Worker. Доступны только байты и локальные шрифты.
// Результат читается как PDF в canvas без аннотаций, форм и обработки ссылок.
export async function renderOfficePdf(kind: OfficePdfKind, bytes: Uint8Array) {
  checkSource(kind, bytes);
  const document = Ream.parse(bytes);
  if (document.format !== kind) throw new Error("Office preview type mismatch");
  const pdf = await document.convert("pdf", {
    fontProviders: [previewFonts()],
    fontFetch: () => {
      throw new Error("Remote fonts disabled");
    },
    embedSource: false,
    outline: false,
  });
  if (pdf.byteLength === 0 || pdf.byteLength > 32 * 1024 * 1024)
    throw new Error("Office PDF size out of range");
  return pdf.slice().buffer;
}
