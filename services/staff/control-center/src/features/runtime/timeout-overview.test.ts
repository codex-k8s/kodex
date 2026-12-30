import { createSSRApp } from "vue";
import { renderToString } from "@vue/server-renderer";
import { describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import {
  defaultRuntimeEnvironmentPolicy,
  runtimeTimeoutFields,
  runtimeResourceBounds,
  runtimeResourceProblems,
  normalizeRuntimeEnvironmentInput,
} from "./environment-form";
import RuntimeEnvironmentPolicyFields from "./RuntimeEnvironmentPolicyFields.vue";
import { readFileSync } from "node:fs";
import {
  matchesTimeoutSnapshot,
  timeoutGroups,
  filterTimeoutGroups,
  type TimeoutSnapshot,
} from "./timeout-overview";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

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
  it.each(["ru", "en"] as const)(
    "объясняет паузу при согласовании и отсчёт параллельных этапов в %s",
    (locale) => {
      const rows = timeoutGroups(locale).flatMap((group) => group.rows);
      const help = rows.find((row) =>
        row.source.includes("approvalTimeoutSeconds"),
      )?.help;
      if (locale === "ru") {
        expect(help).toContain(
          "процесса и ожидающего этапа приостанавливается",
        );
        expect(help).toContain("этапы без согласования продолжают");
      } else {
        expect(help).toContain("workflow and waiting step timers pause");
        expect(help).toContain("other active steps keep running");
      }
    },
  );
  it.each(["ru", "en"])(
    "различает общую длительность, первый фрагмент и простой по умолчанию в %s",
    (locale) => {
      const rows = timeoutGroups(locale, sample())
        .flatMap((group) => group.rows)
        .filter((row) => row.setting?.startsWith("model"));
      expect(rows.map((row) => row.value)).toEqual(
        [900, 180, 120].map(
          (value) =>
            String(value) +
            (locale === "ru" ? " с · по умолчанию" : " s · default"),
        ),
      );
      for (const row of rows.slice(1))
        expect(row.help).toContain(
          locale === "ru" ? "запроса и хода" : "request and turn",
        );
    },
  );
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
  it("показывает настройки версии отдельно от значения контроллера по умолчанию и отсеивает невозможный срок", () => {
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
    ).toContain("overrides the controller default");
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
  it.each(runtimeTimeoutFields)(
    "сохраняет %s и отличает значение версии от справочного",
    (key) => {
      const policy = defaultRuntimeEnvironmentPolicy();
      const { min, max } = runtimeResourceBounds[key];
      for (const seconds of [min - 1, max + 1, 0, 1.5]) {
        expect(runtimeResourceProblems({ [key]: seconds })).toContainEqual({
          field: "policy.resources." + key,
          message: "runtime.timeoutRangeError",
        });
      }
      for (const seconds of [min, max]) {
        policy.resources[key] = seconds;
        const input = normalizeRuntimeEnvironmentInput({
          name: "Проверка",
          description: "",
          imageArtifactRef: "img_fixture",
          values: [],
          secretBindings: [],
          tools: [],
          policy,
        });
        const snapshot = sample();
        Object.assign(
          snapshot.environment.currentVersion.policy.resources,
          input.policy.resources,
        );
        const selected = timeoutGroups("en", snapshot)
          .flatMap((group) => group.rows)
          .filter((row) => row.setting === key);
        expect(selected.map((row) => row.value)).toEqual([
          new Intl.NumberFormat("en").format(seconds) +
            (seconds === 604800
              ? " s (7 d) · environment version"
              : " s · environment version"),
        ]);
      }
    },
  );
  it("отделяет все изменяемые в окружении поля от общих сроков", () => {
    for (const locale of ["ru", "en"]) {
      const groups = timeoutGroups(locale, sample());
      const rows = filterTimeoutGroups(groups, "", true).flatMap(
        (group) => group.rows,
      );
      expect(rows.map((row) => row.setting)).toEqual(runtimeTimeoutFields);
      expect(
        filterTimeoutGroups(
          groups,
          "WORKLOAD_WAITING_REGISTRY",
          true,
        )[0]?.rows.map((row) => row.setting),
      ).toEqual(["imagePullSeconds"]);
      expect(
        filterTimeoutGroups(
          groups,
          "RUNTIME_CONTROLLER_FILE_TRANSFER_TIMEOUT",
          true,
        ),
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

describe("Срок допуска холодного запуска", () => {
  for (const locale of ["ru", "en"] as const) {
    const ru = locale === "ru";
    const title = ru ? "Запуск окружения" : "Environment startup limit";
    const limit = ru ? "не более 30 с" : "at most 30 s";
    const renewal = ru
      ? "Продление аренды не сдвигает"
      : "Renewing the lease does not extend";
    it(`отделяет значение окружения от справочной границы и сохраняет подсказку при фильтрации (${locale})`, () => {
      const snapshot = sample();
      for (const value of [undefined, 10, 120, 300]) {
        const resources = snapshot.environment.currentVersion.policy.resources;
        if (value === undefined) delete resources.podStartupSeconds;
        else resources.podStartupSeconds = value;
        const groups = timeoutGroups(locale, snapshot);
        const field = filterTimeoutGroups(
          groups,
          "podStartupSeconds",
          true,
        ).flatMap((group) => group.rows);
        expect(field).toHaveLength(1);
        expect(field[0]?.title).toBe(title);
        expect(field[0]?.value).toContain(
          value === undefined
            ? ru
              ? "В окружении не задано"
              : "Unset in this environment"
            : String(value),
        );
        expect(field[0]?.help).toContain(limit);
        expect(field[0]?.help).toContain(renewal);
        const reference = filterTimeoutGroups(
          groups,
          "RUNTIME_STARTUP_TIMEOUT",
          false,
        ).flatMap((group) => group.rows);
        expect(reference).toHaveLength(1);
        expect(reference[0]?.setting).toBeUndefined();
        expect(reference[0]?.value).toContain(
          ru
            ? "после выдачи допуска · справочно"
            : "after authorization · reference",
        );
        expect(reference[0]?.source).toContain("projection.ExpiresAt");
        expect(reference[0]?.help).toContain(ru ? "подготовку тома" : "volume");
        expect(reference[0]?.help).toContain(
          ru ? "до выдачи допуска" : "before authorization",
        );
      }
    });
    it(`связывает подсказку с полем запуска без изменения диапазона и выбранного значения (${locale})`, async () => {
      const previous = i18n.global.locale.value;
      try {
        i18n.global.locale.value = locale;
        const policy = defaultRuntimeEnvironmentPolicy();
        policy.resources.podStartupSeconds = 120;
        const app = createSSRApp(RuntimeEnvironmentPolicyFields, {
          policy,
          disabled: false,
        });
        app.use(i18n);
        const html = await renderToString(app);
        const field = html.match(
          /<input[^>]*name="runtime-timeout-podStartupSeconds"[^>]*>/,
        )?.[0];
        expect(field).toContain('min="10"');
        expect(field).toContain('max="300"');
        expect(field).toContain('value="120"');
        const id = field?.match(
          /aria-describedby="[^"]* ([^"]+-startup-window)"/,
        )?.[1];
        if (!id) throw new Error("Missing startup help reference");
        expect(html).toContain(title);
        const description = html.split(`id="${id}"`)[1]?.split("</p>")[0];
        for (const phrase of [
          limit,
          renewal,
          ru ? "рабочей области" : "workspace",
          ru ? "предварительная загрузка" : "image prefetch",
        ]) {
          expect(description).toContain(phrase);
        }
      } finally {
        i18n.global.locale.value = previous;
      }
    });
  }
});

it("выбирает точные единицы для многодневной версии и не округляет неполные минуты", async () => {
  const policy = defaultRuntimeEnvironmentPolicy();
  Object.assign(policy.resources, {
    turnSeconds: 259200,
    imagePreparationSeconds: 3600,
    modelRequestSeconds: 3599,
    modelFirstDeltaSeconds: 180,
    modelIdleSeconds: 7,
  });
  const app = createSSRApp(RuntimeEnvironmentPolicyFields, {
    policy,
    disabled: false,
  });
  app.use(i18n);
  const html = await renderToString(app);
  for (const [field, count, unit] of [
    ["turnSeconds", 3, 86400],
    ["imagePreparationSeconds", 1, 3600],
    ["modelRequestSeconds", 3599, 1],
    ["modelFirstDeltaSeconds", 3, 60],
    ["modelIdleSeconds", 7, 1],
  ] as const) {
    const row = html
      .split('name="runtime-timeout-' + field + '"')[1]
      ?.split("</select>")[0];
    expect(row?.split(">")[0]).toContain('value="' + String(count) + '"');
    expect(row).toContain('<option value="' + String(unit) + '"');
  }
});
