import { isRecord } from "../src/shared/lib/exact-object";
import { expect, test, type Page } from "@playwright/test";
import type {
  PersonalIntegrationConnection,
  PersonalIntegrationCredential,
} from "../src/shared/api/generated/openapi/types.gen";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import { handleSyntheticRuntimeRequest } from "./synthetic-runtime-route";

const connection: PersonalIntegrationConnection = {
  connectionRef: "int_fixture01",
  connectionVersion: 7,
  name: "GitLab для проверки",
  definitionKey: "gitlab",
  policy: "INITIATOR_REQUIRED",
  available: true,
  credentialDelivery: { kind: "TOKEN" },
  enabled: true,
};
const credential: PersonalIntegrationCredential = {
  connectionRef: connection.connectionRef,
  connectionVersion: 7,
  bindingRef: "ipc_fixture01",
  version: 1,
  policy: "INITIATOR_REQUIRED",
  state: "NOT_CONFIGURED",
  credentialDelivery: { kind: "TOKEN" },
  bindingGeneration: 1,
  credentialConfigured: false,
  verifiedCapabilityKeys: [],
  deniedCapabilityKeys: [],
};

async function setup(
  page: Page,
  initial: PersonalIntegrationConnection = connection,
  failSave = false,
  empty = false,
  focused = false,
) {
  const failures: string[] = [];
  let current = structuredClone(initial);
  function readCredential(): PersonalIntegrationCredential {
    const value = current.credential;
    if (!value) throw new Error("Synthetic credential is absent");
    return value;
  }
  let writes = 0;
  let reads = 0;
  const saved: string[] = [];
  page.on("pageerror", () => failures.push("pageerror"));
  await installSyntheticCsrf(page.context(), "p");
  await page.route("**/*", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
    if (url.pathname.startsWith("/api/")) {
      if (
        url.pathname === "/api/v1/me/integration-connections" &&
        request.method() === "GET"
      ) {
        // Последняя страница намеренно использует wire-форму без optional курсора.
        await route.fulfill({ json: { items: empty ? [] : [current] } });
        return;
      }
      if (
        !url.pathname.startsWith(
          `/api/v1/me/integration-connections/${connection.connectionRef}/credential`,
        )
      ) {
        failures.push("unexpected API");
        await route.abort();
        return;
      }
      if (request.method() === "GET" && url.pathname.endsWith("/credential")) {
        reads++;
        await route.fulfill({ json: readCredential() });
        return;
      }
      const body: unknown = request.postDataJSON();
      if (!isRecord(body)) throw new Error("Synthetic request body is invalid");
      writes++;
      expect(request.headers()["x-csrf-token"]).toBe("p".repeat(43));
      expect(request.headers()["idempotency-key"]).toBeTruthy();
      expect(body).not.toHaveProperty("subjectId");
      expect(body).not.toHaveProperty("secretRef");
      if (request.method() === "POST" && url.pathname.endsWith("/credential")) {
        expect(body).toEqual({ expectedConnectionVersion: 7 });
        current = { ...current, credential: structuredClone(credential) };
        await route.fulfill({ status: 201, json: current.credential });
        return;
      }
      expect(request.headers()["if-match"]).toBe(
        `"${String(readCredential().version)}"`,
      );
      if (request.method() === "PUT") {
        if (typeof body.value !== "string")
          throw new Error("Synthetic key is absent");
        saved.push(body.value);
        expect(body.expectedConnectionVersion).toBe(7);
        expect(Object.keys(body).sort()).toEqual([
          "expectedConnectionVersion",
          "value",
        ]);
        if (failSave) {
          await route.abort("failed");
          return;
        }
        current = {
          ...current,
          credential: {
            ...readCredential(),
            version: readCredential().version + 1,
            state: "CHECK_REQUIRED",
            credentialConfigured: true,
            verifiedCapabilityKeys: [],
            deniedCapabilityKeys: [],
          },
        };
      } else if (url.pathname.endsWith("/test")) {
        expect(body).toEqual({ expectedConnectionVersion: 7 });
        current = {
          ...current,
          credential: {
            ...readCredential(),
            version: readCredential().version + 1,
            state: "CHECKING",
          },
        };
      } else if (url.pathname.endsWith("/revoke")) {
        expect(body).toEqual({});
        current = {
          ...current,
          credential: {
            ...readCredential(),
            version: readCredential().version + 1,
            state: "REVOKED",
            credentialConfigured: false,
            verifiedCapabilityKeys: [],
            deniedCapabilityKeys: [],
          },
        };
      } else {
        failures.push("unexpected operation");
        await route.abort();
        return;
      }
      await route.fulfill({ json: current.credential });
      return;
    }
    await route.fulfill({
      response: await route.fetch({
        url: `http://127.0.0.1:43122${url.pathname}${url.search}`,
      }),
    });
  });
  await page.goto(
    "/e2e/fixtures/personal-connections.html" +
      (focused ? "?focus=" + initial.connectionRef : ""),
  );
  if (!empty) {
    await expect(
      page.getByRole("heading", { name: initial.name }),
    ).toBeVisible();
  }
  return {
    failures,
    get reads() {
      return reads;
    },
    get writes() {
      return writes;
    },
    get saved() {
      return saved;
    },
    unavailable() {
      current = {
        ...current,
        credential: {
          ...readCredential(),
          version: readCredential().version + 1,
          state: "CHECK_REQUIRED",
        },
      };
    },
    expire() {
      current = {
        ...current,
        credential: { ...readCredential(), state: "EXPIRED" },
      };
    },
    ready(expiresAt?: string) {
      current = {
        ...current,
        credential: {
          ...readCredential(),
          version: readCredential().version + 1,
          state: "READY",
          verifiedCapabilityKeys:
            current.definitionKey === "ssh-managed"
              ? ["ssh.target.inspect"]
              : ["gitlab.identity.read"],
          ...(expiresAt ? { expiresAt } : {}),
        },
      };
    },
  };
}

for (const definitionKey of ["ssh-managed", "ssh-execute"]) {
  test(`противоречивые TOKEN metadata SSH не открывают generic сохранение: ${definitionKey}`, async ({
    page,
  }) => {
    await page.setViewportSize({
      width: definitionKey === "ssh-managed" ? 1440 : 390,
      height: 900,
    });
    const fixture = await setup(page, {
      ...connection,
      name: "SSH для проверки",
      definitionKey,
    });
    await expect(
      page.getByRole("button", { name: "Добавить ключ", exact: true }),
    ).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: "Передать ключ", exact: true }),
    ).toHaveCount(0);
    expect(fixture.saved).toEqual([]);
    expect(fixture.writes).toBe(0);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
    expect(fixture.failures).toEqual([]);
  });
}

for (const width of [1440, 390]) {
  test(`пустой каталог без курсора показывает empty state, ${String(width)}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    const fixture = await setup(page, connection, false, true);
    await expect(
      page.getByText("Доступных подключений пока нет.", { exact: true }),
    ).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(fixture.writes).toBe(0);
    expect(fixture.failures).toEqual([]);
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth,
      ),
    ).toBe(true);
  });
}

test("права Jira проверяются в контексте выбранной записи", async ({
  page,
}) => {
  const fixture = await setup(page, {
    ...connection,
    definitionKey: "jira-server-dc",
    credential: {
      ...credential,
      credentialConfigured: true,
      state: "READY",
      verifiedCapabilityKeys: ["jira.project.read", "jira.identity.read"],
    },
  });
  await expect(
    page.getByText("Чтение выбранного файла, задачи или страницы", {
      exact: false,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("Перед созданием задачи проверяются права", {
      exact: false,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("jira.project.read", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("jira.issue.create", { exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByText("Обновление страницы проверяет личные права", {
      exact: false,
    }),
  ).toHaveCount(0);
  expect(fixture.writes).toBe(0);
  expect(fixture.failures).toEqual([]);
});

test("права на страницу проверяются отдельно от подтверждённого чтения", async ({
  page,
}) => {
  const fixture = await setup(page, {
    ...connection,
    definitionKey: "confluence-server-dc",
    credential: {
      ...credential,
      credentialConfigured: true,
      state: "READY",
      verifiedCapabilityKeys: [
        "confluence.space.read",
        "confluence.identity.read",
      ],
    },
  });
  await expect(
    page.getByText("Чтение выбранного файла, задачи или страницы", {
      exact: false,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("Обновление страницы проверяет личные права", {
      exact: false,
    }),
  ).toBeVisible();
  await expect(
    page.getByText("confluence.space.read", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText("confluence.page.update", { exact: true }),
  ).toHaveCount(0);
  expect(fixture.writes).toBe(0);
  expect(fixture.failures).toEqual([]);
});

test("личный ключ: добавить, проверить, readback, заменить и отозвать", async ({
  page,
}, testInfo) => {
  const fixture = await setup(page);
  await expect(
    page.getByText(
      "Согласование зависит от разрешения на конкретное действие",
      {
        exact: false,
      },
    ),
  ).toBeVisible();
  await expect(
    page.getByText(
      /read_api и read_repository.*read_api и write_repository.*MR нужен api/,
    ),
  ).toBeVisible();
  await expect(
    page.getByText("Чтение выбранного файла, задачи или страницы", {
      exact: false,
    }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "Добавить ключ", exact: true })
    .click();
  await page
    .getByLabel("Личный ключ API", { exact: true })
    .fill("synthetic-private-key-one");
  await page
    .getByRole("button", { name: "Сохранить ключ", exact: true })
    .click();
  await expect(page.getByRole("status")).toHaveText(
    "Ключ сохранён. Выполните проверку доступа.",
  );
  await expect(page.getByLabel("Личный ключ API", { exact: true })).toHaveCount(
    0,
  );
  expect(await page.locator("body").innerText()).not.toContain(
    "synthetic-private-key-one",
  );
  await page
    .getByRole("button", { name: "Проверить доступ", exact: true })
    .click();
  await expect(
    page.getByText("Проверка выполняется; обновите сведения для результата", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Проверить доступ", exact: true }),
  ).toHaveCount(0);
  fixture.ready();
  await page.getByRole("button", { name: "Обновить", exact: true }).click();
  await expect(
    page.getByText("gitlab.identity.read", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByText(/Остальные права остаются непроверенными/),
  ).toBeVisible();
  await page.screenshot({
    path: testInfo.outputPath("personal-connections-ready.png"),
    fullPage: true,
  });
  await page
    .getByRole("button", { name: "Заменить ключ", exact: true })
    .click();
  await expect(page.getByLabel("Личный ключ API", { exact: true })).toHaveValue(
    "",
  );
  await page
    .getByLabel("Личный ключ API", { exact: true })
    .fill("synthetic-private-key-two");
  await page
    .getByRole("button", { name: "Сохранить ключ", exact: true })
    .click();
  await expect(page.getByRole("status")).toHaveText(
    "Ключ сохранён. Выполните проверку доступа.",
  );
  await page
    .getByRole("button", { name: "Отозвать мой ключ", exact: true })
    .click();
  await expect(
    page.getByText("Ключ отозван для новых вызовов", { exact: true }),
  ).toBeVisible();
  expect(fixture.writes).toBe(5);
  expect(fixture.saved).toEqual([
    "synthetic-private-key-one",
    "synthetic-private-key-two",
  ]);
  expect(fixture.failures).toEqual([]);
});

test("ошибка сохранения очищает поле и блокирует новый write до readback", async ({
  page,
}) => {
  const fixture = await setup(
    page,
    {
      ...connection,
      credential: {
        ...credential,
        credentialConfigured: true,
        state: "CHECK_REQUIRED",
      },
    },
    true,
  );
  await page
    .getByRole("button", { name: "Заменить ключ", exact: true })
    .click();
  await page
    .getByLabel("Личный ключ API", { exact: true })
    .fill("synthetic-lost-key");
  await page
    .getByRole("button", { name: "Сохранить ключ", exact: true })
    .click();
  await expect(
    page.getByText(/Результат операции не подтверждён/),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Проверить доступ", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByRole("button", { name: "Заменить ключ", exact: true }),
  ).toBeDisabled();
  await expect(page.getByLabel("Личный ключ API", { exact: true })).toHaveCount(
    0,
  );
  expect(fixture.writes).toBe(1);
  await page.getByRole("button", { name: "Обновить", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Заменить ключ", exact: true }),
  ).toBeEnabled();
  expect(fixture.writes).toBe(1);
  expect(fixture.failures).toEqual([]);
});

test("сохранённый личный ключ можно отозвать после отключения adapter и смены policy", async ({
  page,
}) => {
  const fixture = await setup(page, {
    ...connection,
    available: false,
    policy: "PROJECT_SHARED",
    credential: {
      ...credential,
      policy: "PROJECT_SHARED",
      credentialConfigured: true,
      state: "READY",
      verifiedCapabilityKeys: ["gitlab.identity.read"],
    },
  });
  await expect(
    page.getByRole("button", { name: "Заменить ключ", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "Проверить доступ", exact: true }),
  ).toHaveCount(0);
  await page
    .getByRole("button", { name: "Отозвать мой ключ", exact: true })
    .click();
  await expect(
    page.getByText("Ключ отозван для новых вызовов", { exact: true }),
  ).toBeVisible();
  expect(fixture.writes).toBe(1);
  expect(fixture.failures).toEqual([]);
});

test("неизвестный вид реквизитов требует обновления и не открывает token setup", async ({
  page,
}) => {
  const initial = structuredClone(connection);
  delete initial.credentialDelivery;
  const fixture = await setup(page, initial);
  await expect(
    page.getByText(
      "Тип личных реквизитов не подтверждён. Обновите данные перед настройкой или проверкой подключения.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Добавить ключ", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByLabel("Личный ключ API", { exact: true })).toHaveCount(
    0,
  );
  await page.getByRole("button", { name: "Обновить", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Добавить ключ", exact: true }),
  ).toHaveCount(0);
  expect(fixture.writes).toBe(0);
  expect(fixture.failures).toEqual([]);
});

test("broker identity не раскрывает редактор обычного token", async ({
  page,
}) => {
  const fixture = await setup(page, {
    ...connection,
    definitionKey: "kubernetes-managed",
    credentialDelivery: {
      kind: "BROKER_IDENTITY",
      brokerPurpose: "KUBERNETES_TARGET",
    },
  });
  await expect(
    page.getByText(
      "Для этих реквизитов используется отдельная защищённая настройка подключения.",
      { exact: true },
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Добавить ключ", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByLabel("Личный ключ API", { exact: true })).toHaveCount(
    0,
  );
  expect(fixture.writes).toBe(0);
  expect(fixture.failures).toEqual([]);
});

test("личные настройки получают итог без повтора проверки или перезагрузки списка", async ({
  page,
}) => {
  const fixture = await setup(
    page,
    {
      ...connection,
      credential: {
        ...credential,
        credentialConfigured: true,
        state: "CHECK_REQUIRED",
      },
    },
    false,
    false,
    true,
  );
  await page
    .getByRole("button", { name: "Проверить доступ", exact: true })
    .click();
  await expect(
    page.getByText("Проверка выполняется; обновите сведения для результата", {
      exact: true,
    }),
  ).toBeVisible();
  fixture.ready();
  await expect(
    page.getByText("gitlab.identity.read", { exact: true }),
  ).toBeVisible();
  expect(fixture.reads).toBeGreaterThan(0);
  expect(fixture.writes).toBe(1);
  expect(fixture.failures).toEqual([]);
});

test("долгая проверка замедляет опрос, получает результат и останавливается", async ({
  page,
}) => {
  await page.clock.install({ time: new Date("2026-12-30T08:00:00Z") });
  const fixture = await setup(
    page,
    {
      ...connection,
      credential: {
        ...credential,
        credentialConfigured: true,
        state: "CHECK_REQUIRED",
      },
    },
    false,
    false,
    true,
  );
  await page.clock.pauseAt(new Date("2026-12-30T08:01:00Z"));
  await page
    .getByRole("button", { name: "Проверить доступ", exact: true })
    .click();
  const refresh = page
    .locator("article")
    .getByRole("button", { name: "Обновить", exact: true });
  await expect(refresh).toBeEnabled();
  for (let i = 1; i <= 10; i++) {
    const response = page.waitForResponse(
      (r) => r.url().endsWith("/credential") && r.request().method() === "GET",
    );
    await page.clock.fastForward(1000);
    await response;
    await expect(refresh).toBeEnabled();
    expect(fixture.reads).toBe(i);
  }
  await page.clock.fastForward(4999);
  expect(fixture.reads).toBe(10);
  fixture.ready();
  await page.clock.fastForward(1);
  await expect(
    page.getByText("gitlab.identity.read", { exact: true }),
  ).toBeVisible();
  await page.clock.fastForward(120000);
  expect(fixture.reads).toBe(11);
  expect(fixture.writes).toBe(1);
  expect(fixture.failures).toEqual([]);
});

test.describe("Срок проверки SSH", () => {
  test.use({ timezoneId: "Europe/Saratov" });
  for (const focused of [true, false]) {
    test(`SSH без подтверждения доступа: ${focused ? "автообновление" : "кнопка обновления"} и явный повтор`, async ({
      page,
    }) => {
      await page.clock.install({ time: new Date("2030-01-01T23:43:37Z") });
      await page.setViewportSize({ width: focused ? 390 : 1440, height: 860 });
      const delivery = {
        kind: "BROKER_IDENTITY",
        brokerPurpose: "SSH_TARGET",
      } as const;
      const fixture = await setup(
        page,
        {
          ...connection,
          definitionKey: "ssh-managed",
          name: "Передача документов",
          credentialDelivery: delivery,
          credential: {
            ...credential,
            credentialConfigured: true,
            credentialDelivery: delivery,
            brokerIdentity: { ref: "bir_fixture01", revision: 1 },
            state: "CHECK_REQUIRED",
          },
        },
        false,
        false,
        focused,
      );
      const verify = page.getByRole("button", {
        name: "Проверить доступ",
        exact: true,
      });
      const refresh = page.getByRole("button", {
        name: "Обновить",
        exact: true,
      });
      const message = page
        .getByRole("alert")
        .filter({ hasText: "Проверка завершилась без подтверждения доступа" });
      await expect(message).toHaveCount(0);
      await verify.click();
      await expect(verify).toHaveCount(0);
      fixture.unavailable();
      if (!focused) await refresh.click();
      await expect(message).toBeVisible();
      await expect(page.getByText(/Проверка поставлена в очередь/)).toHaveCount(
        0,
      );
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth,
        ),
      ).toBe(true);
      expect(fixture.writes).toBe(1);
      await verify.click();
      await expect(message).toHaveCount(0);
      await expect(verify).toHaveCount(0);
      fixture.ready("2030-01-01T23:48:37.019621Z");
      if (!focused) await refresh.click();
      await expect(
        page.getByText("Проверка ключа пройдена", { exact: true }),
      ).toBeVisible();
      await expect(
        page.getByText(
          /Подтверждение доступа по SSH действует до .*02\.01\.2030.*03:48:37/,
        ),
      ).toBeVisible();
      await expect(
        page.getByText("ssh.target.inspect", { exact: true }),
      ).toBeVisible();
      const reads = fixture.reads;
      await page.clock.fastForward(301000);
      await expect(
        page.getByText("Нужна проверка доступа", { exact: true }).last(),
      ).toBeVisible();
      await expect(
        page.getByText("ssh.target.inspect", { exact: true }),
      ).toHaveCount(0);
      await expect(verify).toBeEnabled();
      expect(fixture.reads).toBe(reads);
      expect(fixture.writes).toBe(2);
      fixture.expire();
      await page.reload();
      await expect(page.getByText("Срок действия ключа истёк")).toHaveCount(0);
      await expect(
        page.getByText("Нужна проверка доступа", { exact: true }).last(),
      ).toBeVisible();
      await verify.click();
      await expect(verify).toHaveCount(0);
      expect(fixture.writes).toBe(3);
      expect(fixture.failures).toEqual([]);
    });
  }
});
