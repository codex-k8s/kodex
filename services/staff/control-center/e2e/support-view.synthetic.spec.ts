import { test, expect, type Page } from "@playwright/test";
import {
  installSyntheticCsrf,
  syntheticBrowserSession,
} from "./fixtures/browser-session";
import {
  handleSyntheticRuntimeRequest,
  forwardSyntheticStaticRequest,
} from "./synthetic-runtime-route";
const readers = [
  { ref: "usr_member_test", displayName: "Пользователь проверки" },
  { ref: "usr_second_test", displayName: "Второй участник" },
];
const operators = [
  { role: "OWNER", ref: "usr_supervisor_test", displayName: "Владелец" },
  {
    role: "ADMINISTRATOR",
    ref: "usr_admin_test",
    displayName: "Администратор",
  },
];
const assistant = {
  ref: "assistant_test",
  version: 1,
  name: "Kodex",
  system: true,
  removable: false,
  corePromptRevision: "1",
  ownerInstructions: "",
  runtimeState: "READY",
  readinessSummary: "",
  nextActions: [],
};
const project = {
  ref: "prj_member_test",
  version: 1,
  name: "Доступный проект",
  purpose: "",
  language: "ru",
  lifecycle: "ACTIVE",
  integrationState: "NONE",
  agentCount: 0,
  workflowCount: 0,
  pendingGateCount: 0,
  activeRunCount: 0,
  updatedAt: "2026-12-01T10:00:00Z",
  nextActions: ["OPEN"],
};
const overview = {
  projectCount: 1,
  agentCount: 0,
  activeRunCount: 0,
  pendingGateCount: 0,
  activeRuns: [],
  pendingGates: [],
  recentArtifacts: [],
};
const members = readers.map((user, index) => ({
  ref: "member_test_" + String(index),
  version: 1,
  user,
  platformRole: "MEMBER",
  permissions: ["VIEW"],
  active: true,
  nextActions: [],
}));
const subjects = readers.map((user) => ({
  ...user,
  kind: "USER",
  active: true,
  oidcGroupRefs: [],
}));
const attachment = {
  ref: "art_fixture",
  currentRevisionRef: "rev_fixture",
  version: 1,
  projectRef: project.ref,
  fileName: "скан.png",
  mediaType: "image/png",
  lifecycleState: "ACTIVE",
  previewAvailable: true,
  scanState: "CLEAN",
  sizeBytes: 30,
  nextActions: ["DOWNLOAD"],
};
const codeState = "s".repeat(43);
// Для каждого оператора проверяем обоих участников. Второй участник
// выбран по ссылке, хотя в списке первым идёт другой пользователь.
const scenarios = operators.flatMap(({ role, ...actor }, i) =>
  readers.map((user, j) => ({
    role,
    actor,
    user,
    completion: i === j ? "stop" : "revoke",
  })),
);
for (const { role, actor, user, completion } of scenarios)
  test(
    "Просмотр участника в двух вкладках, " +
      actor.displayName +
      ", " +
      user.displayName +
      ", " +
      (completion === "stop" ? "выход" : "отзыв"),
    async ({ page, context }) => {
      const viewId = "view_" + user.ref;
      const accessPath =
        (completion === "stop"
          ? "/administration/access"
          : "/administration/access/participants") +
        "?memberRef=" +
        user.ref;
      const room = {
        ref: "room_fixture",
        title: "Беседа участника",
        projectRef: project.ref,
        users: [{ ref: user.ref, name: user.displayName }],
        agents: [],
        version: 1,
        canManage: true,
      };
      const original = {
        ref: "message_old",
        authorRef: user.ref,
        authorName: user.displayName,
        text: "Частная метка " + user.displayName,
        occurredAt: "2026-12-01T10:01:00Z",
        replyRef: "",
        fromAgent: false,
        mentions: [],
        artifacts: ["art_fixture"],
        state: "SENT",
      };
      test.setTimeout(75_000);
      const attempts = completion === "stop" ? 2 : 1;
      let listed = true;
      let active = false,
        auth = 0,
        callback = 0,
        start = 0,
        stop = 0,
        views = 0,
        roomReads = 0,
        downloads = 0;
      const errors: string[] = [],
        unexpected: string[] = [],
        writes: string[] = [],
        unmarked: string[] = [];
      const subject = () => (active ? user : actor);
      const view = () => ({
        ref: active ? viewId : "",
        subjectRef: active ? user.ref : "",
        subjectName: active ? user.displayName : "",
        expiresAt: new Date(Date.now() + 90000).toISOString(),
        state: active ? "ACTIVE" : "INACTIVE",
        canStart: !active,
      });
      const bootstrap = () => ({
        currentUser: subject(),
        organizationRef: "org_support_fixture",
        platformRole: active ? "MEMBER" : role,
        initialized: true,
        onboardingComplete: true,
        webOnlyReady: true,
        assistant,
        nextActions: [],
        speechTranscription: { available: false, reason: "STT_NOT_CONFIGURED" },
        ...(active ? { supportViewRef: viewId } : {}),
      });
      const another = await context.newPage();
      for (const p of [page, another]) {
        p.on("pageerror", (e) => errors.push(e.message.slice(0, 110)));
        p.on("console", (m) => {
          if (m.type() !== "error") return;
          if (
            attempts === 2 &&
            m.location().url === "https://kodex.test/api/v1/support/views" &&
            m.text().includes("403")
          )
            return;
          errors.push(m.text().slice(0, 115));
        });
      }
      await another.setViewportSize({ width: 320, height: 740 });
      await installSyntheticCsrf(context, "s");
      await context.route("**/*", async (route) => {
        const request = route.request(),
          url = new URL(request.url());
        if (
          url.origin === "https://identity.invalid" &&
          url.pathname === "/login"
        ) {
          expect(url.searchParams.get("state")).toBe(codeState);
          return route.fulfill({
            contentType: "text/html",
            body:
              '<script>location.replace("https://kodex.test/auth/callback?state=' +
              codeState +
              '&code=fixture-code")</script>',
          });
        }
        if (await handleSyntheticRuntimeRequest(route, url, unexpected)) return;
        if (!url.pathname.startsWith("/api/"))
          return forwardSyntheticStaticRequest(route);
        const name = url.pathname.slice("/api/v1".length);
        const method = request.method();
        const send = (json: unknown) =>
          route.fulfill({ json, headers: { ETag: '"1"' } });
        if (name === "/session/authorization" && method === "POST") {
          auth++;
          expect(request.postDataJSON()).toEqual({ freshAuthentication: true });
          return send({
            authorizationUrl:
              "https://identity.invalid/login?state=" + codeState,
          });
        }
        if (name === "/session/callback" && method === "POST") {
          callback++;
          expect(request.postDataJSON()).toEqual({
            code: "fixture-code",
            state: codeState,
          });
          return send(syntheticBrowserSession());
        }
        if (name === "/session/ticket")
          return send({
            ticket: "t".repeat(43),
            expiresAt: new Date(Date.now() + 30000).toISOString(),
          });
        if (name === "/support/view") {
          views++;
          return send(view());
        }
        if (name === "/support/views" && method === "POST") {
          start++;
          expect(callback).toBe(start);
          expect(request.postDataJSON()).toEqual({
            subjectRef: user.ref,
            reason: "Проверка обращения",
          });
          if (start < attempts) {
            return route.fulfill({
              status: 403,
              json: {
                status: 403,
                code: "FRESH_AUTHENTICATION_REQUIRED",
                retryable: false,
              },
            });
          }
          active = true;
          return send(view());
        }
        if (
          name === "/support/views/" + viewId + "/stop" &&
          method === "POST"
        ) {
          stop++;
          active = false;
          return send(view());
        }
        if (method !== "GET") writes.push(name);
        if (
          active &&
          /^\/(?:chat|artifacts|vfs|projects|runs|overview|system-assistant)(\/|$)/.test(
            name,
          ) &&
          request.headers()["x-kodex-support-view"] !== viewId &&
          url.searchParams.get("supportViewRef") !== viewId
        )
          unmarked.push(name);
        if (name === "/bootstrap") return send(bootstrap());
        if (name === "/branding") return send({ version: 1 });
        if (name === "/session") return send(syntheticBrowserSession());
        if (name === "/projects")
          return send({ items: [project], nextActions: [] });
        if (name === "/projects/" + project.ref) return send(project);
        if (name === "/vfs/nodes" && active) {
          if (!listed) return send({ items: [], total: 0, nextPageToken: "" });
          const path = url.searchParams.get("path") ?? "/projects";
          return send({
            items: [
              {
                ref: "node1",
                parentPath: path,
                path: path + "/art_fixture",
                name: attachment.fileName,
                directory: false,
                kind: "INPUT",
                resourceKind: "ARTIFACT",
                entityRef: attachment.ref,
                runRef: "",
                sizeBytes: attachment.sizeBytes,
                revisionRef: attachment.currentRevisionRef,
                digest: "a".repeat(64),
                scanState: "CLEAN",
                projectRef: project.ref,
                version: 1,
                revision: 1,
                lifecycleState: "ACTIVE",
                selectable: true,
                selectionReason: "AVAILABLE",
                nextActions: ["BIND", "DOWNLOAD", "DELETE"],
              },
            ],
            total: 1,
            nextPageToken: "",
            uploadTarget: {
              kind: "AGENT",
              targetRef: "agent_fixture",
              targetVersion: 1,
              projectRef: project.ref,
              path,
              name: "Сотрудник",
            },
          });
        }
        if (name === "/runs") return send({ items: [] });
        if (name === "/overview") return send(overview);
        if (name === "/system-assistant") return send(assistant);
        if (name === "/administration")
          return send({
            profile: "WEB_ONLY",
            coreReady: true,
            coreSummary: "",
            observedAt: new Date().toISOString(),
            assistant,
            optionalAdapters: [],
            incidents: [],
          });
        if (name === "/assistant-conversations") return send({ items: [] });
        if (name === "/administration/access/subjects")
          return send({ items: subjects });
        if (name === "/administration/access/bindings")
          return send({ items: [] });
        if (
          name === "/administration/members" ||
          name === "/platform-memberships"
        )
          return send({ items: members, nextActions: [] });
        if (name === "/chat/rooms" && active)
          return send({ items: [room], users: [], nextCursor: "" });
        if (name === "/chat/rooms/" + room.ref && active) {
          roomReads++;
          return send({ room, items: [original], nextCursor: "" });
        }
        if (name === "/artifacts/art_fixture" && active)
          return send(attachment);
        if (
          name === "/artifacts/art_fixture/revisions/rev_fixture/content" &&
          active
        ) {
          downloads++;
          return route.fulfill({
            contentType: "image/png",
            body: Buffer.from(
              "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
              "base64",
            ),
          });
        }
        unexpected.push(method + " " + name);
        return route.fulfill({
          status: 404,
          json: { status: 404, code: "NOT_FOUND" },
        });
      });
      await context.routeWebSocket("**/*", (socket) => {
        socket.onMessage((raw) => {
          const input = JSON.parse(String(raw)) as {
            type: string;
            requestRef: string;
            projectRef?: string;
          };
          if (input.type !== "SESSION_RESUME") return;
          const snapshot: Array<[string, unknown]> = [
            [
              "PROJECT",
              {
                catalog: {
                  projects: [project],
                  trashedProjects: [],
                  trashPage: {},
                  page: {},
                  nextActions: [],
                },
                overview: { overview },
                ...(input.projectRef ? { selectedProject: { project } } : {}),
              },
            ],
            [
              "SYSTEM_ASSISTANT",
              {
                assistant: { assistant },
                conversations: { conversations: [], page: {} },
              },
            ],
            ["RUN", { catalog: { runs: [], gates: [], gatesPage: {} } }],
            [
              "MEMBERSHIP",
              {
                catalog: {
                  memberships: [],
                  page: {},
                  nextActions: [],
                  permissions: [],
                  accessSubjects: subjects,
                  accessSubjectsPage: {},
                  oidcGroups: [],
                  oidcGroupsPage: {},
                  accessRoles: [],
                  accessRolesPage: {},
                  accessBindings: [],
                  accessBindingsPage: {},
                },
              },
            ],
            [
              "PLATFORM_MEMBERSHIP",
              { catalog: { memberships: members, page: {}, nextActions: [] } },
            ],
          ];
          const stream = {
            streamKind: "PLATFORM",
            streamRef: "PLATFORM",
            cursor: 0,
          };
          for (const [kind, data] of snapshot)
            socket.send(
              JSON.stringify({
                ...stream,
                type: "PLATFORM_SNAPSHOT",
                requestRef: input.requestRef,
                mode: "BOOTSTRAP",
                kind,
                projectRef: input.projectRef,
                snapshot: data,
              }),
            );
          socket.send(
            JSON.stringify({
              ...stream,
              type: "PLATFORM_READY",
              requestRef: input.requestRef,
              availableKinds: snapshot.map((x) => x[0]),
            }),
          );
          socket.send(
            JSON.stringify({
              type: "SESSION_READY",
              requestRef: input.requestRef,
              streams: [stream],
            }),
          );
        });
      });
      // Дожидаемся отрисовки перед полной навигацией, чтобы браузер не
      // отменял незавершённые запросы шрифтов предыдущего документа.
      const rendered = (tab: Page) =>
        tab.evaluate(async () => {
          const pending: Promise<FontFace>[] = [];
          document.fonts.forEach((face) => pending.push(face.load()));
          await Promise.all(pending);
          await document.fonts.ready;
        });
      try {
        await another.goto("/");
        await rendered(another);
        await page.goto(accessPath);
        await page
          .getByRole("button", { name: "Смотреть от имени участника" })
          .click({ timeout: 6000 });
        for (let attempt = 1; attempt <= attempts; attempt++) {
          await rendered(page);
          await page
            .getByRole("button", { name: "Подтвердить личность" })
            .click();
          const reason = page.getByRole("textbox", {
            name: "Причина просмотра",
          });
          await expect(reason).toBeVisible();
          await reason.fill("Проверка обращения");
          await rendered(page);
          await page.getByRole("button", { name: "Начать просмотр" }).click();
          if (attempt < attempts) {
            await expect(page.getByRole("alert")).toContainText(
              "Для каждого просмотра нужен новый вход",
            );
            await expect(reason).toHaveCount(0);
            await expect(another.locator(".support-banner")).toHaveCount(0);
          }
        }
        // После подтверждения входа обе вкладки полностью загружают приложение.
        // Отдельно проверяем переход владельца и появление имени в обеих вкладках.
        await page.waitForURL("https://kodex.test/", { timeout: 10000 });
        await Promise.all(
          [page, another].map((tab) =>
            expect(tab.locator(".support-banner")).toContainText(
              user.displayName,
              { timeout: 10000 },
            ),
          ),
        );
        const path =
          "/projects/" + project.ref + "/agents/agent_fixture/workspace/inputs";
        const trail = JSON.stringify([{ path, name: "Вложения" }]);
        await rendered(page);
        await page.goto("/files?vfsTrail=" + encodeURIComponent(trail));
        const entry = page
          .locator(".vfs-row")
          .filter({ hasText: attachment.fileName });
        await expect(entry).toBeVisible();
        await entry.click();
        await expect(page.locator(".vfs-inspector")).toContainText(
          attachment.fileName,
        );
        await expect(
          page.locator(".vfs-entry input, .vfs-upload-action, .vfs-bulk"),
        ).toHaveCount(0);
        await expect(
          page.getByRole("button", { name: "Убрать доступ из папки" }),
        ).toHaveCount(0);
        if (completion === "revoke") {
          // Убираем привязку файла только из папки. Право на беседу
          // и сам режим просмотра пока действуют. Вкладку не переключаем.
          listed = false;
          await expect(entry).toHaveCount(0, { timeout: 12000 });
          await expect(page.locator(".vfs-browser")).not.toContainText(
            attachment.fileName,
          );
          await expect(page.locator(".support-banner")).toContainText(
            user.displayName,
          );
        }
        await rendered(page);
        await page.goto("/?chatRoom=new");
        await expect(page.locator(".room-row")).toContainText(room.title);
        await expect(
          page.getByRole("button", { name: "Создать беседу" }),
        ).toHaveCount(0);
        await expect(page.locator(".room-editor")).toHaveCount(0);
        for (const p of [page, another]) {
          await rendered(p);
          await p.goto("/?chatRoom=" + room.ref);
          await expect(p.getByText(original.text)).toBeVisible();
          await expect(p.locator(".thumbnails img")).toHaveCount(1);
          await expect(
            p.locator(".compose, .roster button, .respond"),
          ).toHaveCount(0);
        }
        await another.locator(".thumbnails button").click();
        await expect(another.locator(".original")).toBeVisible();
        expect(views).toBeGreaterThan(0);
        expect(roomReads).toBeGreaterThanOrEqual(2);
        expect(downloads).toBeGreaterThanOrEqual(1);
        await Promise.all([rendered(page), rendered(another)]);
        if (completion === "stop")
          await page
            .getByRole("button", { name: "Выйти из просмотра" })
            .click();
        else active = false;
        for (const p of [page, another]) {
          await expect(p.locator(".support-banner")).toHaveCount(0, {
            timeout: 10000,
          });
          await expect(p.locator(".compose,.original")).toHaveCount(0);
          await expect(p.getByText(original.text)).toHaveCount(0);
          await expect(p.locator("#primary-navigation")).toBeAttached();
          await rendered(p);
        }
        expect({ auth, callback, start, stop }).toEqual({
          auth: attempts,
          callback: attempts,
          start: attempts,
          stop: completion === "stop" ? 1 : 0,
        });
        expect(writes).toEqual([]);
        expect(unmarked).toEqual([]);
        expect(unexpected).toEqual([]);
        expect(errors).toEqual([]);
      } finally {
        await Promise.all(context.pages().map((p) => p.close()));
        await context.unrouteAll({ behavior: "wait" });
      }
    },
  );
