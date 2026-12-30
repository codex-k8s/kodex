import { expect, test } from "@playwright/test";
import type {
  AccessRole,
  EffectiveAccessQuery,
  SimulateAccessInput,
} from "../src/shared/api/generated/openapi/types.gen";
import {
  forwardSyntheticStaticRequest,
  syntheticRuntimeConfig,
} from "./synthetic-runtime-route";

test("редактор роли сохраняет поиск и показывает выбранные полномочия", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  let writes = 0;
  await page.route("https://kodex.test/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (request.method() !== "GET") {
      writes++;
      await route.abort();
      return;
    }
    if (url.pathname === "/config/runtime-config.json") {
      await route.fulfill({ json: syntheticRuntimeConfig() });
      return;
    }
    if (url.pathname === "/e2e/fixtures/access-check.json") {
      await route.fulfill({
        json: {
          roleEditor: true,
          permissions: [
            { key: "project.view", allowedScopes: ["PROJECT"], risk: "READ" },
            { key: "agent.launch", allowedScopes: ["PROJECT"], risk: "WRITE" },
          ],
        },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });

  await page.goto("/e2e/fixtures/access-check.html");
  const editor = page.getByRole("dialog", {
    name: "Новая пользовательская роль",
  });
  const name = editor.getByRole("textbox", { name: "Название" });
  const search = editor.getByRole("searchbox", { name: "Найти полномочие" });
  const viewProject = editor.getByRole("checkbox", {
    name: /^Просматривать Проект/,
  });
  const launch = editor.getByRole("checkbox", {
    name: /^Запускать ИИ-сотрудников/,
  });
  const scope = editor.getByRole("checkbox", {
    name: /^Проект.*Все допустимые/,
  });
  await name.fill("Просмотр и запуск");
  await search.fill("Просматривать");
  await viewProject.check();
  await search.fill("Запускать");
  await launch.check();
  await scope.check();
  await search.fill("без подходящих полномочий");
  await expect(editor.getByRole("status")).toHaveText(
    "Подходящие полномочия не найдены",
  );

  const filter = editor.getByRole("button", { name: /^Выбранные/ });
  await expect(filter).toHaveText("Выбранные (2)");
  await filter.press("Enter");
  await expect(filter).toHaveAttribute("aria-pressed", "true");
  await expect(search).toHaveValue("");
  await expect(viewProject).toBeChecked();
  await expect(launch).toBeChecked();

  await search.fill("Запускать");
  await launch.press("Space");
  await expect(filter).toHaveText("Выбранные (1)");
  await expect(filter).toBeFocused();
  await filter.press("Enter");
  await expect(search).toHaveValue("без подходящих полномочий");
  await expect(name).toHaveValue("Просмотр и запуск");
  await expect(scope).toBeChecked();
  await expect(
    editor.getByRole("button", { name: "Создать роль v1" }),
  ).toBeEnabled();

  await filter.press("Enter");
  await expect(search).toHaveValue("Запускать");
  await editor.getByRole("button", { name: "Очистить поиск" }).click();
  await expect(viewProject).toBeChecked();
  await viewProject.press("Space");
  await expect(filter).toHaveText("Выбранные (0)");
  await expect(filter).toBeFocused();
  await expect(editor.getByRole("status")).toHaveText(
    "Полномочия пока не выбраны",
  );
  await expect(
    editor.getByRole("button", { name: "Создать роль v1" }),
  ).toBeDisabled();
  await filter.press("Escape");
  await expect(editor).toHaveCount(0);
  expect(writes).toBe(0);
});

test("effective access shows applicable permissions and the narrow creation control opens the role binding", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 900 });
  let queries = 0;
  const permissions = [
    { key: "project.view", resourceKinds: ["PROJECT"], risk: "READ" },
    { key: "project.manage", resourceKinds: ["PROJECT"], risk: "ADMIN" },
    { key: "agent.launch", resourceKinds: ["AGENT"], risk: "WRITE" },
  ];
  await page.route("https://kodex.test/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (url.pathname === "/config/runtime-config.json") {
      await route.fulfill({ json: syntheticRuntimeConfig() });
      return;
    }
    if (url.pathname === "/e2e/fixtures/access-check.json") {
      const actor = url.searchParams.get("actor") ?? "owner";
      const foreign = url.searchParams.has("foreign");
      await route.fulfill({
        json: {
          subject: {
            ref: actor,
            kind: "USER",
            displayName: actor,
            active: true,
            oidcGroupRefs: [],
          },
          project: {
            ref: foreign ? "prj_foreign" : "prj_owned",
            name: foreign ? "Чужой проект" : "Свой проект",
            purpose: "",
          },
          permissions,
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/administration/access/subjects") {
      await route.fulfill({
        json: {
          items: [
            {
              ref: "owner",
              kind: "USER",
              displayName: "owner",
              active: true,
              oidcGroupRefs: [],
            },
            ...[
              "usr_fixture_same_name_first",
              "usr_fixture_same_name_second",
            ].map((ref) => ({
              ref,
              kind: "USER",
              displayName: "Одноимённый участник",
              active: true,
              oidcGroupRefs: [],
            })),
          ],
        },
      });
      return;
    }
    if (url.pathname === "/fixture/effective") {
      queries++;
      const input = request.postDataJSON() as EffectiveAccessQuery;
      expect(input.permissionKeys).toEqual(["project.view", "project.manage"]);
      expect(input.target.kind).toBe("PROJECT");
      const own = input.target.projectRef === "prj_owned";
      await route.fulfill({
        json: {
          subject: {
            ref: input.subjectRef,
            kind: "USER",
            displayName: input.subjectRef,
            active: true,
            oidcGroupRefs: [],
          },
          evaluatedAt: "2026-12-01T10:00:00Z",
          items: input.permissionKeys.map((permissionKey) => {
            const allowed =
              own &&
              (input.subjectRef === "owner" ||
                (input.subjectRef === "viewer" &&
                  permissionKey === "project.view"));
            return {
              permissionKey,
              target: input.target,
              decision: allowed ? "ALLOWED" : "DENIED",
              explanation: [
                {
                  sourceKind: "USER",
                  code: allowed ? "DIRECT_BINDING" : "NO_ALLOW_BINDING",
                },
              ],
            };
          }),
        },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  for (const [params, allowed] of [
    ["actor=owner", 2],
    ["actor=viewer", 1],
    ["actor=revoked", 0],
    ["actor=viewer&foreign", 0],
  ] as const) {
    await page.goto(`/e2e/fixtures/access-check.html?${params}`);
    if (params === "actor=owner") {
      const subject = page.getByRole("button", {
        name: "Субъект",
        exact: true,
      });
      const prompt = "Выберите пользователя, группу или сервис";
      await subject.focus();
      await subject.press("Enter");
      const search = page.getByRole("combobox", { name: prompt });
      await expect(search).toHaveAttribute("placeholder", prompt);
      await expect(search).toBeFocused();
      await search.press("Escape");
      await expect(subject).toBeFocused();
    }
    await page.getByRole("button", { name: "Проверить все действия" }).click();
    await expect(page.locator(".effective-matrix__summary")).toContainText(
      `Разрешено: ${String(allowed)} · запрещено: ${String(2 - allowed)}`,
    );
    await expect(page.locator(".effective-matrix__option")).toHaveCount(2);
  }
  const create = page.getByRole("button", { name: "Создать", exact: true });
  await expect(create).toHaveCSS("white-space", "nowrap");
  await create.click();
  const binding = page.getByRole("dialog", { name: "Новая привязка роли" });
  await expect(binding).toBeVisible();
  await binding.getByRole("button", { name: "Субъект", exact: true }).click();
  const first = page.getByRole("option", {
    name: "Одноимённый участник usr_fixture_same_name_first",
  });
  const second = page.getByRole("option", {
    name: "Одноимённый участник usr_fixture_same_name_second",
  });
  await expect(first).toBeVisible();
  await expect(second).toBeVisible();
  await second.click();
  await expect(binding.locator(".binding-subject-identifier code")).toHaveText(
    "usr_fixture_same_name_second",
  );
  expect(queries).toBe(4);
  await page.unrouteAll({ behavior: "wait" });
});

test("симуляция сохранённой роли сравнивает действующие права выбранной области", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const timestamp = "2026-12-01T10:00:00Z";
  const subject = {
    ref: "subject_member",
    kind: "USER",
    displayName: "Сотрудник",
    active: true,
    oidcGroupRefs: [],
  };
  const role: AccessRole = {
    ref: "role_member",
    version: 1,
    kind: "CUSTOM",
    state: "ACTIVE",
    currentVersion: {
      ref: "role_member_v1",
      roleRef: "role_member",
      revision: 1,
      name: "Участник",
      description: "",
      permissionKeys: ["project.view", "artifact.manage", "run.cancel.any"],
      allowedScopes: ["PROJECT"],
      changeComment: "",
      createdAt: timestamp,
      createdBy: { ref: "user_owner", displayName: "Владелец" },
    },
    bindingCount: 0,
    updatedAt: timestamp,
  };
  await page.route("https://kodex.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/config/runtime-config.json") {
      await route.fulfill({ json: syntheticRuntimeConfig() });
      return;
    }
    if (url.pathname === "/e2e/fixtures/access-check.json") {
      await route.fulfill({
        json: {
          subject,
          project: { ref: "prj_owned", name: "Тестовый проект", purpose: "" },
          permissions: [
            {
              key: "project.view",
              allowedScopes: ["PROJECT"],
              resourceKinds: ["PROJECT"],
              risk: "READ",
            },
          ],
        },
      });
      return;
    }
    if (url.pathname === "/api/v1/administration/access/roles") {
      await route.fulfill({ json: { items: [role] } });
      return;
    }
    if (url.pathname === "/fixture/simulate") {
      const input = route.request().postDataJSON() as SimulateAccessInput;
      expect(input.role).toEqual({
        permissionKeys: ["project.view"],
        allowedScopes: ["PROJECT"],
      });
      expect(input.binding.scope).toEqual({
        kind: "PROJECT",
        projectRef: "prj_owned",
      });
      const common = {
        permissionKey: input.permissionKey,
        target: input.target,
        explanation: [],
      };
      await route.fulfill({
        json: {
          subject,
          current: { ...common, decision: "DENIED" },
          simulated: { ...common, decision: "ALLOWED" },
          evaluatedAt: timestamp,
        },
      });
      return;
    }
    await forwardSyntheticStaticRequest(route);
  });
  await page.goto("/e2e/fixtures/access-check.html");
  await page.getByRole("button", { name: "Симулировать" }).click();
  await page
    .getByRole("combobox", { name: "Действие" })
    .selectOption("project.view");
  await page.getByRole("button", { name: "Предлагаемая роль" }).click();
  await page.getByRole("option", { name: /^Участник v1/ }).click();
  await expect(
    page.getByText(
      "В сравнении учитываются действующие полномочия роли для выбранной области.",
    ),
  ).toBeVisible();
  await page.getByRole("button", { name: "Сравнить без сохранения" }).click();
  await expect(page.getByText("Разрешено", { exact: true })).toBeVisible();
  await expect(page.getByText("Запрещено", { exact: true })).toBeVisible();
  await page.unrouteAll({ behavior: "wait" });
});

for (const owner of [false, true]) {
  test(
    owner
      ? "владелец может делегировать решения о маршрутах"
      : "назначить роль для решений о маршрутах без прав владельца нельзя",
    async ({ page }) => {
      const subject = {
        ref: "member",
        kind: "USER",
        displayName: "Проверяющий",
        active: true,
        oidcGroupRefs: [],
      };
      const permission = "provider.route.approve";
      await page.route("https://kodex.test/**", async (route) => {
        const url = new URL(route.request().url());
        if (url.pathname === "/config/runtime-config.json")
          return route.fulfill({ json: syntheticRuntimeConfig() });
        if (url.pathname === "/e2e/fixtures/access-check.json")
          return route.fulfill({
            json: {
              owner,
              subject,
              permissions: [
                {
                  key: permission,
                  risk: "APPROVE",
                  resourceKinds: ["ORGANIZATION"],
                  allowedScopes: ["ORGANIZATION"],
                },
              ],
              binding: {
                subject,
                conditions: { requireOwner: false },
                scope: { kind: "ORGANIZATION" },
                roleVersion: {
                  ref: "role_version",
                  roleRef: "role",
                  name: "Решения",
                  revision: 1,
                  permissionKeys: [permission],
                  allowedScopes: ["ORGANIZATION"],
                },
              },
            },
          });
        return forwardSyntheticStaticRequest(route);
      });
      const path = "/e2e/fixtures/access-check.html";
      const dialog = page.getByRole("dialog");
      const save = dialog.getByRole("button", { name: /Сохранить/ });
      await page.goto(path);
      const warning = dialog.getByText(/Только владелец может назначить роль/);
      if (owner) {
        await expect(save).toBeEnabled();
        await expect(warning).toHaveCount(0);
      } else {
        await expect(warning).toBeVisible();
        await expect(save).toBeDisabled();
      }
      await page.unrouteAll({ behavior: "wait" });
    },
  );
}

test("проектная привязка показывает подходящие роли сразу и продолжает список по курсору", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 900 });
  const subject = {
    ref: "member",
    kind: "USER",
    displayName: "Участник",
    active: true,
    oidcGroupRefs: [],
  };
  const project = { ref: "prj_owned", name: "Выбранный проект", purpose: "" };
  const row = (
    name: string,
    ref: string,
    permission: string,
    scope: string,
  ) => ({
    ref,
    kind: ref === "system-project" ? "SYSTEM" : "CUSTOM",
    state: "ACTIVE",
    currentVersion: {
      ref: ref + "_version",
      roleRef: ref,
      name,
      revision: 1,
      permissionKeys: [permission],
      allowedScopes: [scope],
      createdAt: "2026-12-01T10:00:00Z",
    },
  });
  const first = [
    ...Array.from({ length: 6 }, (_, index) =>
      row(
        "Участник",
        "org" + String(index),
        "organization.view",
        "ORGANIZATION",
      ),
    ),
    row("Наблюдатель приёмки", "custom", "project.view", "PROJECT"),
    row("Участник проекта", "system-project", "project.view", "PROJECT"),
    row("Старая роль", "stale", "artifact.manage", "PROJECT"),
    row("Несовместимая роль", "wrong", "organization.view", "PROJECT"),
  ];
  const writes: unknown[] = [];
  const cursors: string[] = [];
  await page.route("https://kodex.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/config/runtime-config.json")
      return route.fulfill({ json: syntheticRuntimeConfig() });
    if (url.pathname === "/e2e/fixtures/access-check.json")
      return route.fulfill({
        json: {
          subject,
          project,
          initialSubject: subject,
          defaultProjectRef: project.ref,
          permissions: [
            {
              key: "project.view",
              allowedScopes: ["PROJECT"],
              resourceKinds: ["PROJECT"],
            },
            {
              key: "organization.view",
              allowedScopes: ["ORGANIZATION"],
              resourceKinds: ["ORGANIZATION"],
            },
          ],
        },
      });
    if (url.pathname === "/api/v1/administration/access/roles") {
      expect(url.searchParams.get("query")).toBeNull();
      expect(Number(url.searchParams.get("pageSize"))).toBeGreaterThanOrEqual(
        20,
      );
      const cursor = url.searchParams.get("pageToken") ?? "";
      cursors.push(cursor);
      return route.fulfill({
        json: cursor
          ? {
              items: [
                row("Следующая страница", "next", "project.view", "PROJECT"),
              ],
            }
          : { items: first, nextPageToken: "tail" },
      });
    }
    if (url.pathname === "/fixture/binding") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ json: {} });
    }
    return forwardSyntheticStaticRequest(route);
  });
  await page.goto("/e2e/fixtures/access-check.html");
  await page.getByRole("button", { name: "Создать", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Новая привязка роли" });
  const picker = dialog.getByRole("button", {
    name: "Версия роли",
    exact: true,
  });
  const submit = dialog.getByRole("button", { name: "Создать привязку" });
  await picker.click();
  const options = page.getByRole("listbox").getByRole("option");
  await expect(options.first()).toContainText("Наблюдатель приёмки");
  await expect(
    page.getByRole("option", { name: /^Участник v/ }).first(),
  ).toBeDisabled();
  await options.last().scrollIntoViewIfNeeded();
  await expect(
    page.getByRole("option", { name: /Следующая страница/ }),
  ).toBeVisible();
  expect(cursors).toEqual(["", "tail"]);
  for (const name of ["Старая роль", "Несовместимая роль"]) {
    await page.getByRole("option", { name: new RegExp(name) }).click();
    await expect(submit).toBeDisabled();
    await picker.click();
  }
  await page.getByRole("option", { name: /Участник проекта/ }).click();
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect
    .poll(() => writes)
    .toEqual([
      {
        subjectKind: "USER",
        subjectRef: subject.ref,
        roleVersionRef: "system-project_version",
        scope: { kind: "PROJECT", projectRef: project.ref },
        conditions: { requireOwner: false },
      },
    ]);
  await page.unrouteAll({ behavior: "wait" });
});
