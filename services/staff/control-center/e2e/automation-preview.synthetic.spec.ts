import { installSyntheticCsrf } from "./fixtures/browser-session";
import { syntheticCatalogRun } from "./fixtures/catalog-run";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";
import { expect, test } from "@playwright/test";
import type {
  Schedule,
  ScheduleInput,
  SchedulePreview,
  SchedulePreviewInput,
  ScheduleRunOccurrence,
  TemplateVariable,
} from "../src/shared/api/generated/openapi/types.gen";

const digest = "a".repeat(64);
function savedSchedule(targetType: "AGENT" | "WORKFLOW"): Schedule {
  const target = {
    type: targetType,
    ref: targetType === "AGENT" ? "agent_preview" : "workflow_preview",
    displayName: "Цель предпросмотра",
    version: 3,
  };
  const spec = {
    name: "Утренняя сводка",
    target,
    preset: "DAILY" as const,
    cronExpression: "0 9 * * *",
    timezone: "Europe/Saratov",
    input: { task: "Старый входной параметр", retained: { exact: true } },
    automationText: "Сохранённая задача",
    promptInputs: {},
    sessionPolicy: "NEW_EACH_RUN" as const,
    notificationPolicy: "CONTROL_CENTER_ONLY" as const,
    dstGapPolicy: "SHIFT_FORWARD" as const,
    dstFoldPolicy: "RUN_ONCE_EARLIEST" as const,
    misfirePolicy: "COALESCE" as const,
    overlapPolicy: "FORBID" as const,
    targetVersion: 3,
    targetDigest: digest,
  };
  return {
    ...spec,
    ref: "schedule_preview",
    version: 7,
    projectRef: "project_preview",
    state: "ACTIVE",
    timeOfDay: "09:00",
    nextActions: ["EDIT"],
    currentRevision: {
      ...spec,
      ref: "revision_saved",
      revision: 7,
      digest,
      createdAt: "2026-09-06T00:00:00Z",
    },
  };
}
function materialized(
  body: SchedulePreviewInput,
  saved: Schedule,
): SchedulePreview {
  const response: SchedulePreview = {
    normalizedCronExpression: "0 9 * * *",
    occurrences: [
      "2026-09-07T05:00:00Z",
      "2026-09-08T05:00:00Z",
      "2026-09-09T05:00:00Z",
      "2026-09-10T05:00:00Z",
      "2026-09-11T05:00:00Z",
    ],
    dstGapPolicy: "SHIFT_FORWARD",
    dstFoldPolicy: "RUN_ONCE_EARLIEST",
    misfirePolicy: "COALESCE",
    overlapPolicy: "FORBID",
  };
  const context = body.materialization;
  if (!context) return response;
  const current = context.mode === "CURRENT_REVISION";
  const variable = (name: string): TemplateVariable => ({
    name: `automation.${name}`,
    valueType: "STRING",
    description:
      name === "ref"
        ? "Ссылка Автоматизации"
        : `i18n:AUTOMATION_VARIABLE_${name.toUpperCase()}`,
    example: name === "revision" ? (current ? "7" : "") : name,
    source: "AUTOMATION",
    collection: false,
    available: name !== "revision" || current,
    reason:
      name === "revision" && !current ? "REVISION_NOT_SAVED" : "AVAILABLE",
    itemFields: [],
  });
  response.automationVariables = [
    variable("ref"),
    variable("name"),
    variable("task"),
    variable("scheduled_at"),
    variable("timezone"),
    variable("revision"),
  ];
  response.materializationPin = {
    scheduleRef: saved.ref,
    scheduleVersion: saved.version,
    scheduledFor: response.occurrences[0] ?? "",
    timezone: saved.timezone,
    continuation: false,
    revisionAvailable: current,
    mode: current ? "CURRENT_REVISION" : "DRAFT",
    executionActorRef: current ? "saved_author" : "current_viewer",
    baseRevisionRef: saved.currentRevision.ref,
    baseRevisionDigest: digest,
    ...(current
      ? { revisionRef: saved.currentRevision.ref, revisionDigest: digest }
      : {}),
  };
  response.materializedPrompt = {
    safePreview: context.task,
    diagnostics: [],
    complete: true,
    templateRef: "template_preview",
    templateDigest: digest,
    materializationDigest: digest,
    effectiveCapabilities: [],
    serviceTemplateRevision: "1",
    serviceTemplateDigest: digest,
    variableSnapshotDigest: digest,
    locale: "ru",
    slots: [],
    sections: [
      {
        source: "USER_TEMPLATE",
        userKind: "AUTOMATION_TASK",
        content: context.task,
      },
    ],
    contextPin: {
      digest,
      ...(context.targetType === "AGENT"
        ? { agentRef: context.targetRef }
        : {
            agentRef: "coordinator",
            workflowRef: context.targetRef,
            workflowRevisionRef: "workflow_revision",
            workflowStageKey: "workflow.coordinator.initial",
          }),
    },
    ...(context.includeFullMaterialization
      ? {
          fullMaterializedPrompt: `Служебный блок платформы ${context.targetType}\n\nЗадача Автоматизации: ${context.task}`,
        }
      : {}),
  };
  return response;
}

for (const manualFilter of [false, true]) {
  test(`ссылка на архивную автоматизацию ${manualFilter ? "сохраняет выбранный фильтр" : "показывает строку в архиве"}`, async ({
    page,
  }) => {
    const saved: Schedule = { ...savedSchedule("AGENT"), state: "ARCHIVED" };
    const failures: string[] = [];
    let releaseLinkedRead: (() => void) | undefined;
    let reads = 0;
    page.on("pageerror", (error) => failures.push(error.message));
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname === `/api/v1/schedules/${saved.ref}`) {
        if (++reads === 2 && manualFilter) {
          await new Promise<void>((resolve) => (releaseLinkedRead = resolve));
        }
        await route.fulfill({ json: saved });
        return;
      }
      await forwardSyntheticStaticRequest(route);
    });

    await page.goto(
      "/e2e/fixtures/automation-preview.html?history&direct-link",
    );
    const filter = page.locator('select[name="automation-state"]');
    const details = page.getByRole("heading", {
      name: saved.name,
      exact: true,
    });
    const selectedRow = page.locator('.automation-row[aria-current="true"]');
    const note = page.getByText(
      "Ранее выбранная автоматизация не входит в текущий фильтр.",
    );
    if (manualFilter) {
      await expect.poll(() => reads).toBe(2);
      await expect(filter).toHaveValue("CURRENT");
      await filter.selectOption("PAUSED");
      releaseLinkedRead?.();
      await expect(details).toBeVisible();
      await expect(filter).toHaveValue("PAUSED");
    } else {
      await expect(details).toBeVisible();
      await expect(filter).toHaveValue("ARCHIVED");
      await expect(selectedRow).toContainText(saved.name);
      await expect(note).toBeHidden();
      await filter.selectOption("CURRENT");
      await expect(details).toBeVisible();
    }
    await expect(selectedRow).toBeHidden();
    await expect(note).toBeVisible();
    expect(failures).toEqual([]);
  });
}

test("история автоматизации обновляет открытый список и игнорирует запоздалый ответ", async ({
  page,
}) => {
  const saved = {
    ...savedSchedule("AGENT"),
    nextRunAt: "2026-09-07T05:00:00Z",
  };
  const failures: string[] = [];
  let items: ScheduleRunOccurrence[] = [];
  let historyReads = 0;
  let releasePrevious: (() => void) | undefined;
  page.on("pageerror", (error) => failures.push(error.message));
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (url.pathname === `/api/v1/schedules/${saved.ref}`) {
      await route.fulfill({ json: saved });
      return;
    }
    if (url.pathname === `/api/v1/schedules/${saved.ref}/runs`) {
      const response = { items, nextPageToken: "" };
      if (++historyReads === 2)
        await new Promise<void>((resolve) => (releasePrevious = resolve));
      await route.fulfill({ json: response });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  const snapshot = (schedule: Schedule) =>
    page.evaluate(
      (value) =>
        window.dispatchEvent(
          new CustomEvent("fixture-schedule-snapshot", { detail: value }),
        ),
      schedule,
    );
  await page.goto("/e2e/fixtures/automation-preview.html?history");
  await expect(page.getByRole("heading", { name: saved.name })).toBeVisible();
  await page.getByRole("button", { name: "Запуски", exact: true }).click();
  await expect(
    page.getByText("У этой автоматизации ещё нет запусков."),
  ).toBeVisible();
  expect(historyReads).toBe(1);
  const due = { ...saved, nextRunAt: "2026-09-08T05:00:00Z" };
  await snapshot(due);
  await expect.poll(() => historyReads).toBe(2);
  const occurrence: ScheduleRunOccurrence = {
    scheduleRef: saved.ref,
    scheduleRevisionRef: saved.currentRevision.ref,
    scheduleRevision: saved.currentRevision.revision,
    run: {
      ...syntheticCatalogRun(1, saved.projectRef),
      target: { ...saved.target, type: "AGENT" },
      title: "Сформирован отчёт",
      source: "SCHEDULE",
      state: "RUNNING",
    },
  };
  items = [occurrence];
  await snapshot({ ...due, lastOutcome: "MATERIALIZED" });
  await expect(page.getByText("Сформирован отчёт")).toBeVisible();
  await expect(page.getByText("Выполняется", { exact: true })).toBeVisible();
  expect(historyReads).toBe(3);
  releasePrevious?.();
  await snapshot({
    ...due,
    lastOutcome: "MATERIALIZED",
    name: "Проверка обновлена",
  });
  await expect(
    page.getByRole("heading", { name: "Проверка обновлена" }),
  ).toBeVisible();
  await expect(page.getByText("Сформирован отчёт")).toBeVisible();
  await page.evaluate(
    (run) =>
      window.dispatchEvent(
        new CustomEvent("fixture-run-snapshot", { detail: run }),
      ),
    { ...occurrence.run, state: "SUCCEEDED", version: 2, lastEventSequence: 2 },
  );
  await expect(page.getByText("Завершён", { exact: true })).toBeVisible();
  expect(historyReads).toBe(3);
  expect(failures).toEqual([]);
});

test("черновик расписания не меняет действующую задачу до подтверждения публикации", async ({
  page,
}) => {
  const failures: string[] = [];
  const writes: string[] = [];
  const initial = savedSchedule("AGENT");
  const path = `/api/v1/projects/${initial.projectRef}/automations/schedules/${initial.ref}`;
  const revised = "Подготовить сводку за предыдущий день";
  let saved: Schedule = { ...initial, state: "PAUSED" };
  await installSyntheticCsrf(page.context(), "a");
  page.on("pageerror", (error) => failures.push(error.message));
  page.on("console", (message) => {
    if (["warning", "error"].includes(message.type()))
      failures.push(message.text());
  });
  await page.route("**/*", async (route) => {
    const url = new URL(route.request().url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (
      url.pathname === `/api/v1/schedules/${saved.ref}` &&
      route.request().method() === "GET"
    ) {
      await route.fulfill({ json: saved });
      return;
    }
    if (url.pathname === "/api/v1/schedules/preview") {
      const body = route.request().postDataJSON() as SchedulePreviewInput;
      await route.fulfill({ json: materialized(body, saved) });
      return;
    }
    if (
      url.pathname === `${path}/draft` &&
      route.request().method() === "PUT"
    ) {
      writes.push("draft");
      const draft = route.request().postDataJSON() as ScheduleInput;
      saved = { ...saved, draft, version: 8, nextActions: ["EDIT", "PUBLISH"] };
      await route.fulfill({ json: saved });
      return;
    }
    if (
      url.pathname === `${path}/publish` &&
      route.request().method() === "POST" &&
      saved.draft
    ) {
      writes.push("publish");
      const automationText = saved.draft.automationText;
      saved = {
        ...initial,
        state: "PAUSED",
        version: 9,
        automationText,
        currentRevision: {
          ...initial.currentRevision,
          automationText,
          ref: "revision_new",
          revision: 8,
          digest: "b".repeat(64),
        },
      };
      await route.fulfill({ json: saved });
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      failures.push(`Unexpected API ${url.pathname}`);
      await route.fulfill({
        status: 404,
        json: { status: 404, code: "NOT_FOUND" },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  await page.goto("/e2e/fixtures/automation-preview.html?history");
  const panel = page.locator(".automation-details");
  await panel.getByRole("button", { name: "Изменить автоматизацию" }).click();
  const dialog = page.getByRole("dialog", { name: "Изменить автоматизацию" });
  await dialog.getByLabel("Задача", { exact: true }).fill(revised);
  await dialog
    .getByRole("button", { name: "Сохранить черновик", exact: true })
    .click();
  const draft = panel.locator(".automation-revision");
  await expect(draft).toContainText(revised);
  await expect(panel).toContainText(initial.automationText);
  expect(saved.currentRevision).toEqual(initial.currentRevision);
  expect(writes).toEqual(["draft"]);
  const action = { name: "Опубликовать расписание", exact: true };
  await draft.getByRole("button", action).click();
  const confirmation = page.getByRole("dialog", action);
  await expect(confirmation).toBeVisible();
  expect(writes).toEqual(["draft"]);
  await confirmation.getByRole("button", action).click();
  await expect(draft).toHaveCount(0);
  await expect(panel).toContainText(revised);
  await expect(panel).not.toContainText(initial.automationText);
  await expect(
    panel.locator(".automation-details__status .status-badge"),
  ).toHaveText("Приостановлено");
  expect(writes).toEqual(["draft", "publish"]);
  expect(failures).toEqual([]);
});

for (const width of [390, 2900]) {
  test(`synthetic: Automation DRAFT/CURRENT и задача ${String(width)}px`, async ({
    page,
  }, testInfo) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1600 });
    const failures: string[] = [];
    page.on("pageerror", (error) => failures.push(error.message));
    page.on("console", (message) => {
      if (["warning", "error"].includes(message.type()))
        failures.push(message.text());
    });
    await installSyntheticCsrf(page.context(), "a");
    let saved = savedSchedule("AGENT");
    const requests: SchedulePreviewInput[] = [];
    let delayNext = false;
    let releasePreview: (() => void) | undefined;
    await page.route("**/*", async (route) => {
      const url = new URL(route.request().url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname === "/api/v1/schedules/schedule_preview") {
        await route.fulfill({ json: saved });
        return;
      }
      if (url.pathname === "/api/v1/schedules/preview") {
        const body = route.request().postDataJSON() as SchedulePreviewInput;
        expect(body.limit).toBe(5);
        if (body.materialization) {
          requests.push(body);
          expect(body.materialization.input).toEqual(saved.input);
          expect(body.materialization.expectedScheduleVersion).toBe(7);
          expect(body.materialization).not.toHaveProperty("executionActorRef");
          if (body.materialization.mode === "CURRENT_REVISION")
            expect(body.materialization.task).toBe(saved.automationText);
        }
        const response = materialized(body, saved);
        if (body.materialization && delayNext) {
          delayNext = false;
          await new Promise<void>((resolve) => {
            releasePreview = resolve;
          });
          releasePreview = undefined;
        }
        await route.fulfill({ json: response });
        return;
      }
      if (url.pathname.startsWith("/api/")) {
        failures.push(`Unexpected API ${url.pathname}`);
        await route.fulfill({
          status: 404,
          json: { status: 404, code: "NOT_FOUND" },
        });
        return;
      }
      await forwardSyntheticStaticRequest(route);
    });
    for (const targetType of ["AGENT", "WORKFLOW"] as const) {
      saved = savedSchedule(targetType);
      await page.goto("/e2e/fixtures/automation-preview.html");
      const editor = page.getByRole("dialog", {
        name: "Изменить автоматизацию",
      });
      const discard = page.getByRole("dialog", {
        name: "Несохранённые изменения",
      });
      const reopen = page.getByRole("button", {
        name: "Изменить автоматизацию",
      });
      await expect(
        editor.getByRole("textbox", { name: "Название" }),
      ).toBeFocused();
      await page.keyboard.press("Escape");
      await expect(editor).toHaveCount(0);
      await expect(discard).toHaveCount(0);
      await reopen.click();

      await editor
        .getByRole("textbox", { name: "Название" })
        .fill("Локальный черновик");
      await editor
        .getByLabel("Задача", { exact: true })
        .fill("Введённая задача");
      const missedRuns = editor.getByRole("combobox", {
        name: "Пропущенные запуски",
      });
      await expect(missedRuns).toHaveValue("COALESCE");
      await missedRuns.selectOption({ label: "Восполнять по одному" });
      await expect(missedRuns).toHaveValue("CATCH_UP_ONE");
      await page.keyboard.press("Escape");
      await discard
        .getByRole("button", { name: "Продолжить редактирование" })
        .click();
      await expect(
        editor.getByRole("textbox", { name: "Название" }),
      ).toHaveValue("Локальный черновик");
      await expect(editor.getByLabel("Задача", { exact: true })).toHaveValue(
        "Введённая задача",
      );
      await expect(missedRuns).toHaveValue("CATCH_UP_ONE");

      await editor.getByRole("button", { name: "Отмена", exact: true }).click();
      await discard
        .getByRole("button", { name: "Закрыть без сохранения" })
        .click();
      await expect(editor).toHaveCount(0);
      await expect(page.locator("#submitted")).toHaveText("");
      await reopen.click();
      await expect(missedRuns).toHaveValue("COALESCE");

      await expect(page.getByLabel("Задача", { exact: true })).toHaveValue(
        "Сохранённая задача",
      );
      await page
        .getByLabel("Задача", { exact: true })
        .fill(`Новая задача ${targetType}`);
      const panel = page.locator(".automation-prompt-preview");
      const previewButton = panel.getByRole("button", {
        name: "Показать задачу для исполнителя",
        exact: true,
      });
      await previewButton.click();
      await expect(previewButton).toBeFocused();
      await expect(
        panel.getByText("Текущий пользователь", { exact: true }),
      ).toBeVisible();
      await expect(
        panel.getByText("current_viewer", { exact: true }),
      ).toBeHidden();
      await expect(
        panel
          .locator(".prompt-context-details")
          .getByText(`Новая задача ${targetType}`, { exact: true }),
      ).toBeVisible();
      await expect(
        panel
          .getByText("Будет назначена после сохранения", { exact: true })
          .first(),
      ).toBeVisible();
      expect(requests.at(-1)?.materialization?.task).toBe(
        `Новая задача ${targetType}`,
      );
      delayNext = true;
      await previewButton.click();
      await expect.poll(() => Boolean(releasePreview)).toBe(true);
      await page
        .getByLabel("Задача", { exact: true })
        .fill(`Изменённая задача ${targetType}`);
      releasePreview?.();
      await expect(
        panel.getByText("current_viewer", { exact: true }),
      ).toHaveCount(0);
      await page
        .getByLabel("Задача", { exact: true })
        .fill(`Новая задача ${targetType}`);
      await panel.getByRole("combobox").selectOption("CURRENT_REVISION");
      await expect(
        panel.getByText("current_viewer", { exact: true }),
      ).toHaveCount(0);
      await previewButton.click();
      await expect(
        panel.getByText("Пользователь сохранённой версии", { exact: true }),
      ).toBeVisible();
      const technicalPreview = panel.locator(".automation-preview-technical");
      await expect(
        technicalPreview.getByText("saved_author", { exact: true }),
      ).toBeHidden();
      await technicalPreview.locator("summary").click();
      await expect(
        technicalPreview.getByText("saved_author", { exact: true }),
      ).toBeVisible();
      await panel
        .getByRole("checkbox", {
          name: "Запросить полный текст с отдельной проверкой доступа",
        })
        .check();
      await previewButton.click();
      await expect(
        panel.getByText(`Служебный блок платформы ${targetType}`, {
          exact: true,
        }),
      ).toBeVisible();
      await expect(
        panel.getByText("Задача Автоматизации: Сохранённая задача", {
          exact: true,
        }),
      ).toBeVisible();
      await page
        .getByRole("button", { name: "Сохранить черновик", exact: true })
        .click();
      const submitted = JSON.parse(
        (await page.locator("#submitted").textContent()) ?? "{}",
      ) as { automationText: string; input: unknown };
      expect(submitted.automationText).toBe(`Новая задача ${targetType}`);
      expect(submitted.input).toEqual(saved.input);
      await expect(panel.getByRole("alert")).toHaveCount(0);
      await panel
        .getByText("Пользователь сохранённой версии", { exact: true })
        .scrollIntoViewIfNeeded();
      await page.screenshot({
        path: testInfo.outputPath(
          `automation-${targetType}-${String(width)}.png`,
        ),
        fullPage: true,
      });
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
    }
    expect(failures).toEqual([]);
  });
}
