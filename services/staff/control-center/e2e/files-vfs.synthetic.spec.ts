import { createHash } from "node:crypto";
import { expect, test, type Page, type Route } from "@playwright/test";
import { zipSync, strToU8 } from "fflate";
import { CFB, utils, write } from "xlsx";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import { syntheticAssistantRuntimeConfig } from "./fixtures/assistant-runtime-config";
import { forwardSyntheticStaticRequest } from "./synthetic-runtime-route";
import type {
  VfsNode,
  VfsUploadTarget,
} from "../src/shared/api/generated/openapi/types.gen";

function pdf(): Buffer {
  const texts = Array.from(
    { length: 8 },
    (_, index) =>
      `BT /F1 22 Tf 55 720 Td (${index === 0 ? "First" : String(index + 1)} fixture page) Tj ET`,
  );
  const children = texts.map((_, index) => `${String(4 + index * 2)} 0 R`);
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    `<< /Type /Pages /Kids [${children.join(" ")}] /Count ${String(texts.length)} >>`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
    ...texts.flatMap((text, index) => [
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents ${String(5 + index * 2)} 0 R >>`,
      `<< /Length ${String(text.length)} >>\nstream\n${text}\nendstream`,
    ]),
  ];
  let body = "%PDF-1.4\n";
  const offsets = ["0000000000 65535 f \n"];
  for (const [index, object] of objects.entries()) {
    offsets.push(`${String(body.length).padStart(10, "0")} 00000 n \n`);
    body += `${String(index + 1)} 0 obj\n${object}\nendobj\n`;
  }
  return Buffer.from(
    `${body}xref\n0 ${String(offsets.length)}\n${offsets.join("")}trailer\n<< /Size ${String(offsets.length)} /Root 1 0 R >>\nstartxref\n${String(body.length)}\n%%EOF\n`,
  );
}
function doc(): Buffer {
  const first = "First fixture page\r";
  const second = "\fSecond fixture page\r";
  const third = "Третья страница\r";
  const word = Buffer.alloc(1024);
  const textOffset = 440;
  const thirdStart = textOffset + first.length + second.length;
  const textEnd = thirdStart + third.length * 2;
  const formattingPage = 512;
  const formattingOffset = 4;
  const clxOffset = 16;
  word.writeUInt16LE(0xa5ec);
  word.writeUInt16LE(0xc1, 2);
  word.writeUInt32LE(first.length + second.length + third.length, 0x4c);
  word.writeUInt32LE(formattingOffset, 0x102);
  word.writeUInt32LE(12, 0x106);
  word.writeUInt32LE(clxOffset, 0x1a2);
  word.writeUInt32LE(33, 0x1a6);
  word.write(first + second, textOffset);
  word.write(third, thirdStart, "utf16le");

  // Третий абзац задаёт разрыв через PapxFkp. В тексте есть только первый разрыв.
  word.writeUInt32LE(textOffset, formattingPage);
  word.writeUInt32LE(textOffset + first.length, formattingPage + 4);
  word.writeUInt32LE(thirdStart, formattingPage + 8);
  word.writeUInt32LE(textEnd, formattingPage + 12);
  word.writeUInt8(32, formattingPage + 16 + 2 * 13);
  word.set([0, 4, 0, 0, 0x05, 0x24, 0, 0x07, 0x24, 1], formattingPage + 64);
  word.writeUInt8(3, formattingPage + 511);

  const table = Buffer.alloc(clxOffset + 33);
  table.writeUInt32LE(textOffset, formattingOffset);
  table.writeUInt32LE(textEnd, formattingOffset + 4);
  table.writeUInt32LE(1, formattingOffset + 8);
  table.writeUInt8(2, clxOffset);
  table.writeUInt32LE(28, clxOffset + 1);
  table.writeUInt32LE(first.length + second.length, clxOffset + 9);
  table.writeUInt32LE(
    first.length + second.length + third.length,
    clxOffset + 13,
  );
  table.writeUInt32LE(0x40000000 + textOffset * 2, clxOffset + 19);
  table.writeUInt32LE(thirdStart, clxOffset + 27);
  // SheetJS не описывает типы вспомогательной записи OLE.
  const compoundFile = CFB as {
    utils: {
      cfb_new: () => object;
      cfb_add: (container: object, name: string, bytes: Buffer) => void;
    };
    write: (container: object, options: { type: "buffer" }) => Buffer;
  };
  const compound = compoundFile.utils.cfb_new();
  compoundFile.utils.cfb_add(compound, "WordDocument", word);
  compoundFile.utils.cfb_add(compound, "0Table", table);
  return compoundFile.write(compound, { type: "buffer" });
}
function docx(): Buffer {
  return Buffer.from(
    zipSync({
      "[Content_Types].xml": strToU8(
        '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>',
      ),
      "_rels/.rels": strToU8(
        '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rel1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>',
      ),
      "word/document.xml": strToU8(
        '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>First fixture page</w:t><w:br w:type="page"/><w:t>Second fixture page</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>Сумма</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>42</w:t></w:r></w:p></w:tc></w:tr></w:tbl></w:body></w:document>',
      ),
    }),
  );
}
function workbook(type: "xls" | "xlsx" | "ods"): Buffer {
  const book = utils.book_new();
  utils.book_append_sheet(
    book,
    utils.aoa_to_sheet([["First worksheet"]]),
    "Один",
  );
  const data = Array.from({ length: 85 }, (_, row) =>
    Array.from(
      { length: 45 },
      (_, column) => `Ячейка ${String(row + 1)}.${String(column + 1)}`,
    ),
  );
  utils.book_append_sheet(book, utils.aoa_to_sheet(data), "Два");
  return write(book, {
    type: "buffer",
    bookType: type === "xls" ? "biff8" : type,
  }) as Buffer;
}
async function mount(
  page: Page,
  query: string,
  handler: (route: Route, url: URL) => Promise<void>,
): Promise<void> {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    expect(url.origin).toBe("https://kodex.test");
    // WebKit читает локальный Blob при разборе File. Его не обслуживает Vite.
    if (url.protocol === "blob:") return route.continue();
    if (url.pathname === "/config/runtime-config.json")
      return route.fulfill({
        json: {
          ...syntheticAssistantRuntimeConfig(),
          apiBaseUrl: "/",
          realtimeUrl: "/api/v1",
        },
      });
    if (url.pathname.startsWith("/api/")) return handler(route, url);
    await forwardSyntheticStaticRequest(route);
  });
  await page.goto(`/e2e/fixtures/files-vfs.html?${query}`);
}
const documents = {
  txt: () => Buffer.from("Длинная строка\n".repeat(900)),
  pdf,
  doc,
  docx,
  xls: () => workbook("xls"),
  xlsx: () => workbook("xlsx"),
};
for (const [type, bytes] of Object.entries(documents)) {
  test(`Точный безопасный просмотр ${type.toUpperCase()}`, async ({
    page,
  }, testInfo) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    let reads = 0;
    await mount(page, `type=${type}`, async (route, url) => {
      expect(url.pathname).toBe(
        "/api/v1/artifacts/art_fixture123456/revisions/arev_fixture123456/content",
      );
      expect(url.searchParams.get("purpose")).toBe("PREVIEW");
      reads++;
      await route.fulfill({
        body: bytes(),
        contentType: "application/octet-stream",
      });
    });
    const dialog = page.getByRole("dialog", {
      name: `Синтетический файл.${type}`,
    });
    await expect(dialog).toBeVisible();
    if (type === "txt") {
      const content = dialog.locator(".file-preview-dialog__content");
      await expect(content.locator("pre")).toContainText("Длинная строка");
      expect(
        await content.evaluate((element) => {
          element.scrollTop = 500;
          return element.scrollTop;
        }),
      ).toBeGreaterThan(300);
    } else if (type === "pdf" || type === "doc" || type === "docx") {
      if (type !== "pdf") {
        await expect(
          dialog.getByRole("button", { name: "PDF", exact: true }),
        ).toHaveAttribute("aria-pressed", "true");
        await expect(
          dialog.getByRole("img", { name: "Страница 1", exact: true }),
        ).toHaveAttribute("aria-busy", "false", { timeout: 25_000 });
        await expect(dialog.getByRole("searchbox")).toBeVisible();
        await dialog
          .getByRole("button", { name: "Текст", exact: true })
          .click();
      }
      const totalPages = type === "pdf" ? "8" : type === "doc" ? "3" : "2";
      await expect(
        dialog.getByText(`Страница 1 из ${totalPages}`),
      ).toBeVisible();
      const scroll = dialog.locator(".document-preview__scroll");
      if (type === "pdf") {
        const first = dialog.getByRole("img", {
          name: "Страница 1",
          exact: true,
        });
        const last = dialog.getByRole("img", {
          name: "Страница 8",
          exact: true,
        });
        await expect(first).toHaveAttribute("aria-busy", "false");
        await expect(last).toHaveCount(0);
        const pixels = (element: HTMLCanvasElement) => element.toDataURL();
        const firstPixels = await first.evaluate(pixels);
        await scroll.evaluate((node) => {
          node.scrollTop = node.scrollHeight;
        });
        await expect(last).toHaveAttribute("aria-busy", "false");
        await expect(last).toBeInViewport();
        await expect(first).toHaveCount(0);
        expect(await last.evaluate(pixels)).not.toBe(firstPixels);
        await expect(dialog.getByText("Страница 8 из 8")).toBeVisible();
        const width = (await last.boundingBox())?.width ?? 0;
        await dialog.getByLabel("Масштаб").selectOption("150");
        await expect
          .poll(async () => (await last.boundingBox())?.width ?? 0)
          .toBeGreaterThan(width);
        await dialog.getByRole("searchbox").fill("FIRST fixture");
        await dialog.getByRole("searchbox").press("Enter");
        await expect(dialog.getByText("Страница 1 из 8")).toBeVisible();
        await expect(first).toBeInViewport();
        await dialog.getByRole("searchbox").fill("absent-123");
        await dialog.getByRole("searchbox").press("Enter");
        await expect(dialog.getByText("Совпадений нет")).toBeVisible();
      } else {
        await expect(scroll.locator(".document-preview__page")).toHaveCount(
          Number(totalPages),
        );
        await scroll
          .locator(".document-preview__page")
          .nth(1)
          .evaluate((node) => node.scrollIntoView({ block: "start" }));
        await expect(
          dialog.getByText(`Страница 2 из ${totalPages}`),
        ).toBeVisible();
        await expect(dialog.getByText("Second fixture page")).toBeInViewport();
        if (type === "docx") {
          await expect(
            dialog.getByRole("cell", { name: "Сумма" }).locator("span"),
          ).toHaveCSS("font-weight", "700");
          await expect(dialog.getByRole("cell", { name: "42" })).toBeVisible();
        }
        if (type === "doc") {
          await scroll
            .locator(".document-preview__page")
            .last()
            .evaluate((node) => {
              node.scrollIntoView({ block: "start" });
            });
          await expect(dialog.getByText("Страница 3 из 3")).toBeVisible();
          await expect(dialog.getByText("Третья страница")).toBeInViewport();
        }
      }
    } else {
      await dialog.getByRole("button", { name: "Два", exact: true }).click();
      await expect(
        dialog.getByText("Ячейка 1.1", { exact: true }),
      ).toBeVisible();
      const scroll = dialog.locator(".document-preview__scroll");
      const size = await scroll.evaluate((element) => {
        element.scrollLeft = 800;
        element.scrollTop = 500;
        return [element.scrollLeft, element.scrollTop];
      });
      expect(size[0]).toBeGreaterThan(400);
      expect(size[1]).toBeGreaterThan(300);
      await expect(dialog.getByRole("button", { name: "Далее" })).toHaveCount(
        0,
      );
      await scroll.evaluate((element) =>
        element.scrollTo(element.scrollWidth, 0),
      );
      await expect(
        dialog.getByText("Ячейка 1.41", { exact: true }),
      ).toBeVisible();
      await dialog.getByRole("button", { name: "Разметка страниц" }).click();
      await expect(dialog.getByText("Страница 1 из 24")).toBeVisible();
      const firstPage = dialog.locator('[data-print-page="0"]');
      const secondPage = dialog.locator('[data-print-page="1"]');
      await expect(
        firstPage.getByText("Ячейка 1.1", { exact: true }),
      ).toBeVisible();
      await expect(
        firstPage.getByText("Ячейка 1.7", { exact: true }),
      ).toHaveCount(0);
      await expect(
        secondPage.getByText("Ячейка 1.7", { exact: true }),
      ).toBeVisible();
    }
    await expect(
      dialog.getByRole("button", { name: "Скачать" }),
    ).toBeInViewport();
    expect(reads).toBe(1);
    expect(errors).toEqual([]);
    await page.screenshot({ path: testInfo.outputPath(`preview-${type}.png`) });
  });
}

const project = "prj_fixture123456";
const base = `/projects/${project}`;
function folder(
  key: string,
  path: string,
  parentPath: string,
  name: string,
  kind: VfsNode["kind"] = "DIRECTORY",
): VfsNode {
  return {
    ref: key,
    path,
    parentPath,
    name,
    kind,
    directory: true,
    projectRef: project,
    entityRef: "",
    runRef: "",
    sizeBytes: 0,
    digest: "",
    version: 0,
    revisionRef: "",
    revision: 0,
    lifecycleState: "ACTIVE",
    scanState: "",
    resourceKind: "",
    selectable: false,
    selectionReason: "DIRECTORY",
    nextActions: [],
  };
}
for (const kind of ["AGENT", "ENVIRONMENT"] as const) {
  const isAgent = kind === "AGENT";
  const collection = isAgent ? "agents" : "environments";
  const targetRef = isAgent ? "agt_fixture123456" : "env_fixture123456";
  const root = `${base}/${collection}/${targetRef}`;
  const target: VfsUploadTarget = {
    path: `${root}/workspace/inputs`,
    targetRef,
    projectRef: project,
    kind,
    targetVersion: 4,
    name: isAgent ? "Синтетический сотрудник" : "Рабочее окружение",
  };
  test(`Пустая папка VFS, загрузка и отзыв доступа (${kind})`, async ({
    page,
  }, testInfo) => {
    await installSyntheticCsrf(page.context(), "f");
    const children: Record<string, VfsNode> = {
      "/projects": folder(
        "project",
        base,
        "/projects",
        "Тестовый проект",
        "PROJECT",
      ),
      [base]: folder(collection, `${base}/${collection}`, base, collection),
      [`${base}/${collection}`]: folder(
        targetRef,
        root,
        `${base}/${collection}`,
        target.name,
        kind,
      ),
      [root]: folder("workspace", `${root}/workspace`, root, "workspace"),
      [`${root}/workspace`]: folder(
        "inputs",
        target.path,
        `${root}/workspace`,
        "inputs",
      ),
    };
    const files: Array<{
      ref: string;
      version: number;
      projectRef: string;
      scanState: string;
    }> = [];
    const mutations: unknown[] = [];
    let mounted: VfsNode | undefined;
    let currentTargetVersion = target.targetVersion;
    await mount(page, "vfs=1", async (route, url) => {
      if (url.pathname === "/api/v1/vfs/nodes") {
        const path = url.searchParams.get("path") ?? "";
        const child = path === target.path ? mounted : children[path];
        if (path === target.path)
          await new Promise((resolve) => setTimeout(resolve, 500));
        await route.fulfill({
          json: {
            items: child ? [child] : [],
            total: child ? 1 : 0,
            nextPageToken: "",
            ...(path === target.path
              ? {
                  uploadTarget: {
                    ...target,
                    targetVersion: currentTargetVersion,
                  },
                }
              : {}),
          },
        });
        return;
      }
      if (
        url.pathname === `/api/v1/projects/${project}/artifacts` &&
        route.request().method() === "POST"
      ) {
        expect(url.searchParams.get("folderPath")).toBe(target.path);
        if (route.request().headers()["x-file-name"] === "failed.txt") {
          await route.fulfill({
            status: 413,
            json: {
              status: 413,
              code: "PAYLOAD_TOO_LARGE",
              title: "Файл слишком большой",
              retryable: false,
            },
          });
          return;
        }
        const file = {
          ref: `art_fixture12345${String(files.length + 1)}`,
          projectRef: project,
          version: 1,
          scanState: "CLEAN",
        };
        files.push(file);
        await route.fulfill({ status: 201, json: file });
        return;
      }
      const artifact = files.find(
        (item) => url.pathname === `/api/v1/artifacts/${item.ref}/bindings`,
      );
      expect(artifact).toBeDefined();
      const mutation = route.request().postDataJSON() as { enabled: boolean };
      expect(route.request().headers()["if-match"]).toBe(
        mutation.enabled ? '"1"' : '"2"',
      );
      mutations.push(mutation);
      if (artifact === files[1]) {
        await route.fulfill({
          status: 409,
          json: {
            status: 409,
            code: "VERSION_MISMATCH",
            title: "Не удалось назначить доступ",
            retryable: false,
          },
        });
        return;
      }
      if (!artifact) throw new Error("Missing fixture artifact");
      if (isAgent) currentTargetVersion++;
      mounted = mutation.enabled
        ? {
            ...folder(
              artifact.ref,
              `${target.path}/${artifact.ref}`,
              target.path,
              "success.txt",
            ),
            directory: false,
            kind: "INPUT",
            entityRef: artifact.ref,
            sizeBytes: 17,
            digest: `sha256:${"a".repeat(64)}`,
            version: 2,
            revision: 1,
            revisionRef: "arev_fixture123456",
            scanState: "CLEAN",
            resourceKind: "ARTIFACT",
            selectionReason: "IMMUTABLE_CONTEXT",
            nextActions: ["BIND", "DOWNLOAD"],
          }
        : undefined;
      await route.fulfill({
        json: { ...artifact, version: mutation.enabled ? 2 : 3 },
      });
    });
    for (const name of [
      "Тестовый проект",
      isAgent ? "ИИ-сотрудники" : "Окружения",
      target.name,
      "Рабочая папка",
      "Входные файлы",
    ])
      await page
        .getByRole("button", { name: new RegExp(name, "i") })
        .last()
        .click();
    const layout = page.locator(".vfs-browser__notice");
    await expect(layout).toContainText("Загрузка");
    await expect(layout).toHaveCSS("padding-inline-start", "14px");
    await expect(layout).toContainText("Здесь пока ничего нет");
    await expect(layout).toHaveCSS("padding-inline-start", "14px");
    await expect(page.locator(".vfs-breadcrumb-separator")).toHaveCount(5);
    const openUpload = page.getByRole("button", {
      name: "Загрузить файлы сюда",
    });
    await openUpload.click();
    const dialog = page.getByRole("dialog", { name: "Загрузить файлы сюда" });
    await expect(
      dialog.getByText(
        isAgent
          ? /Сотрудник «Синтетический сотрудник»/
          : /Сотрудники проекта, которым назначено окружение/,
      ),
    ).toBeVisible();
    await dialog.getByLabel("Выбрать файлы").setInputFiles([
      {
        name: "success.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("synthetic success"),
      },
      {
        name: "partial.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("synthetic partial"),
      },
      {
        name: "failed.txt",
        mimeType: "text/plain",
        buffer: Buffer.from("synthetic failure"),
      },
    ]);
    await dialog
      .getByRole("button", { name: "Загрузить", exact: true })
      .click();
    await expect(dialog.getByText("Файл доступен в папке")).toBeVisible();
    await expect(
      dialog.getByText("Файл загружен, доступ не назначен"),
    ).toBeVisible();
    await expect(dialog.getByText("Файл не загружен")).toBeVisible();
    expect(mutations).toEqual([
      { folderPath: target.path, targetVersion: 4, enabled: true },
      {
        folderPath: target.path,
        targetVersion: isAgent ? 5 : 4,
        enabled: true,
      },
    ]);
    await page.screenshot({
      path: testInfo.outputPath("vfs-folder-upload.png"),
    });
    await expect(
      page.getByRole("button", { name: /success\.txt/ }),
    ).toBeVisible();
    await expect(dialog.locator("ul[aria-live]")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toHaveCount(0);
    await expect(openUpload).toBeFocused();
    await page.getByRole("button", { name: /success\.txt/ }).click();
    await page.getByRole("button", { name: "Убрать доступ из папки" }).click();
    await expect(page.getByRole("dialog")).toContainText(
      "Убрать доступ к «success.txt» через эту папку?",
    );
    await page.locator("[data-confirm-dialog-primary]").click();
    await expect(layout).toContainText("Здесь пока ничего нет");
    expect(mutations.at(-1)).toEqual({
      folderPath: target.path,
      targetVersion: isAgent ? 5 : 4,
      enabled: false,
    });
    await page
      .getByRole("navigation")
      .getByRole("button", { name: target.name })
      .click();
    await expect(
      page.getByRole("button", { name: "Рабочая папка" }).last(),
    ).toBeVisible();
  });
}

test.describe("Передача оригиналов вложений", () => {
  const selector = 'input[name="attachments"]';
  function storedPdf() {
    const content = pdf();
    const metadata = {
      ref: "art_fixture123456",
      version: 1,
      revision: 1,
      projectRef: "prj_fixture123456",
      currentRevisionRef: "arev_fixture123456",
      mediaType: "application/pdf",
      fileName: "Синтетический файл.pdf",
      nextActions: ["DOWNLOAD"],
      sizeBytes: content.length,
      createdAt: "2026-10-04T00:00:00Z",
      scanState: "CLEAN",
      lifecycleState: "ACTIVE",
      source: "CONTROL_CENTER",
      previewAvailable: true,
      digest: `sha256:${createHash("sha256").update(content).digest("hex")}`,
    };
    return { metadata, added: [] as unknown[] };
  }
  async function setup(
    page: Page,
    active = true,
    mode = "",
    stored = storedPdf(),
  ) {
    await installSyntheticCsrf(page.context(), "f");
    const assistant = mode.includes("assistant=1");
    const scope = assistant ? "/api/v1" : "/api/v1/projects/prj_fixture123456";
    const uploads: { name: string; bytes: Buffer; type: string }[] = [];
    // В WebKit перехваченный POST с File не содержит postDataBuffer.
    // Снимаем копию тела реального Request на границе fetch и связываем
    // её с запросом из route. Байты вложения из тестовых данных не подставляем.
    const pending: Buffer[] = [];
    const webkit = page.context().browser()?.browserType().name() === "webkit";
    if (webkit) {
      await page.exposeFunction("captureUpload", (bytes: number[]) => {
        pending.push(Buffer.from(bytes));
      });
      await page.addInitScript((path) => {
        const original = window.fetch.bind(window);
        window.fetch = async (input, init) => {
          if (
            input instanceof Request &&
            input.method === "POST" &&
            new URL(input.url).pathname === path
          ) {
            const body = await input.clone().arrayBuffer();
            const capture = window as unknown as {
              captureUpload(bytes: number[]): Promise<void>;
            };
            await capture.captureUpload(Array.from(new Uint8Array(body)));
          }
          return original(input, init);
        };
      }, scope + "/artifacts");
    }
    await mount(
      page,
      `import=1&type=pdf&${active ? "active=1" : ""}&${mode}&size=${String(stored.metadata.sizeBytes)}&digest=${stored.metadata.digest}`,
      async (route, url) => {
        const request = route.request();
        if (request.method() === "GET") {
          const path = "/api/v1/artifacts/art_fixture123456";
          if (url.pathname === `${scope}/artifacts`)
            return route.fulfill({
              json: mode.includes("two=1")
                ? {
                    items: [
                      stored.metadata,
                      {
                        ...stored.metadata,
                        ref: "art_second123456",
                        fileName: "Большая таблица.pdf",
                        sizeBytes: 9 * 1024 * 1024,
                      },
                    ],
                    total: 2,
                  }
                : { items: [stored.metadata], total: 1 },
            });
          if (url.pathname === path)
            return route.fulfill({ json: stored.metadata });
        }
        if (
          url.pathname ===
          "/api/v1/administration/access/effective-access/query"
        ) {
          const target = assistant
            ? { kind: "ORGANIZATION" }
            : { kind: "PROJECT", projectRef: stored.metadata.projectRef };
          expect(request.postDataJSON()).toEqual({
            target,
            permissionKeys: ["artifact.upload"],
          });
          return route.fulfill({
            json: {
              items: [
                {
                  target,
                  permissionKey: "artifact.upload",
                  decision: mode.includes("denied=1") ? "DENIED" : "ALLOWED",
                },
              ],
            },
          });
        }
        if (url.pathname.endsWith("/items/additions"))
          stored.added.push(request.postDataJSON());
        if (
          url.pathname === `${scope}/artifacts` &&
          request.method() === "POST"
        ) {
          const intercepted = request.postDataBuffer();
          const bytes = webkit ? pending.shift() : intercepted;
          if (!bytes?.length) throw new Error("Missing upload bytes");
          if (webkit && intercepted?.length) expect(bytes).toEqual(intercepted);
          const name = request.headers()["x-file-name"] ?? "";
          const type = request.headers()["content-type"] ?? "";
          uploads.push({ name, bytes, type });
          return route.fulfill({
            json: {
              ref: `art_original_${String(uploads.length)}`,
              revision: 1,
              version: 1,
              projectRef: assistant ? undefined : "prj_fixture123456",
              fileName: name,
              sizeBytes: bytes.length,
              mediaType: type,
              scanState: "CLEAN",
              lifecycleState: "ACTIVE",
            },
          });
        }
        if (
          url.pathname === `${scope}/attachment-sets` ||
          url.pathname ===
            "/api/v1/attachment-sets/ats_fixture123456/items/additions" ||
          url.pathname ===
            "/api/v1/attachment-sets/ats_fixture123456/items/removals"
        )
          return route.fulfill({
            json: {
              ref: "ats_fixture123456",
              version: 1,
              state: "DRAFT",
              projectRef: assistant ? undefined : "prj_fixture123456",
              purpose: assistant ? "ASSISTANT_MESSAGE" : "SESSION_TURN",
            },
          });
        throw new Error("Unexpected attachment request");
      },
    );
    return uploads;
  }

  for (const [mode, active, label] of [
    ["", false, "Продолжение чата"],
    ["professional=1", false, "Профессиональный режим"],
    ["assistant=1", false, "Помощник без проекта"],
    ["", true, "Сообщение во время работы"],
  ] as const) {
    test(`${label} отправляет оригиналы PDF и DOCX с точными именами, MIME и байтами`, async ({
      page,
    }) => {
      const uploads = await setup(page, active, mode);
      const files = [
        { name: "invoice.pdf", mimeType: "application/pdf", buffer: pdf() },
        {
          name: "project.docx",
          mimeType:
            "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
          buffer: docx(),
        },
      ];
      for (const [index, file] of files.entries()) {
        await page.locator(selector).setInputFiles(file);
        await expect.poll(() => uploads.length).toBe(index + 1);
        await expect(
          page.getByRole("button", { name: "Отправить" }),
        ).toBeEnabled();
        expect(uploads[index]).toEqual({
          name: file.name,
          type: file.mimeType,
          bytes: file.buffer,
        });
      }
      await expect(page.getByRole("dialog")).toHaveCount(0);
    });
  }

  test("Нет права загрузки — исходный файл остаётся на устройстве", async ({
    page,
  }) => {
    const uploads = await setup(page, false, "denied=1");
    await page.locator(selector).setInputFiles({
      name: "file.pdf",
      mimeType: "application/pdf",
      buffer: pdf(),
    });
    await expect(
      page.getByText("Не удалось подтвердить право на загрузку файлов."),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Отправить" }),
    ).toBeDisabled();
    expect(uploads).toHaveLength(0);
  });

  test("Выбор из хранилища и восстановление черновика используют ссылку на оригинал без скачивания", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, false, "", source);
    await page.getByRole("button", { name: "Выбрать загруженные" }).click();
    await page.getByRole("option", { name: /Синтетический файл/ }).click();
    await expect.poll(() => source.added.length).toBe(1);
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
    await page.reload();
    await expect.poll(() => source.added.length).toBe(2);
    for (const request of source.added)
      expect(request).toMatchObject({ artifactRefs: [source.metadata.ref] });
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
    expect(uploads).toHaveLength(0);
  });

  test("Внешний выбор нового запуска привязывает оригинал, без его перезагрузки", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, false, "external=1", source);
    await expect.poll(() => source.added.length).toBe(1);
    expect(source.added[0]).toMatchObject({
      artifactRefs: [source.metadata.ref],
    });
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
    expect(uploads).toHaveLength(0);
  });

  test("Для продолжения существующие и локальные файлы вместе не превышают 512 МиБ", async ({
    page,
  }) => {
    const source = storedPdf();
    source.metadata.sizeBytes = 512 * 1024 * 1024;
    const uploads = await setup(page, false, "external=1", source);
    await expect.poll(() => source.added.length).toBe(1);
    await page.locator(selector).setInputFiles({
      name: "file.pdf",
      mimeType: "application/pdf",
      buffer: pdf(),
    });
    await expect(page.getByRole("alert")).toHaveText(/512 МиБ.*администратора/);
    await expect(
      page.getByRole("button", { name: "Отправить" }),
    ).toBeDisabled();
    expect(uploads).toHaveLength(0);
    await page
      .getByRole("button", { name: /Убрать файл «Синтетический/ })
      .click();
    await expect.poll(() => uploads.length).toBe(1);
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
  });

  test("Досылка принимает оригинал больше 8 МиБ в пределах общего лимита", async ({
    page,
  }) => {
    const uploads = await setup(page, true, "two=1");
    await page.getByRole("button", { name: "Выбрать загруженные" }).click();
    await page.getByRole("option", { name: /Большая таблица/ }).click();
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(uploads).toHaveLength(0);
  });

  test("Досылка отклоняет девятый файл до начала передачи", async ({
    page,
  }) => {
    const uploads = await setup(page);
    const input = page.locator(selector);
    const alert = page.getByRole("alert");
    await input.setInputFiles(
      Array.from({ length: 9 }, (_, i) => ({
        name: `notes-${String(i)}.md`,
        mimeType: "text/markdown",
        buffer: Buffer.from("note"),
      })),
    );
    await expect(alert).toHaveText(/до 8 файлов/);
    await expect(
      page.getByRole("button", { name: "Отправить" }),
    ).toBeDisabled();
    expect(uploads).toHaveLength(0);
  });

  test("Вложение с неподдерживаемым типом приостанавливает остальные файлы", async ({
    page,
  }) => {
    const uploads = await setup(page);
    await page.locator(selector).setInputFiles([
      { name: "пустой.md", mimeType: "text/markdown", buffer: Buffer.alloc(0) },
      { name: "тест.csv", mimeType: "text/csv", buffer: Buffer.from("a,b") },
      {
        name: "готов.md",
        mimeType: "text/markdown",
        buffer: Buffer.from("ok"),
      },
    ]);
    const queue = page.locator(".attachment-composer__queue");
    await expect(queue).toContainText("Пустой файл");
    await expect(queue).toContainText("Формат не поддерживается");
    await expect(queue).toContainText("Загрузка приостановлена");
    await expect(page.getByRole("alert")).toHaveText(/пустой.md.*пуст/);
    await queue.getByRole("button", { name: /Убрать .*пустой.md/ }).click();
    await expect(page.getByRole("alert")).toHaveText(/тест.csv/);
    expect(uploads).toHaveLength(0);
    await queue.getByRole("button", { name: /Убрать .*тест.csv/ }).click();
    await expect.poll(() => uploads.length).toBe(1);
    await expect(queue).toContainText("Готов");
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
  });

  test("Неподдерживаемый тип не загружается из перетаскивания", async ({
    page,
  }) => {
    const uploads = await setup(page);
    await page.locator(".attachment-composer").evaluate((el) => {
      const transfer = new DataTransfer();
      transfer.items.add(
        new File(["content"], "archive.zip", { type: "application/zip" }),
      );
      el.dispatchEvent(
        new DragEvent("drop", { dataTransfer: transfer, bubbles: true }),
      );
    });
    await expect(page.getByRole("alert")).toHaveText(/archive.zip/);
    const queue = page.locator(".attachment-composer__queue");
    await expect(queue).toContainText("Формат не поддерживается");
    await expect(queue).not.toContainText("В очереди");
    await expect(
      page.getByRole("button", { name: "Отправить" }),
    ).toBeDisabled();
    expect(uploads).toHaveLength(0);
  });
});
