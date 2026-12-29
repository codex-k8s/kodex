import { expect, type Page } from "@playwright/test";
import type { SyntheticSnapshotInstaller } from "./runs-catalog";
import type {
  IntegrationConnection,
  InteractionIdentity,
  InteractionIdentityBindInput,
} from "../../src/shared/api/generated/openapi/types.gen";
export async function checkInteractionIdentities(
  page: Page,
  installSnapshot?: SyntheticSnapshotInstaller,
): Promise<void> {
  const connection: IntegrationConnection = {
    ref: "connection_identity_synthetic",
    version: 17,
    definitionKey: "mattermost",
    name: "Mattermost synthetic",
    state: "CONNECTED",
    credentialPolicy: "PROJECT_SHARED",
    credentialsConfigured: true,
    credentialsHint: "",
    capabilities: [],
    grants: [],
    nextActions: [],
    definitionVersion: "1",
    definitionDigest: "a".repeat(64),
    publicConfiguration: {},
  };
  const mattermostID = "yyi3qwjwr3g8teesika5ost7ea";
  const digest =
    "dc7399c40366bdd252e9999e91270b2fda0339a5035c37fa016f679c9eb8a4ae";
  let identity: InteractionIdentity | undefined;
  let creates = 0;
  let revokes = 0;
  const queries: string[] = [];
  await page.route("**/api/v1/integration-connections**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/v1/integration-connections") {
      expect(route.request().method()).toBe("GET");
      const query = new URL(route.request().url()).searchParams;
      const search = query.get("query") ?? "";
      queries.push(search);
      const more = query.get("pageToken") === "connections_next";
      await route.fulfill({
        json: {
          items: search
            ? []
            : [
                more
                  ? {
                      ...connection,
                      ref: "connection_second",
                      name: "Mattermost second",
                    }
                  : connection,
              ],
          nextActions: [],
          nextPageToken: !search && !more ? "connections_next" : "",
        },
      });
      return;
    }
    if (path === `/api/v1/integration-connections/${connection.ref}`) {
      await route.fulfill({ json: connection });
      return;
    }
    const base = `/api/v1/integration-connections/${connection.ref}/interaction-identities`;
    if (path === base && route.request().method() === "GET") {
      await route.fulfill({
        json: { items: identity ? [identity] : [], nextPageToken: "" },
      });
      return;
    }
    if (path === base && route.request().method() === "POST") {
      creates += 1;
      expect(route.request().headers()["if-match"]).toBe('"17"');
      expect(route.request().headers()["idempotency-key"]).toBeTruthy();
      const input = route
        .request()
        .postDataJSON() as InteractionIdentityBindInput;
      expect(input).toEqual({
        externalTeamRef: "team_synthetic",
        externalChannelRef: "channel_synthetic",
        externalUserDigest: digest,
        subjectRef: "user_synthetic",
      });
      identity = {
        ...input,
        ref: "identity_synthetic",
        version: 1,
        connectionRef: connection.ref,
        connectionVersion: connection.version,
        state: "ACTIVE",
      };
      await route.fulfill({ status: 201, json: identity });
      return;
    }
    await route.fallback();
  });
  await page.route(
    "**/api/v1/interaction-identities/identity_synthetic",
    async (route) => {
      if (route.request().method() === "DELETE" && identity) {
        revokes += 1;
        expect(route.request().headers()["if-match"]).toBe('"1"');
        identity = { ...identity, version: 2, state: "REVOKED" };
        await route.fulfill({ json: identity });
        return;
      }
      await route.fallback();
    },
  );
  await page.route("**/api/v1/administration/access/subjects*", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            ref: "user_synthetic",
            kind: "USER",
            active: true,
            displayName: "Synthetic user",
          },
        ],
        nextPageToken: "",
      },
    }),
  );
  installSnapshot?.("INTEGRATION_CONNECTION", () => ({
    connections: {
      connections: [structuredClone(connection)],
      nextActions: [],
      page: { nextPageToken: "connections_next" },
    },
  }));
  await page.goto("/integrations");
  await page
    .locator(".connection-row")
    .filter({ has: page.getByText(connection.name, { exact: true }) })
    .getByRole("button", { name: "Сведения о подключении", exact: true })
    .click();
  const details = page.getByRole("dialog", {
    name: connection.name,
    exact: true,
  });
  await details
    .getByRole("button", { name: "Привязать пользователя", exact: true })
    .click();
  const form = page.getByRole("dialog", {
    name: "Привязать пользователя",
    exact: true,
  });
  await form
    .getByLabel("ID команды Mattermost", { exact: true })
    .fill("team_synthetic");
  await form
    .getByLabel("ID канала Mattermost", { exact: true })
    .fill("channel_synthetic");
  const userID = form.getByLabel("ID пользователя Mattermost", { exact: true });
  const digestField = form.getByLabel("SHA-256 ID пользователя Mattermost", {
    exact: true,
  });
  await digestField.fill("b".repeat(64));
  await userID.fill("invalid");
  await expect(digestField).toHaveValue("");
  await userID.fill(mattermostID);
  await expect(digestField).toHaveValue(digest);
  await expect(digestField).not.toBeEditable();
  expect(creates).toBe(0);
  await form
    .getByRole("button", { name: "Пользователь Kodex", exact: true })
    .click();
  await page.getByRole("option", { name: /Synthetic user/ }).click();
  await form
    .getByRole("button", { name: "Привязать пользователя", exact: true })
    .click();
  await expect(details.locator(".identity-row")).toHaveCount(1);
  expect(creates).toBe(1);
  await details
    .getByRole("button", { name: "Отозвать привязку", exact: true })
    .click();
  await page
    .getByRole("dialog", { name: "Отозвать привязку", exact: true })
    .getByRole("button", { name: "Отозвать привязку", exact: true })
    .click();
  await expect(
    details.getByRole("button", { name: "Отозвать привязку", exact: true }),
  ).toHaveCount(0);
  expect(revokes).toBe(1);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await details
    .getByRole("button", { name: "Закрыть", exact: true })
    .last()
    .click();
  const rows = page.locator(".connection-row");
  await page.locator(".connection-table-wrap").evaluate((element) => {
    element.scrollTop = element.scrollHeight;
  });
  await expect(rows).toHaveCount(2);
  await expect(rows.locator(".connection-name")).toHaveText([
    connection.name,
    "Mattermost second",
  ]);
  await page.locator(".connection-search input").fill("Нет совпадений");
  await expect.poll(() => queries.includes("Нет совпадений")).toBe(true);
  await expect(rows).toHaveCount(0);
  await page.locator(".connection-search input").fill("");
  await expect(rows).toHaveCount(2);
  await expect(rows.locator(".connection-name")).toHaveText([
    connection.name,
    "Mattermost second",
  ]);
}
