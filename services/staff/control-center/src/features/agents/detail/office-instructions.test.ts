import { describe, it, expect } from "vitest";
import { officeInstructions } from "./office-instructions";
import {
  addSearchSource,
  searchHosts,
  searchSources,
  webEngines,
} from "@/features/runtime/search-sources";
import { emptyRuntimeWebAccessRule } from "@/features/runtime/environment-form";
import type { RuntimeWebAccess } from "@/shared/api/generated/openapi/types.gen";
const [wiki, science] = searchSources;
const access: RuntimeWebAccess = {
  mode: "ALLOWLIST_READ_ONLY",
  rules: [emptyRuntimeWebAccessRule("ALLOWLIST_READ_ONLY")],
};
describe("Настройка документов и поиска", () => {
  it.each(webEngines)(
    "ограничивает шаблон одним источником SearXNG %s",
    (engine) => {
      const host = "search.example.org";
      const allowed = {
        ...access,
        rules: [
          { ...emptyRuntimeWebAccessRule(access.mode), domainPattern: host },
        ],
      };
      for (const ru of [true, false]) {
        const value = officeInstructions(ru, host, allowed, engine);
        expect(value).toContain(
          `https://${host}/search?engines=${engine}&language=ru-RU&format=json&q=QUERY`,
        );
        expect(value).not.toContain("categories=general");
        expect(value).toContain("unresponsive_engines");
        expect(officeInstructions(ru, host, access, engine)).not.toContain(
          "read_public_web",
        );
        expect(
          officeInstructions(ru, wiki, addSearchSource(access, wiki), engine),
        ).not.toContain("read_public_web");
      }
      expect(
        officeInstructions(
          true,
          host,
          allowed,
          "google&q=test" as typeof engine,
        ),
      ).not.toContain("read_public_web");
    },
  );
  it("заполняет пустой домен одним GET, последующие домены сохраняют порядок", () => {
    const first = addSearchSource(access, wiki);
    const next = addSearchSource(first, science);
    expect(access.rules[0]?.domainPattern).toBe("");
    expect(first.rules).toEqual([
      {
        domainPattern: wiki,
        protocol: "HTTPS",
        port: 443,
        httpMethods: ["GET"],
      },
    ]);
    expect(addSearchSource(next, wiki)).toBe(next);
    expect(searchHosts(next)).toEqual([wiki, science]);
    expect(officeInstructions(true, wiki, next)).toContain("list=search");
    expect(officeInstructions(true, science, next)).toContain(
      "filter=language:ru",
    );
    expect(officeInstructions(true, "", next)).not.toContain("read_public_web");
  });
  it("не добавляет сайт без явного доступа и не повышает права с HEAD до GET", () => {
    for (const mode of ["NONE", "ALLOWLIST_FULL", "FULL_PUBLIC"] as const) {
      const disabled = { ...access, mode };
      expect(addSearchSource(disabled, wiki)).toBe(disabled);
      expect(searchHosts(disabled)).toEqual([]);
    }
    const limited = addSearchSource(access, wiki);
    for (const rule of limited.rules) rule.httpMethods = ["HEAD"];
    expect(addSearchSource(limited, wiki)).toBe(limited);
    expect(officeInstructions(true, wiki, limited)).not.toContain(wiki);
  });
  it("использует для SearXNG только точный разрешённый домен без URL, подстановок и ключей", () => {
    const host = "search.example.org";
    const rules = [
      host,
      "*.example.org",
      "test.example.org/path",
      "https://bad.example.org",
      "invalid\nexample.org",
      "bad..example.org",
      "bad-.example.org",
      host,
    ].map((domainPattern) => ({
      ...emptyRuntimeWebAccessRule(access.mode),
      domainPattern,
    }));
    const allowed = { ...access, rules };
    expect(searchHosts(allowed)).toEqual([host]);
    expect(officeInstructions(false, host, allowed)).toContain(
      "https://search.example.org/search?categories=general&language=ru-RU&format=json&q=QUERY",
    );
    expect(
      officeInstructions(false, "another.example.org", allowed),
    ).not.toContain("https://");
  });
});
