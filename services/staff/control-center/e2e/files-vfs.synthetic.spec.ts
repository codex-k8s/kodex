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
  const first = "BT /F1 22 Tf 55 720 Td (First fixture page) Tj ET";
  const second = "BT /F1 22 Tf 55 650 Td (Second fixture page) Tj ET";
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 4 0 R >>",
    `<< /Length ${String(first.length)} >>\nstream\n${first}\nendstream`,
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>",
    `<< /Length ${String(second.length)} >>\nstream\n${second}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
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
      "word/document.xml": strToU8(
        '<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>First fixture page</w:t><w:br w:type="page"/><w:t>Second fixture page</w:t></w:r></w:p></w:body></w:document>',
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
      const totalPages = type === "doc" ? "3" : "2";
      await expect(
        dialog.getByText(`Страница 1 из ${totalPages}`),
      ).toBeVisible();
      const canvas = dialog.locator("canvas");
      const firstPixels =
        type === "pdf"
          ? await canvas.evaluate((element: HTMLCanvasElement) =>
              element.toDataURL(),
            )
          : undefined;
      await dialog.getByRole("button", { name: "Далее" }).click();
      await expect(
        dialog.getByText(`Страница 2 из ${totalPages}`),
      ).toBeVisible();
      if (type === "pdf") {
        await expect(canvas).toBeVisible();
        expect(
          await canvas.evaluate((element: HTMLCanvasElement) =>
            element.toDataURL(),
          ),
        ).not.toBe(firstPixels);
      } else {
        await expect(dialog.getByText("Second fixture page")).toBeVisible();
      }
      if (type === "doc") {
        await expect(dialog.getByText("Третья страница")).toHaveCount(0);
        await dialog.getByRole("button", { name: "Далее" }).click();
        await expect(dialog.getByText("Страница 3 из 3")).toBeVisible();
        await expect(dialog.getByText("Третья страница")).toBeVisible();
      }
    } else {
      await dialog.getByLabel("Лист").selectOption("Два");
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
      await expect(dialog.getByText("Часть 1 из 4")).toBeVisible();
      await dialog.getByRole("button", { name: "Далее" }).click();
      await expect(dialog.getByText("Часть 2 из 4")).toBeVisible();
      await expect(
        dialog.getByText("Ячейка 1.41", { exact: true }),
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

test.describe("Импорт текста вложений", () => {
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
    return { metadata, content, downloads: 0, added: [] as string[] };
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
    const uploads: { name: string; bytes: Buffer }[] = [];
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
          const revision = path + "/revisions/arev_fixture123456";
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
          if (url.pathname === revision)
            return route.fulfill({
              json: {
                ...stored.metadata,
                artifactRef: stored.metadata.ref,
                ref: stored.metadata.currentRevisionRef,
              },
            });
          if (url.pathname === revision + "/content") {
            expect(url.searchParams.get("purpose")).toBe("DOWNLOAD");
            stored.downloads++;
            return route.fulfill({
              body: stored.content,
              contentType: "application/pdf",
            });
          }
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
          stored.added.push(request.postData() ?? "");
        if (
          url.pathname === `${scope}/artifacts` &&
          request.method() === "POST"
        ) {
          const intercepted = request.postDataBuffer();
          const bytes = webkit ? pending.shift() : intercepted;
          if (!bytes?.length) throw new Error("Missing upload bytes");
          if (webkit && intercepted?.length) expect(bytes).toEqual(intercepted);
          const name = request.headers()["x-file-name"] ?? "";
          uploads.push({ name, bytes });
          return route.fulfill({
            json: {
              ref: "art_uploaded_text",
              revision: 1,
              version: 1,
              projectRef: assistant ? undefined : "prj_fixture123456",
              fileName: name,
              sizeBytes: bytes.length,
              mediaType: "text/plain",
              scanState: "CLEAN",
              lifecycleState: "ACTIVE",
            },
          });
        }
        if (
          url.pathname === `${scope}/attachment-sets` ||
          url.pathname ===
            "/api/v1/attachment-sets/ats_fixture123456/items/additions"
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

  async function extract(page: Page, extension: string, buffer: Buffer) {
    await page.locator(selector).setInputFiles({
      name: `file.${extension}`,
      mimeType: "application/octet-stream",
      buffer,
    });
    await page.getByRole("button", { name: "Извлечь текст" }).click();
  }

  test("Отзыв доступа закрывает просмотр и не отправляет файл", async ({
    page,
  }) => {
    const uploads = await setup(page);
    await extract(page, "docx", docx());
    await expect(
      page.getByRole("button", { name: "Прикрепить TXT" }),
    ).toBeEnabled();
    await page
      .getByRole("button", { name: "Отозвать доступ" })
      .dispatchEvent("click");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.locator(selector)).toBeDisabled();
    expect(uploads).toHaveLength(0);
  });

  test("PDF отправляет только выбранную страницу после просмотра", async ({
    page,
  }) => {
    const uploads = await setup(page);
    await page.setViewportSize({ width: 390, height: 700 });
    await extract(page, "pdf", pdf());
    const dialog = page.getByRole("dialog");
    await expect(
      dialog.getByRole("button", { name: "Приложить оригинал" }),
    ).toHaveCount(0);
    await expect(dialog.locator("textarea")).toHaveValue(/First fixture page/);
    await dialog.locator("select").selectOption({ label: "Страница 2" });
    await expect(dialog.locator("textarea")).toHaveValue("Second fixture page");
    expect(
      await dialog.evaluate((el) => el.scrollWidth - el.clientWidth),
    ).toBeLessThanOrEqual(1);
    expect(uploads).toHaveLength(0);
    await dialog.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect.poll(() => uploads.length).toBe(1);
    expect(uploads[0]?.name).toMatch(/\.txt$/);
    expect(uploads[0]?.bytes.toString()).toBe(
      "Документ «file.pdf» · Страница 2 · Строки 1–1 из 1\n\nSecond fixture page",
    );
  });

  test("Word, OpenDocument и слайды читаются локально, отмена сохраняет приватность", async ({
    page,
  }) => {
    const uploads = await setup(page, false);
    const cases: [string, Buffer, string][] = [
      ["doc", doc(), "Третья страница"],
      ["docx", docx(), "Second fixture page"],
      [
        "odt",
        Buffer.from(
          zipSync({
            "content.xml": strToU8(
              '<office:text xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><text:p>Первый абзац</text:p></office:text>',
            ),
          }),
        ),
        "Первый абзац",
      ],
      [
        "pptx",
        Buffer.from(
          zipSync({
            "ppt/slides/slide2.xml": strToU8(
              '<a:p xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:r><a:t>Доклад</a:t></a:r></a:p>',
            ),
          }),
        ),
        "Доклад",
      ],
    ];
    for (const [type, buffer, expected] of cases) {
      await extract(page, type, buffer);
      await expect(page.locator("textarea")).toHaveValue(new RegExp(expected));
      await page.getByRole("button", { name: "Отмена" }).click();
    }
    expect(uploads).toHaveLength(0);
    await page.locator(selector).setInputFiles({
      name: "file.docx",
      mimeType: "application/octet-stream",
      buffer: docx(),
    });
    await expect(
      page.getByRole("button", { name: "Приложить оригинал" }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Извлечь текст" }),
    ).toBeVisible();
  });

  test("Профессиональный режим по-прежнему загружает оригинал", async ({
    page,
  }) => {
    const uploads = await setup(page, false, "professional=1");
    await page.locator(selector).setInputFiles({
      name: "file.docx",
      mimeType: "application/octet-stream",
      buffer: docx(),
    });
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect.poll(() => uploads.length).toBe(1);
    await expect(page.getByRole("button", { name: "Отправить" })).toBeEnabled();
    await page.evaluate(async () => {
      await document.fonts.ready;
    });
    expect(uploads[0]?.name).toEqual("file.docx");
    expect(uploads[0]?.bytes.subarray(0, 2).toString()).toEqual("PK");
  });

  test("Помощник без проекта принимает производный TXT и обычное текстовое вложение", async ({
    page,
  }) => {
    const uploads = await setup(page, false, "assistant=1");
    await extract(page, "docx", docx());
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect.poll(() => uploads.length).toBe(1);
    expect(uploads[0]?.bytes.toString()).toContain("Second fixture page");
    await page.locator(selector).setInputFiles({
      name: "notes.txt",
      mimeType: "text/plain",
      buffer: Buffer.from("Обычный текст"),
    });
    await expect.poll(() => uploads.length).toBe(2);
    expect(uploads[1]?.name).toBe("notes.txt");
  });

  test("Без права загрузки участник не передаёт серверу даже извлечённый TXT", async ({
    page,
  }) => {
    const uploads = await setup(page, false, "denied=1");
    await extract(page, "docx", docx());
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect(page.getByRole("alert")).toHaveText(/право на загрузку/);
    expect(uploads).toHaveLength(0);
  });

  test("При двух больших документах лимит расходует только выбранный текст", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, true, "two=1", source);
    await page.getByRole("button", { name: "Выбрать загруженные" }).click();
    await page.getByRole("option", { name: /Синтетический файл/ }).click();
    await page.getByRole("option", { name: /Большая таблица/ }).click();
    const buttons = page.getByRole("button", { name: "Извлечь текст" });
    await expect(buttons).toHaveCount(2);
    await buttons.first().click();
    await expect(page.locator("textarea")).toHaveValue(/First fixture page/);
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect(buttons).toHaveCount(1);
    await expect(
      page.getByRole("button", { name: "Отправить" }),
    ).toBeDisabled();
    await expect.poll(() => uploads.length).toBe(1);
    await expect.poll(() => source.added.length).toBe(1);
    expect(source.added[0]).not.toContain("art_second123456");
  });

  test("При доступном оригинале объясняет отсутствие права загрузить TXT", async ({
    page,
  }) => {
    const uploads = await setup(page, true, "external=1&denied=1");
    await page.getByRole("button", { name: "Извлечь текст" }).click();
    await expect(page.locator("textarea")).toHaveValue(/First fixture page/);
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect(page.getByRole("alert")).toHaveText(
      /право на загрузку файлов/,
    );
    expect(uploads).toHaveLength(0);
  });

  test("Без допуска DOWNLOAD не скачивается даже точная ревизия", async ({
    page,
  }) => {
    const source = storedPdf();
    source.metadata.nextActions = [];
    const uploads = await setup(page, true, "external=1", source);
    await page.getByRole("button", { name: "Извлечь текст" }).click();
    await expect(page.getByRole("alert")).toHaveText(/Нет доступа/);
    await expect(
      page.getByRole("button", { name: "Прикрепить TXT" }),
    ).toHaveCount(0);
    expect(source.downloads).toBe(0);
    expect(uploads).toHaveLength(0);
  });

  test("Архив не попадает в чат под видом офисного файла", async ({ page }) => {
    const uploads = await setup(page, false);
    await page.locator(selector).setInputFiles({
      name: "archive.zip",
      mimeType: "application/zip",
      buffer: docx(),
    });
    await expect(page.getByRole("alert")).toHaveText(/формат нельзя/);
    expect(uploads).toHaveLength(0);
  });

  test("Внешний выбор заменяется на TXT после проверки ревизии без повторного учёта размера", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, true, "external=1", source);
    const send = page.getByRole("button", { name: "Отправить" });
    const extractStored = page.getByRole("button", { name: "Извлечь текст" });
    await expect(send).toBeDisabled();
    expect(source.downloads).toBe(0);
    await extractStored.click();
    await expect(page.locator("textarea")).toHaveValue(/First fixture page/);
    await page.getByRole("button", { name: "Отмена" }).click();
    await expect(send).toBeDisabled();
    expect(source.added).toEqual([]);
    expect(uploads).toHaveLength(0);
    await extractStored.click();
    await page.locator("select").selectOption({ label: "Страница 2" });
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect(send).toBeEnabled();
    expect(source.downloads).toBe(2);
    expect(uploads).toHaveLength(1);
    expect(uploads[0]?.bytes.toString()).toContain("Second fixture page");
    expect(source.added).toHaveLength(1);
    expect(source.added[0]).toContain("art_uploaded_text");
    expect(source.added[0]).not.toContain(source.metadata.ref);
  });

  test("Выбор из хранилища и восстановленный черновик не отправляют бинарный документ", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, false, "", source);
    await page.getByRole("button", { name: "Выбрать загруженные" }).click();
    await page.getByRole("option", { name: /Синтетический файл/ }).click();
    const send = page.getByRole("button", { name: "Отправить" });
    await expect(send).toBeDisabled();
    await page.reload();
    await expect(
      page.getByRole("button", { name: "Извлечь текст" }),
    ).toBeVisible();
    await expect(send).toBeDisabled();
    expect(source.downloads).toBe(0);
    expect(source.added).toEqual([]);
    await page.getByRole("button", { name: "Извлечь текст" }).click();
    await expect(page.locator("textarea")).toHaveValue(/Second fixture page/);
    source.metadata.nextActions = [];
    await page.getByRole("button", { name: "Прикрепить TXT" }).click();
    await expect(page.getByRole("alert")).toHaveText(/Нет доступа/);
    await page.getByRole("button", { name: "Отмена" }).click();
    await page.getByRole("button", { name: /Убрать файл/ }).click();
    await expect(send).toBeEnabled();
    expect(uploads).toHaveLength(0);
  });

  test("Смена выбора закрывает просмотр и не загружает производный файл", async ({
    page,
  }) => {
    const source = storedPdf();
    const uploads = await setup(page, true, "external=1", source);
    await page.getByRole("button", { name: "Извлечь текст" }).click();
    await expect(page.locator("textarea")).toHaveValue(/Second fixture page/);
    await page
      .getByRole("button", { name: "Заменить выбор" })
      .dispatchEvent("click");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(uploads).toHaveLength(0);
  });

  test("Таблицы позволяют сократить слишком большой текст до листа, диапазона и выделения", async ({
    page,
  }) => {
    const uploads = await setup(page);
    const confirm = page.getByRole("button", { name: "Прикрепить TXT" });
    for (const format of ["xls", "ods", "xlsx"] as const) {
      await extract(page, format, workbook(format));
      await expect(confirm).toBeDisabled();
      await page.locator("select").selectOption({ label: "Лист «Два»" });
      await page.getByLabel("Со строки").fill("3");
      await page.getByLabel("По строку").fill("4");
      await expect(confirm).toBeEnabled();
      const contents = page.locator("textarea");
      await expect(contents).toHaveValue(/^3\tЯчейка 3\.1[\s\S]*Ячейка 4\.45$/);
      await contents.evaluate((node: HTMLTextAreaElement) =>
        node.setSelectionRange(2, 12),
      );
      await page.getByRole("button", { name: "Взять выделение" }).click();
      await expect(contents).toHaveValue("Ячейка 3.1");
      expect(uploads).toHaveLength(0);
      if (format !== "xlsx")
        await page.getByRole("button", { name: "Отмена" }).click();
    }
    await confirm.click();
    await expect.poll(() => uploads.length).toBe(1);
    expect(uploads[0]?.bytes.toString()).toBe(
      "Документ «file.xlsx» · Лист «Два» · Строки 3–4 из 85 · Символы 3–12 в диапазоне\n\nЯчейка 3.1",
    );
  });

  test("Скрытые строки, колонки и листы Excel не попадают в текст", async ({
    page,
  }) => {
    const uploads = await setup(page);
    const book = utils.book_new();
    const sheet = utils.aoa_to_sheet([
      ["Открыто", "Скрытая колонка"],
      ["Скрытая строка"],
    ]);
    sheet["!rows"] = [{}, { hidden: true }];
    sheet["!cols"] = [{}, { hidden: true }];
    utils.book_append_sheet(book, sheet, "Видимый");
    utils.book_append_sheet(
      book,
      utils.aoa_to_sheet([["Скрытый лист"]]),
      "Внутренний",
    );
    utils.book_set_sheet_visibility(book, 1, 2);
    await extract(
      page,
      "xlsx",
      write(book, {
        type: "buffer",
        bookType: "xlsx",
        cellStyles: true,
      }) as Buffer,
    );
    await expect(page.locator("textarea")).toHaveValue("1\tОткрыто");
    await expect(page.locator("select")).toHaveCount(0);
    expect(uploads).toHaveLength(0);
  });

  test("Пустые PDF, слишком большие файлы и опасные архивы не загружаются", async ({
    page,
  }) => {
    const uploads = await setup(page);
    const empty = Buffer.from(
      pdf()
        .toString()
        .replace(/\([^)]*\) Tj/g, (match) => " ".repeat(match.length)),
    );
    const cases: [string, Buffer, RegExp][] = [
      ["pdf", empty, /нет доступного текста/],
      [
        "docx",
        Buffer.from(
          zipSync({ "word/document.xml": strToU8("<!DOCTYPE doc><doc/>") }),
        ),
        /Не удалось/,
      ],
      [
        "docx",
        Buffer.from(
          zipSync({ "word/document.xml": new Uint8Array(2 * 1024 * 1024) }),
        ),
        /слишком большой/,
      ],
      [
        "ods",
        Buffer.from(
          zipSync({
            "content.xml": strToU8(
              '<table:table-row table:number-rows-repeated="1000000"/>',
            ),
          }),
        ),
        /слишком большой/,
      ],
      [
        "docx",
        Buffer.from(zipSync({ "../word/document.xml": strToU8("<doc/>") })),
        /Не удалось/,
      ],
    ];
    for (const [type, bytes, error] of cases) {
      await extract(page, type, bytes);
      await expect(page.getByRole("alert")).toHaveText(error);
      await page.getByRole("button", { name: "Отмена" }).click();
    }
    await page.locator(selector).evaluate((input: HTMLInputElement) => {
      const transfer = new DataTransfer();
      transfer.items.add(
        new File([new Uint8Array(16 * 1024 * 1024 + 1)], "oversize.pdf"),
      );
      input.files = transfer.files;
      input.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await page.getByRole("button", { name: "Извлечь текст" }).click();
    await expect(page.getByRole("alert")).toHaveText(/слишком большой/);
    expect(uploads).toHaveLength(0);
  });
});
