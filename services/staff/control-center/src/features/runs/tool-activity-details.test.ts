import { describe, expect, it } from "vitest";
import { toolActivityDetails } from "./tool-activity-details";

function searchOutput(fields: Record<string, unknown>, locale = "ru") {
  const capabilityRef = "op.4561657f86a58366";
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
  )?.output;
}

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
