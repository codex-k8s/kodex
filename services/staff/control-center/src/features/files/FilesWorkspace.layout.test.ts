import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

const source = readFileSync(
  new URL("./FilesWorkspace.vue", import.meta.url),
  "utf8",
);

describe("FilesWorkspace contract", () => {
  it("учитывает внешние отступы ошибки внутри grid-карточки", () => {
    expect(source).toMatch(
      /\.files-workspace > \.problem-notice\s*\{\s*width: auto;\s*\}/,
    );
  });

  it("выводит корзину из route mode и разделяет файлы, знания и результаты", () => {
    expect(source).toContain("mode: FileCollectionMode");
    expect(source).toContain(':to="trashMode ? filesPath : trashPath"');
    expect(source).toContain('value="KNOWLEDGE"');
    expect(source).toMatch(/artifactSourceKinds\(\s*collectionTab\.value/);
  });

  it("показывает массовое soft-delete как последовательные операции", () => {
    expect(source).toContain("mutateArtifactsSequentially");
    expect(source).toContain("@click=\"openSelectedBulk('DELETE')\"");
    expect(source).toContain("bulkReceipts");
  });

  it("не резервирует пустую details-колонку и показывает отменяемый progress", () => {
    expect(source).toContain("files-workspace__layout--details");
    expect(source).toContain("uploadArtifactItem");
    expect(source).toContain("uploadProgressPercent(item.progress)");
    expect(source).toContain("uploadControllers.get(id)?.abort()");
  });

  it("не принимает выбор файла до загрузки capability Проекта", () => {
    expect(source).toContain(':disabled="!canUpload || trashMode"');
  });

  it("занимает доступную ширину и отдаёт основную площадь коллекции", () => {
    expect(source).toContain(
      "grid-template-columns: minmax(0, 1fr) minmax(240px, 280px)",
    );
    expect(source).toContain('ref="scrollRoot"');
    expect(source).toContain('ref="sentinel"');
    expect(source).toContain("useCursorInfiniteScroll");
  });

  it("оставляет высоту таблицы и панели доступной области окна", () => {
    expect(source).not.toContain("min-height: 640px");
    expect(source).not.toContain("min-height: 540px");
    expect(source).not.toContain("max-height: 68vh");
    expect(source).toContain("visibleFolders");
  });

  it("использует один toolbar для раздела, типа, состояния и источника", () => {
    expect(source).toContain('v-model="activeTab"');
    expect(source).toContain('v-model="kind"');
    expect(source).toContain('v-model="scanState"');
    expect(source).toContain('v-model="source"');
    expect(source).toContain('class="files-list"');
    expect(source).not.toContain("<ViewModeToggle");
    expect(source).not.toContain('viewMode === "grid"');
    expect(source).not.toContain("files-grid");
    expect(source).not.toContain("files-workspace__tabs");
  });

  it("не сжимает фильтры в узкие нечитаемые кнопки на desktop", () => {
    expect(source).toContain("@media (max-width: 1500px)");
    expect(source).toContain("flex-basis: 100%");
    expect(source).toContain("width: 148px");
  });

  it("растягивает список с inline-size и переносит фильтры без обрезания", () => {
    const css = readFileSync(
      new URL("../../app/styles/base.css", import.meta.url),
      "utf8",
    );
    expect(css).not.toMatch(/\.files-workspace\s*\{[^}]*align-items:\s*start/);
    expect(source).toMatch(
      /\.files-workspace__toolbar\s*\{[^}]*flex-wrap:\s*wrap/,
    );
  });

  it("оставляет действиям отдельное место и сжимает текстовые колонки", () => {
    expect(source).toContain("container: file-list / inline-size");
    expect(source).toContain("@container file-list (width < 720px)");
    expect(source).toContain("@container file-list (width < 640px)");
    expect(source).not.toContain("min-width: 720px;");
    expect(source).toMatch(
      /grid-template-columns:\s*minmax\(0, 1\.5fr\) minmax\(0, 1fr\)\s*48px 100px 110px;/,
    );
    expect(source).toContain("padding: 8px 152px 8px 14px");
    expect(source).toContain("padding-left: 48px");
    expect(source).not.toContain("minmax(260px, 1.5fr)");
    expect(source).toContain(':title="formatDate(artifact.createdAt)"');
    expect(source).toMatch(
      /\.file-list-row__date\s*\{[^}]*overflow: hidden;[^}]*text-overflow: ellipsis;[^}]*white-space: nowrap;/,
    );
  });
});
