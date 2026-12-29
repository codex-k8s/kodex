import { expect, test, type BrowserContext, type Page } from "@playwright/test";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

// Четыре изолированных профиля работают с одной моделью состава беседы.
// Вход и решения сервера моделируются. Переходы, опрос, формы и галерея настоящие.
const author = { ref: "usr_author", displayName: "Автор", role: "MEMBER" };
const reader = { ref: "usr_reader", displayName: "Читатель", role: "MEMBER" };
const actors = [
  author,
  reader,
  { ref: "usr_admin", displayName: "Администратор", role: "ADMINISTRATOR" },
  { ref: "usr_owner", displayName: "Владелец", role: "OWNER" },
];
const project = {
  ref: "prj_audience",
  name: "Проверка прав",
  version: 1,
  lifecycle: "ACTIVE",
  language: "ru",
  purpose: "",
  integrationState: "NONE",
  agentCount: 1,
  workflowCount: 1,
  activeRunCount: 0,
  pendingGateCount: 0,
  updatedAt: "2026-12-01T10:00:00Z",
  nextActions: ["OPEN"],
};
const assistant = {
  ref: "assistant_test",
  name: "Kodex",
  version: 1,
  system: true,
  removable: false,
  corePromptRevision: "1",
  ownerInstructions: "",
  runtimeState: "READY",
  readinessSummary: "",
  nextActions: [],
};
const agent = { ref: "agt_analyst", name: "Аналитик" };
const roomRef = "room_audience";
const roomPath = "/chat/rooms/" + roomRef;
const link = "/projects/" + project.ref + "?chatRoom=" + roomRef;
const content = "Сообщение только для приглашённых";
const photo = {
  ref: "art_invited",
  projectRef: project.ref,
  version: 1,
  revision: 1,
  currentRevisionRef: "rev_invited",
  fileName: "Закрытое-вложение.png",
  mediaType: "image/png",
  lifecycleState: "ACTIVE",
  scanState: "CLEAN",
  source: "CONTROL_CENTER",
  previewAvailable: true,
  sizeBytes: 68,
  createdAt: project.updatedAt,
  nextActions: ["DOWNLOAD"],
};
const filePath = "/artifacts/" + photo.ref;
const previewPath =
  filePath + "/revisions/" + photo.currentRevisionRef + "/content";
const image = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
  "base64",
);
function report(ref: string, fileName: string, workflow = false) {
  return {
    ...photo,
    ref,
    currentRevisionRef: "rev_" + ref,
    fileName,
    mediaType: "text/plain",
    previewAvailable: false,
    ...(workflow ? { source: "AGENT_RESULT", runRef: "run_shared" } : {}),
  };
}
const shared = [
  report("art_common", "План проекта.txt"),
  report("art_workflow", "Итог процесса.txt", true),
];
const personal = actors.map((actor) =>
  report("art_" + actor.ref, "Личный " + actor.displayName + ".txt"),
);

class Audience {
  included = true;
  download = true;
  failNextPreview = false;
  errors: string[] = [];
  changes = 0;

  async open(context: BrowserContext, index: number) {
    const actor = actors[index];
    const marker = "abcd"[index];
    if (!actor || !marker) throw new Error("Missing browser profile");
    const isAuthor = actor === author;
    const mayRead = () => isAuthor || (actor === reader && this.included);
    const mayPreview = () => mayRead() && (isAuthor || this.download);
    let failedPreview = "";
    const observed = { reads: 0, denied: 0, previews: 0, cards: 0 };
    const people = [author, reader].map(({ ref, displayName }) => ({
      ref,
      name: displayName,
    }));
    const room = () => ({
      ref: roomRef,
      title: "Закрытая беседа",
      projectRef: project.ref,
      version: this.included ? 1 : 2,
      users: this.included ? people : people.slice(0, 1),
      agents: [agent],
      launchableAgentRefs: isAuthor ? [agent.ref] : [],
      canManage: isAuthor,
    });
    const overview = {
      projectCount: 1,
      agentCount: 1,
      activeRunCount: 0,
      pendingGateCount: 0,
      activeRuns: [],
      pendingGates: [],
      recentArtifacts: [personal[index], ...shared],
    };
    await installSyntheticCsrf(context, marker);
    await context.route("**/*", async (route) => {
      const request = route.request(),
        url = new URL(request.url());
      if (await handleSyntheticRuntimeRequest(route, url, this.errors)) return;
      if (!url.pathname.startsWith("/api/"))
        return forwardSyntheticStaticRequest(route);
      const path = url.pathname.slice("/api/v1".length);
      const method = request.method();
      const send = (json: unknown) =>
        route.fulfill({
          json,
          headers: { "Cache-Control": "no-store", ETag: '"1"' },
        });
      const deny = () =>
        route.fulfill({
          status: 404,
          json: { status: 404, code: "NOT_FOUND" },
        });
      if (method === "POST" && path === "/session/ticket")
        return send({
          ticket: marker.repeat(43),
          expiresAt: new Date(Date.now() + 30000).toISOString(),
        });
      if (method === "PUT" && path === roomPath && isAuthor && this.included) {
        expect(request.headers()["x-csrf-token"] === marker.repeat(43)).toBe(
          true,
        );
        expect(request.headers()["if-match"]).toBe('"1"');
        expect(request.postDataJSON()).toEqual({
          users: [],
          agents: [agent.ref],
        });
        this.changes++;
        this.included = false;
        return send(room());
      }
      if (method === "GET") {
        if (path === "/session")
          return send(
            syntheticBrowserSession({
              generation: "11111111-1111-4111-8111-11111111111" + String(index),
            }),
          );
        if (path === "/bootstrap")
          return send({
            currentUser: { ref: actor.ref, displayName: actor.displayName },
            platformRole: actor.role,
            organizationRef: "org_audience",
            initialized: true,
            onboardingComplete: true,
            webOnlyReady: true,
            assistant,
            nextActions: [],
            speechTranscription: {
              available: false,
              reason: "STT_NOT_CONFIGURED",
            },
          });
        if (path === "/support/view")
          return send({ state: "INACTIVE", canStart: actor.role !== "MEMBER" });
        if (path === "/branding") return send({ version: 1 });
        if (path === "/projects")
          return send({ items: [project], nextActions: [] });
        if (path === "/projects/" + project.ref) return send(project);
        if (path === "/overview") return send(overview);
        if (path === "/system-assistant") return send(assistant);
        if (path === "/assistant-conversations") return send({ items: [] });
        if (path === "/projects/" + project.ref + "/agents" && isAuthor)
          return send({
            items: [{ ...agent, enabled: true, state: "READY", system: false }],
          });
        if (path === "/chat/rooms" && isAuthor)
          return send({ items: [room()], users: people, nextCursor: "" });
        if (path === roomPath) {
          observed.reads++;
          if (!mayRead()) {
            observed.denied++;
            return deny();
          }
          const original = {
            ref: "msg_invited",
            authorRef: author.ref,
            authorName: author.displayName,
            text: content,
            occurredAt: project.updatedAt,
            replyRef: "",
            fromAgent: false,
            mentions: [],
            artifacts: mayPreview() ? [photo.ref] : [],
            artifactRevisionRefs: mayPreview()
              ? { [photo.ref]: photo.currentRevisionRef }
              : {},
            state: "SENT",
          };
          const answer = {
            ...original,
            ref: "msg_answer",
            authorRef: agent.ref,
            authorName: agent.name,
            fromAgent: true,
            text: "Поручение выполнено",
            artifacts: [],
            artifactRevisionRefs: {},
            state: "SUCCEEDED",
            replyRef: original.ref,
          };
          return send({
            room: room(),
            items: [answer, original],
            nextCursor: "",
          });
        }
        if (path === filePath && mayPreview()) {
          observed.cards++;
          return send(photo);
        }
        if (
          path === previewPath &&
          mayPreview() &&
          url.searchParams.get("purpose") === "PREVIEW"
        ) {
          observed.previews++;
          if (this.failNextPreview) {
            this.failNextPreview = false;
            failedPreview = url.href;
            return route.fulfill({
              status: 503,
              json: { status: 503, code: "UNAVAILABLE", retryable: false },
            });
          }
          return route.fulfill({ contentType: "image/png", body: image });
        }
      }
      this.errors.push(actor.role + " " + method + " " + path);
      return deny();
    });
    await context.routeWebSocket("**/*", (socket) => {
      socket.onMessage((raw) => {
        const { type, requestRef, projectRef } = JSON.parse(String(raw)) as {
          type: string;
          requestRef: string;
          projectRef?: string;
        };
        if (type !== "SESSION_RESUME") return;
        const stream = {
          streamKind: "PLATFORM",
          streamRef: "PLATFORM",
          cursor: 0,
        };
        const snapshots = {
          PROJECT: {
            catalog: {
              projects: [project],
              trashedProjects: [],
              trashPage: {},
              page: {},
              nextActions: [],
            },
            overview: { overview },
            ...(projectRef ? { selectedProject: { project } } : {}),
          },
          SYSTEM_ASSISTANT: {
            assistant: { assistant },
            conversations: { conversations: [], page: {} },
          },
          RUN: { catalog: { runs: [], gates: [], gatesPage: {} } },
        };
        for (const [kind, snapshot] of Object.entries(snapshots))
          socket.send(
            JSON.stringify({
              ...stream,
              type: "PLATFORM_SNAPSHOT",
              mode: "BOOTSTRAP",
              requestRef,
              projectRef,
              kind,
              snapshot,
            }),
          );
        socket.send(
          JSON.stringify({
            ...stream,
            type: "PLATFORM_READY",
            requestRef,
            availableKinds: Object.keys(snapshots),
          }),
        );
        socket.send(
          JSON.stringify({
            type: "SESSION_READY",
            requestRef,
            streams: [stream],
          }),
        );
      });
    });
    const page = await context.newPage();
    page.on("pageerror", (error) =>
      this.errors.push(error.message.slice(0, 100)),
    );
    page.on("console", (entry) => {
      if (entry.type() !== "error") return;
      if (
        failedPreview &&
        entry.location().url === failedPreview &&
        entry.text().includes("503")
      ) {
        failedPreview = "";
        return;
      }
      if (
        entry.location().url === "https://kodex.test/api/v1" + roomPath &&
        entry.text().includes("404") &&
        !mayRead()
      )
        return;
      this.errors.push(entry.text().slice(0, 100));
    });
    await page.goto(link);
    return { page, observed };
  }
}
async function checkOverview(page: Page, index: number) {
  const own = personal[index];
  if (!own) throw new Error("Missing personal file");
  const results = page
    .locator(".workboard-section")
    .filter({ has: page.locator(".artifact-list") });
  await expect(results.locator(".workboard-section__count")).toHaveText("3");
  await expect(results.locator(".result-file__name")).toHaveText([
    own.fileName,
    ...shared.map((file) => file.fileName),
  ]);
  for (const [other, file] of personal.entries()) {
    if (other !== index)
      await expect(page.locator("body")).not.toContainText(file.fileName);
  }
}
async function inaccessible(page: Page) {
  await expect(page.getByText("Беседа недоступна")).toBeVisible({
    timeout: 15000,
  });
  await expect(
    page.locator(
      ".original,.chat-room-modal :is(.feed,.compose,.roster,.thumbnails)",
    ),
  ).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(content);
  await expect(page.locator("body")).not.toContainText(photo.fileName);
}
test("Четыре профиля, отзыв скачивания и исключение из открытой беседы", async ({
  browser,
}) => {
  test.setTimeout(125_000);
  const scope = new Audience();
  const contexts: BrowserContext[] = [];
  try {
    const profiles = [];
    for (const i of actors.keys()) {
      const context = await browser.newContext({
        baseURL: "https://kodex.test",
        serviceWorkers: "block",
        locale: "ru-RU",
        viewport:
          i === 1 ? { width: 390, height: 844 } : { width: 1440, height: 900 },
      });
      contexts.push(context);
      const profile = await scope.open(context, i);
      profiles.push(profile);
      await checkOverview(profile.page, i);
    }
    const [creator, participant] = profiles;
    if (!creator || !participant) throw new Error("Missing room participants");
    const writer = creator.page;
    const { page, observed } = participant;
    for (const outsider of profiles.slice(2)) {
      await inaccessible(outsider.page);
      expect(outsider.observed).toEqual({
        reads: 1,
        denied: 1,
        cards: 0,
        previews: 0,
      });
    }
    const reply = '[data-message="msg_answer"] .respond';
    const thumbnail = ".thumbnails button";
    await expect(writer.locator(reply)).toBeEnabled();
    await expect(page.locator(".room-edit")).toHaveCount(0);
    await expect(page.locator(reply)).toBeDisabled();
    await page.getByRole("button", { name: "Упомянуть ИИ-сотрудника" }).click();
    await expect(page.locator(".mention-options button")).toBeDisabled();
    await page.getByRole("button", { name: "Упомянуть ИИ-сотрудника" }).click();
    await page.locator(thumbnail).click();
    await expect(page.locator(".original")).toHaveAttribute(
      "alt",
      photo.fileName,
    );
    const previous = await page.locator(".original").getAttribute("src");
    if (!previous?.startsWith("blob:")) throw new Error("Missing preview URL");
    const originalReads = observed.reads;
    scope.download = false;
    await expect(page.locator(".original,.thumbnails")).toHaveCount(0, {
      timeout: 15000,
    });
    await expect(page.locator('[data-message="msg_invited"]')).toContainText(
      content,
    );
    await expect(page.locator(".compose textarea")).toBeVisible();
    await expect(writer.locator(thumbnail)).toBeVisible();
    expect(observed.reads).toBeGreaterThan(originalReads);
    expect(observed.previews).toBe(2);
    scope.download = true;
    await page.locator(thumbnail).click({ timeout: 15000 });
    await expect(page.locator(".original")).toHaveAttribute(
      "alt",
      photo.fileName,
    );
    await expect(page.locator(".original")).not.toHaveAttribute(
      "src",
      previous,
    );
    expect(observed.previews).toBe(4);
    await writer.getByRole("button", { name: "Состав беседы" }).click();
    await writer.getByRole("checkbox", { name: reader.displayName }).uncheck();
    await writer
      .getByRole("button", { name: "Сохранить", exact: true })
      .click();
    await expect.poll(() => scope.changes).toBe(1);
    await expect(writer.getByText(/Участники · 1/)).toBeVisible();
    await inaccessible(page);
    expect(observed.denied).toBeGreaterThan(0);
    const denied = observed.denied;
    await page.reload();
    await inaccessible(page);
    expect(observed.denied).toBeGreaterThan(denied);
    expect(observed.cards).toBe(2);
    expect(observed.previews).toBe(4);
    await expect(writer.locator(thumbnail)).toBeVisible();
    for (const [i, profile] of profiles.entries())
      await checkOverview(profile.page, i);
  } finally {
    await Promise.all(contexts.map((context) => context.close()));
  }
  expect(scope.errors).toEqual([]);
});

test("После сбоя просмотра повторная проверка вложения не открывает и не сохраняет оригинал", async ({
  context,
}) => {
  const scope = new Audience();
  const { page, observed } = await scope.open(context, 1);
  const downloads: string[] = [];
  page.on("download", (download) =>
    downloads.push(download.suggestedFilename()),
  );
  const thumbnail = page.locator(".thumbnails button");
  const previous = await thumbnail.locator("img").getAttribute("src");
  if (!previous?.startsWith("blob:")) throw new Error("Missing preview URL");
  scope.failNextPreview = true;
  await thumbnail.click();
  const retry = page.getByRole("button", { name: "Проверить вложение снова" });
  await expect(retry).toBeVisible();
  const reads = observed.reads;
  await expect
    .poll(() => observed.reads, { timeout: 15000 })
    .toBeGreaterThan(reads);
  await expect(page.locator(".original,.thumbnails")).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(photo.fileName);
  expect(observed.cards).toBe(1);
  expect(observed.previews).toBe(2);

  await retry.click();
  await expect(thumbnail).toBeVisible();
  await expect(thumbnail.locator("img")).not.toHaveAttribute("src", previous);
  await expect(retry).toHaveCount(0);
  await expect(page.locator(".original")).toHaveCount(0);
  expect(observed.cards).toBe(2);
  expect(observed.previews).toBe(3);
  await thumbnail.click();
  await expect(page.locator(".original")).toHaveAttribute(
    "alt",
    photo.fileName,
  );
  expect(observed.previews).toBe(4);
  expect(downloads).toEqual([]);
  expect(scope.changes).toBe(0);
  expect(scope.errors).toEqual([]);
});
