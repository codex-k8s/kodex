import { CFB } from "xlsx";
import { strToU8, zipSync } from "fflate";
import { afterEach, describe, expect, it, vi } from "vitest";
import { getDocument } from "pdfjs-dist/legacy/build/pdf.mjs";
import { renderOfficePdf } from "./office-pdf-render";

const relationships =
  "http://schemas.openxmlformats.org/officeDocument/2006/relationships";
const packageRelationships =
  "http://schemas.openxmlformats.org/package/2006/relationships";
function source(kind: "docx" | "pptx", extra: Record<string, Uint8Array> = {}) {
  const word = kind === "docx";
  const file = word ? "word/document.xml" : "ppt/presentation.xml";
  const format = word
    ? "wordprocessingml.document"
    : "presentationml.presentation";
  const files: Record<string, Uint8Array> = {
    "[Content_Types].xml": strToU8(
      `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/${file}" ContentType="application/vnd.openxmlformats-officedocument.${format}.main+xml"/></Types>`,
    ),
    "_rels/.rels": strToU8(
      `<Relationships xmlns="${packageRelationships}"><Relationship Id="rel1" Type="${relationships}/officeDocument" Target="${file}"/></Relationships>`,
    ),
  };
  if (word) {
    files[file] = strToU8(
      `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="${relationships}"><w:body><w:p><w:r><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:b/></w:rPr><w:t>Проверка</w:t></w:r></w:p><w:p><w:hyperlink r:id="rLink"><w:r><w:t>Подпись ссылки</w:t></w:r></w:hyperlink></w:p><w:sectPr><w:pgSz w:w="12000" w:h="15000"/></w:sectPr></w:body></w:document>`,
    );
    files["word/_rels/document.xml.rels"] = strToU8(
      `<Relationships xmlns="${packageRelationships}"><Relationship Id="rLink" Type="${relationships}/hyperlink" Target="https://invalid.example/hidden" TargetMode="External"/></Relationships>`,
    );
  } else {
    const p = "http://schemas.openxmlformats.org/presentationml/2006/main";
    files[file] = strToU8(
      `<p:presentation xmlns:p="${p}" xmlns:r="${relationships}"><p:sldIdLst><p:sldId id="256" r:id="r1"/></p:sldIdLst><p:sldSz cx="12192000" cy="6858000"/></p:presentation>`,
    );
    files["ppt/_rels/presentation.xml.rels"] = strToU8(
      `<Relationships xmlns="${packageRelationships}"><Relationship Id="r1" Type="${relationships}/slide" Target="slides/slide1.xml"/></Relationships>`,
    );
    files["ppt/slides/slide1.xml"] = strToU8(
      `<p:sld xmlns:p="${p}" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="320000" y="350000"/><a:ext cx="5000000" cy="2500000"/></a:xfrm></p:spPr><p:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="2400"/><a:t>Проверка</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
    );
  }
  return zipSync({ ...files, ...extra });
}
// Контейнер старой презентации с одним текстовым слайдом.
function legacyPresentation() {
  const cfb = CFB as {
    utils: {
      cfb_new(): object;
      cfb_add(doc: object, key: string, bytes: Buffer): void;
    };
    write(doc: object, options: { type: "buffer" }): Buffer;
  };
  const doc = cfb.utils.cfb_new();
  const user = Buffer.alloc(20);
  user.writeUInt32LE(0x0ff60000);
  user.writeUInt32LE(20, 8);
  user.writeUInt32LE(0xe391c05f, 12);
  function record(type: number, payload: Buffer, container = false) {
    const header = Buffer.alloc(8);
    header.writeUInt16LE(container ? 15 : 0);
    header.writeUInt16LE(type, 2);
    header.writeUInt32LE(payload.length, 4);
    return Buffer.concat([header, payload]);
  }
  const text = record(4000, Buffer.from("Проверка", "utf16le"));
  const slide = record(
    1006,
    Buffer.concat([record(3999, Buffer.alloc(4)), text]),
    true,
  );
  cfb.utils.cfb_add(doc, "Current User", user);
  cfb.utils.cfb_add(doc, "PowerPoint Document", slide);
  return cfb.write(doc, { type: "buffer" });
}

afterEach(() => vi.unstubAllGlobals());
describe("Обособленная подготовка PDF", () => {
  it.each([
    ["docx", 600, 750],
    ["pptx", 960, 540],
    ["ppt", 720, 540],
  ] as const)(
    "читает %s с кириллицей в штатном PDF.js без сетевых обращений",
    async (kind, width, height) => {
      const request = vi.fn(() => {
        throw new Error("Unexpected network request");
      });
      vi.stubGlobal("fetch", request);
      const bytes = await renderOfficePdf(
        kind,
        kind === "ppt" ? legacyPresentation() : source(kind),
      );
      expect(request).not.toHaveBeenCalled();
      const task = getDocument({
        data: bytes,
        useWasm: false,
        useWorkerFetch: false,
        enableXfa: false,
        verbosity: 0,
      });
      try {
        const result = await task.promise;
        expect(result.numPages).toBe(1);
        const first = await result.getPage(1);
        const view = first.getViewport({ scale: 1 });
        expect(view.width).toBeCloseTo(width);
        expect(view.height).toBeCloseTo(height);
        const text = (await first.getTextContent()).items
          .map((item) => ("str" in item ? item.str : ""))
          .join("");
        expect(text).toContain("Проверка");
        if (kind === "docx") expect(text).toContain("Подпись ссылки");
        expect(await result.getJSActions()).toBeNull();
        expect(request).not.toHaveBeenCalled();
      } finally {
        await task.destroy();
      }
    },
  );
  it("отвергает неверный тип, макросы и пустые двоичные файлы", async () => {
    await expect(renderOfficePdf("docx", source("pptx"))).rejects.toThrow();
    await expect(
      renderOfficePdf(
        "pptx",
        source("pptx", { "ppt/vbaProject.bin": strToU8("macro") }),
      ),
    ).rejects.toThrow();
    await expect(renderOfficePdf("doc", new Uint8Array())).rejects.toThrow();
    await expect(renderOfficePdf("ppt", source("pptx"))).rejects.toThrow();
  });
});
