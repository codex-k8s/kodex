import { describe, expect, it } from "vitest";
import { resourceIconPath } from "./entity-icon-api";

describe("ссылка на изображение проекта или процесса", () => {
  it("принимает только точный относительный маршрут просмотра ревизии", () => {
    const path =
      "/api/v1/artifacts/art_fixture/revisions/arv_fixture/content?purpose=PREVIEW";
    expect(resourceIconPath(path)).toBe(path);
    expect(resourceIconPath(`https://example.invalid${path}`)).toBeUndefined();
    expect(
      resourceIconPath(path.replace("PREVIEW", "DOWNLOAD")),
    ).toBeUndefined();
    expect(
      resourceIconPath(path.replace("/revisions/arv_fixture", "")),
    ).toBeUndefined();
  });
});
