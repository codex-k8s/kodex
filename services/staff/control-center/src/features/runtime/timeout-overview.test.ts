import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import {
  matchesTimeoutSnapshot,
  timeoutGroups,
  filterTimeoutGroups,
  type TimeoutSnapshot,
} from "./timeout-overview";

function sample() {
  return {
    environment: {
      ref: "env_1",
      projectRef: "project_1",
      version: 7,
      currentVersion: {
        ref: "version_a",
        digest: "digest",
        policy: { resources: {} },
      },
    },
    readiness: {
      environmentRef: "env_1",
      environmentVersion: 7,
      publishedVersionRef: "version_a",
      publishedVersionDigest: "digest",
      observedAt: "2026-12-17T00:00:00Z",
      imageBuildLeaseSeconds: 321,
      imagePromotionLeaseSeconds: 999,
      imageAdmissionLeaseSeconds: 123,
      defaultImagePreparationSeconds: 171,
      imageReportLeaseSeconds: 17,
    },
  } as unknown as TimeoutSnapshot;
}

describe("Обзор таймаутов", () => {
  it("сверяет окружение, версию, опубликованную редакцию, дайджест и время чтения", () => {
    const { environment, readiness } = sample();
    expect(matchesTimeoutSnapshot(environment, readiness)).toBe(true);
    for (const change of [
      { environmentVersion: 8 },
      { environmentRef: "env_2" },
      { publishedVersionRef: "version_b" },
      { publishedVersionDigest: "other" },
      { observedAt: "" },
    ])
      expect(
        matchesTimeoutSnapshot(environment, { ...readiness, ...change }),
      ).toBe(false);
    expect(matchesTimeoutSnapshot(environment)).toBe(false);
  });
  it("не выдаёт значения из файлов развёртывания за действующие настройки", () => {
    const empty = timeoutGroups("ru").flatMap((group) => group.rows);
    expect(
      empty.find((row) => row.source.includes("BUILD_LEASE_DURATION"))?.value,
    ).toBe("Нет данных");
    expect(
      empty.find((row) => row.source.includes("EXECUTION_TIMEOUT"))?.value,
    ).toBe("Выберите окружение");
    const rows = timeoutGroups("ru", sample()).flatMap((group) => group.rows);
    expect(
      rows
        .filter((row) => row.value.includes("по данным сервера"))
        .map((row) => row.value.split(" ")[0]),
    ).toEqual(["321", "123", "999", "17"]);
    expect(
      rows.find((row) => row.source.includes("imagePreparationSeconds"))?.value,
    ).toBe("171 с · по умолчанию на сервере");
    expect(
      rows.find((row) => row.source.includes("WORKLOAD_WAITING_REGISTRY"))
        ?.value,
    ).toBe("В пределах запуска Pod");
    expect(
      rows.find((row) => row.source.includes("EXECUTION_TIMEOUT"))?.value,
    ).toBe("В окружении не задано");
    expect(
      rows.find((row) => row.source.includes("podStartupSeconds"))?.value,
    ).toBe("В окружении не задано");
    expect(
      rows.find((row) => row.source.includes("BUILD_LEASE_DURATION"))?.help,
    ).toContain("продлевает");
  });
  it("помечает справочные сроки из базовых манифестов отдельно от настроек сервера", () => {
    const rows = timeoutGroups("ru", sample()).flatMap((group) => group.rows);
    for (const [source, seconds] of [
      ["ROLE_IMAGE_BUILDER_RENEW_INTERVAL", "20"],
      ["RUNTIME_CONTROLLER_FILE_TRANSFER_TIMEOUT", "120"],
      ["RUNTIME_CONTROLLER_REQUEST_TIMEOUT", "5"],
    ] as const) {
      const row = rows.find((item) => item.source.includes(source));
      expect(row?.value).toBe(seconds + " с · базовый манифест");
      expect(row?.help).toContain("Действующее значение не передаётся");
    }
  });
  it("показывает настройки версии отдельно от предела контроллера и отсеивает невозможный срок", () => {
    const snapshot = sample();
    Object.assign(snapshot.environment.currentVersion.policy.resources, {
      imagePreparationSeconds: 1600,
      podStartupSeconds: 81,
      turnSeconds: 14400,
    });
    const rows = timeoutGroups("en", snapshot).flatMap((group) => group.rows);
    expect(
      rows.find((row) => row.source.includes("imagePreparationSeconds"))?.value,
    ).toContain("1,600 s · environment version");
    expect(
      rows.find((row) => row.source.includes("podStartupSeconds"))?.value,
    ).toContain("81 s · environment version");
    expect(
      rows.find((row) => row.source.includes("EXECUTION_TIMEOUT"))?.help,
    ).toContain("smaller");
    expect(
      rows.find((row) => row.source.includes("EXECUTION_TIMEOUT"))?.value,
    ).toContain("14,400 s · environment version");
    snapshot.environment.currentVersion.policy.resources.turnSeconds = 1;
    expect(
      timeoutGroups("en", snapshot)
        .flatMap((group) => group.rows)
        .find((row) => row.source.includes("turnSeconds"))?.value,
    ).toBe("Unavailable");
  });
  it("выводит источники настроек от очереди до контрольной точки в обоих языках", () => {
    const groups = timeoutGroups("ru");
    const sources = groups.flatMap((group) =>
      group.rows.map((row) => row.source),
    );
    expect(
      timeoutGroups("en").flatMap((group) =>
        group.rows.map((row) => row.source),
      ),
    ).toEqual(sources);
    for (const source of [
      "Run.queueReason",
      "workspaceLockBudget",
      "MaximumSynchronousMCPToolTimeoutSeconds",
      "timeout_seconds",
      "nativeCheckpointTimeout",
      "REQUEST_TIMEOUT",
      "BoundExecutionDeadline",
      "WorkflowStep.timeoutSeconds",
    ])
      expect(sources.some((name) => name.includes(source))).toBe(true);
  });
  it("связывает обе точки входа и фокус на редактируемых сроках", () => {
    for (const page of ["AdministrationPage", "RuntimeEnvironmentsPage"]) {
      expect(
        readFileSync(
          new URL("../../pages/" + page + ".vue", import.meta.url),
          "utf8",
        ),
      ).toContain("<RuntimeTimeoutOverview");
    }
    const editor = readFileSync(
      new URL("../../pages/RuntimeEnvironmentEditorPage.vue", import.meta.url),
      "utf8",
    );
    expect(editor).toContain('route.hash === "#timeouts"');
    expect(editor).toContain("heading?.focus");
    expect(
      readFileSync(
        new URL("./RuntimeEnvironmentPolicyFields.vue", import.meta.url),
        "utf8",
      ),
    ).toContain('data-timeouts-heading tabindex="-1"');
  });
});

describe("Поиск по таймаутам", () => {
  it("отделяет три изменяемых в окружении поля от общих сроков и подэтапов", () => {
    for (const locale of ["ru", "en"]) {
      const groups = timeoutGroups(locale, sample());
      const rows = filterTimeoutGroups(groups, "", true).flatMap(
        (group) => group.rows,
      );
      expect(rows.map((row) => row.setting)).toEqual([
        "imagePreparationSeconds",
        "podStartupSeconds",
        "turnSeconds",
      ]);
      expect(
        filterTimeoutGroups(groups, "WORKLOAD_WAITING_REGISTRY", true),
      ).toEqual([]);
      expect(
        filterTimeoutGroups(
          groups,
          "  controller    EXECUTION_timeout ",
          true,
        )[0]?.rows.map((row) => row.setting),
      ).toEqual(["turnSeconds"]);
    }
  });
  it("сопоставляет заголовок с именем настройки и сохраняет строки при сбросе", () => {
    const groups = timeoutGroups("ru");
    expect(
      filterTimeoutGroups(
        groups,
        "ЗАПУСК workspaceLockBudget",
        false,
      )[0]?.rows.map((row) => row.title),
    ).toEqual(["Подготовка рабочей области"]);
    expect(
      filterTimeoutGroups(groups, "несуществующая настройка", false),
    ).toEqual([]);
    expect(filterTimeoutGroups(groups, "", false)).toEqual(groups);
  });
});
