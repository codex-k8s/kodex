import { describe, expect, it } from "vitest";
import { toolActivityDetails } from "./tool-activity-details";

function integrationDetails(
  fields: Record<string, unknown>,
  locale = "ru",
  capabilityRef = "op.4561657f86a58366",
) {
  return toolActivityDetails(
    {
      ref: "tcl_fixture",
      tool: "invoke_integration",
      capabilityRef,
      revision: 2,
      state: "SUCCEEDED",
      durationMs: 180,
      safeParameters: {
        capability_key: capabilityRef,
        connection_ref: "icn_fixture123",
        searchActivity: {
          grantVersion: "1",
          connectionVersion: "2",
          resultCount: 0,
          unresponsiveCount: 1,
          ...fields,
        },
      },
      safeResult: JSON.stringify({
        version: 1,
        invocationRef: "inv_fixture123",
        state: "SUCCEEDED",
        inputSHA256: "b".repeat(64),
      }),
    },
    locale,
    (code) => code,
  );
}

function searchOutput(fields: Record<string, unknown>, locale = "ru") {
  return integrationDetails(fields, locale)?.output;
}

describe("Чтение страниц в истории вызовов", () => {
  it("различает скрытый адрес и формат результата", () => {
    const read = "op.52f7ff1b17fb2b34";
    const fields = { format: "raw", bytes: 959 };
    const hidden = integrationDetails(fields, "ru", read);
    expect(hidden?.summary).toBe(
      "GET · Адрес недоступен в истории · Markdown · 959 байт",
    );
    expect(hidden?.input).toContain("Markdown · raw");
    expect(
      integrationDetails(
        { ...fields, url: "https://example.org/.env" },
        "en",
        read,
      )?.summary,
    ).toBe("GET · Address unavailable in history · Markdown · 959 bytes");
    expect(
      integrationDetails(
        { ...fields, url: "https://example.org/test" },
        "ru",
        read,
      )?.summary,
    ).toBe("GET https://example.org/test · Markdown · 959 байт");
  });
});

describe("Ошибки поисковых систем в истории вызовов", () => {
  it("различает причины сбоев источников при успешном ответе SearXNG", () => {
    const fields = {
      unresponsiveCount: 4,
      engineFailures: {
        bing: "CAPTCHA",
        duckduckgo: "ACCESS_DENIED",
        braveapi: "RATE_LIMITED",
        wikipedia: "PARSE_ERROR",
      },
    };
    const output = searchOutput(fields);
    expect(output).toContain("Bing · Требуется проверка CAPTCHA");
    expect(output).toContain("DuckDuckGo · Источник отклонил запрос");
    expect(output).toContain("Brave Search API · Достигнут лимит запросов");
    expect(output).toContain("Wikipedia · Не удалось разобрать ответ");
    expect(output).not.toMatch(/ACCESS_DENIED|RATE_LIMITED|PARSE_ERROR/);
    expect(searchOutput(fields, "en")).toContain("Bing · CAPTCHA required");
  });
  it("различает пустую выдачу, отказ и результат запасного источника", () => {
    const failures = {
      "bing images": "TIMEOUT",
      "yandex images": "PROXY_ERROR",
    };
    const unavailable = {
      searchStatus: "UNAVAILABLE",
      unresponsiveCount: 2,
      engineFailures: failures,
    };
    expect(searchOutput(unavailable)).toContain("Источники недоступны");
    expect(searchOutput(unavailable)).toContain(
      "Bing Images · Истекло время ожидания",
    );
    expect(searchOutput(unavailable)).toContain(
      "Yandex Images · Ошибка прокси",
    );
    expect(searchOutput(unavailable, "en")).toContain(
      "Bing Images · Timed out",
    );
    expect(searchOutput({ ...unavailable, resultCount: 1 })).not.toContain(
      "Источники недоступны",
    );
    expect(searchOutput({ searchStatus: "PARTIAL", resultCount: 1 })).toContain(
      "Ответили не все источники",
    );
    expect(
      searchOutput({ searchStatus: "NO_MATCH", unresponsiveCount: 0 }),
    ).toContain("Подходящих результатов нет");
    expect(searchOutput({ searchStatus: "NO_MATCH" })).not.toContain(
      "Подходящих результатов нет",
    );
    expect(searchOutput({ searchStatus: "NEVER" })).not.toContain("NEVER");
  });
  it("скрывает подменённую разбивку и не приписывает причину пустой выдаче", () => {
    for (const fields of [
      {},
      { unresponsiveCount: 0 },
      { unresponsiveCount: 0, engineFailures: { bing: "CAPTCHA" } },
      { engineFailures: { bing: "CAPTCHA", wikipedia: "RATE_LIMITED" } },
      { engineFailures: { bing: "CAPTCHA NEVER" } },
      { engineFailures: { NEVER: "CAPTCHA" } },
      { engineFailures: { bing: ["CAPTCHA"] } },
      { engineFailures: { bing: "CAPTCHA" }, error: "NEVER" },
      {
        unresponsiveCount: 2,
        engineFailures: { bing: "CAPTCHA", duckduckgo: "NEVER" },
      },
    ]) {
      const output = searchOutput(fields);
      expect(output).toContain("Результаты · 0");
      expect(output).not.toMatch(/NEVER|CAPTCHA|лимит запросов/);
    }
  });
});

describe("Просмотр подготовленной папки", () => {
  function listing(path: string, state: "FAILED" | "SUCCEEDED" = "FAILED") {
    return toolActivityDetails(
      {
        ref: "tcl_listing",
        durationMs: 0,
        safeResult: "",
        tool: "CODEX_DYNAMIC_TOOL",
        revision: 1,
        state,
        safeParameters: {
          namespace: "workspace",
          tool: "list_workspace_files",
          workspaceActivity: { path },
        },
      },
      "ru",
      (code) => code,
    );
  }

  it("подсказывает, как проверить исходную папку и опубликованный результат", () => {
    const details = listing("outbox/Проект/Сайт");
    expect(details?.input).toBe("outbox/Проект/Сайт");
    expect(details?.output).toContain("исходную папку в work");
    expect(details?.output).toContain("результат в чате");
  });

  it("не приписывает причину успеху, другой ошибке или скрытому пути", () => {
    expect(listing("outbox/Проект/Сайт", "SUCCEEDED")?.output).toBe("");
    for (const path of [
      "work/Проект/Сайт",
      "outbox",
      "outbox/Проект",
      "outbox/Проект/.env",
      "outbox/../Папка",
    ])
      expect(listing(path)?.output).toBe("");
  });
});
