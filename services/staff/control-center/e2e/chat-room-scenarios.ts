import { expect, type Page } from "@playwright/test";
import type {
  Agent,
  ChatRoom,
  ChatRoomMessage,
  SendChatRoomMessageInput,
} from "../src/shared/api/generated/openapi/types.gen";

async function installRoomUpload(page: Page, projectRef: string) {
  const calls = { uploads: 0, finalized: 0 };
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname.slice("/api/v1".length);
    const set = { ref: "aset_gallery", version: 1, state: "DRAFT" };
    if (
      path === "/projects/" + projectRef + "/artifacts" &&
      request.method() === "POST"
    ) {
      calls.uploads++;
      return route.fulfill({
        json: {
          ref: "artifact_pic_upload",
          projectRef,
          lifecycleState: "ACTIVE",
          scanState: "CLEAN",
        },
      });
    }
    if (path === "/projects/" + projectRef + "/attachment-sets") {
      expect(request.postDataJSON()).toEqual({ purpose: "RUN_INPUT" });
      return route.fulfill({ json: set });
    }
    if (path === "/attachment-sets/" + set.ref + "/items/additions") {
      expect(request.postDataJSON()).toEqual({
        artifactRefs: ["artifact_pic_upload"],
        insertAfterPosition: 0,
      });
      return route.fulfill({ json: { ...set, version: 2 } });
    }
    if (path === "/attachment-sets/" + set.ref + "/finalization") {
      calls.finalized++;
      expect(request.headers()["if-match"]).toBe('"2"');
      return route.fulfill({
        json: { ...set, version: 3, state: "FINALIZED" },
      });
    }
    return route.fallback();
  });
  return calls;
}

function pinned(message: ChatRoomMessage) {
  return {
    ...message,
    artifactRevisionRefs: Object.fromEntries(
      message.artifacts.map((ref) => [ref, "rev_fixture"]),
    ),
  };
}

// Вторая сторона беседы дописывает историю во время чтения. Работа с моделью
// заменена квитанцией, маршруты запуска помимо отправки сообщения запрещены.
export async function chatRoomScenario(
  page: Page,
  width: number,
  agent: Agent,
  userRef: string,
) {
  const unexpected: string[] = [];
  const projectRef = agent.projectRef;
  const peer = {
    ref: "user_chat_peer",
    name: "Участник" + "проверки".repeat(12),
  };
  const bot = { ref: agent.ref, name: agent.name };
  const second = { ref: "agent_next", name: "Сотрудник" + "а".repeat(72) };
  const room: ChatRoom = {
    ref: "room_fixture",
    title: "Совместная работа",
    projectRef,
    users: [{ ref: userRef, name: "Автор" }, peer],
    agents: [bot, second],
    version: 1,
    canManage: true,
  };
  const original: ChatRoomMessage = {
    ref: "message_old",
    authorRef: peer.ref,
    authorName: peer.name,
    text: "Описание документа",
    occurredAt: "2026-12-01T10:01:00Z",
    replyRef: "",
    fromAgent: false,
    mentions: [],
    artifacts: Array.from(
      { length: 10 },
      (_, i) => "artifact_pic_" + String(i),
    ),
    state: "SENT",
  };
  const answer: ChatRoomMessage = {
    ...original,
    ref: "message_ai",
    authorRef: agent.ref,
    authorName: agent.name,
    text: "Получил документ",
    fromAgent: true,
    state: "SUCCEEDED",
    artifacts: [],
    replyRef: original.ref,
  };
  const messages = [answer];
  let removed = false;
  let deniedPreview = "";
  let archive: ChatRoomMessage[] = [];
  let historyRequested = false;
  let continueHistory!: () => void;
  const historyReady = new Promise<void>((resolve) => {
    continueHistory = resolve;
  });
  let previewRequested = false;
  let continuePreview!: () => void;
  const previewReady = new Promise<void>((resolve) => {
    continuePreview = resolve;
  });
  let galleryRevoked = false;
  let checkingGallery = false;
  let continueGallery!: () => void;
  const galleryReady = new Promise<void>((resolve) => {
    continueGallery = resolve;
  });
  let pauseOpening = false;
  let opening = false;
  let releaseOpening!: () => void;
  const openingReady = new Promise<void>((resolve) => {
    releaseOpening = resolve;
  });
  let previews = 0;
  let historyUnavailable = false;
  let created = false;
  let denyCreation = true;
  const sent: { payload: SendChatRoomMessageInput; key: string }[] = [];
  page.on("pageerror", (error) => unexpected.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error" && !/404|503/.test(message.text()))
      unexpected.push(message.text());
  });
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname.slice("/api/v1".length);
    if (path === "/chat/rooms") {
      if (request.method() === "POST") {
        expect(request.postDataJSON()).toEqual({
          projectRef,
          title: room.title,
          users: [peer.ref],
          agents: [bot.ref, second.ref],
        });
        if (denyCreation) {
          denyCreation = false;
          return route.fulfill({
            status: 404,
            json: { code: "NOT_FOUND", status: 404 },
          });
        }
        created = true;
        return route.fulfill({ json: room });
      }
      return route.fulfill({
        json: { items: created ? [room] : [], users: [peer], nextCursor: "" },
      });
    }
    if (path === "/projects/" + projectRef + "/agents")
      return route.fulfill({
        json: { items: [agent, { ...agent, ...second }] },
      });
    if (path === "/chat/rooms/" + room.ref) {
      if (removed)
        return route.fulfill({
          status: 404,
          json: { code: "NOT_FOUND", status: 404 },
        });
      if (request.method() !== "GET") {
        expect(request.headers()["if-match"]).toBe('"1"');
        expect(request.postDataJSON()).toEqual({
          users: [],
          agents: [bot.ref, second.ref],
        });
        room.version++;
        room.users = room.users.slice(0, 1);
        return route.fulfill({ json: room });
      }
      if (historyUnavailable)
        return route.fulfill({
          status: 503,
          json: { status: 503, code: "UNAVAILABLE", retryable: true },
        });
      if (galleryRevoked) {
        checkingGallery = true;
        await galleryReady;
      }
      if (archive.length) {
        const cursor = url.searchParams.get("cursor");
        const start = cursor
          ? archive.findIndex((row) => row.ref === cursor) + 1
          : 0;
        if (cursor) expect(start).toBeGreaterThan(0);
        const items = archive.slice(start, start + 30);
        return route.fulfill({
          json: {
            room,
            items: items.map(pinned),
            nextCursor:
              start + items.length < archive.length ? items.at(-1)?.ref : "",
          },
        });
      }
      const older = url.searchParams.get("cursor") === answer.ref;
      if (older && width === 1440) {
        historyRequested = true;
        await historyReady;
      }
      return route.fulfill({
        json: {
          room,
          items: (older
            ? [galleryRevoked ? { ...original, artifacts: [] } : original]
            : messages
          ).map(pinned),
          nextCursor: older ? "" : answer.ref,
        },
      });
    }
    if (path.startsWith("/artifacts/artifact_pic_")) {
      const ref = path.split("/")[2] ?? "";
      if (path.endsWith("/content")) {
        expect(path).toBe(
          "/artifacts/" + ref + "/revisions/rev_fixture/content",
        );
        previews++;
        if (ref === "artifact_pic_upload" && pauseOpening) {
          opening = true;
          await openingReady;
        }
        if (ref === "artifact_pic_output_10") unexpected.push("Лишний снимок");

        expect(url.searchParams.get("purpose")).toBe("PREVIEW");
        if (ref === "artifact_pic_late3") {
          previewRequested = true;
          await previewReady;
        }
        if (ref === "artifact_pic_hidden" || ref === deniedPreview)
          return route.fulfill({
            status: 404,
            json: { status: 404, code: "NOT_FOUND" },
          });
        return route.fulfill({
          contentType: "image/png",
          body: Buffer.from(
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
            "base64",
          ),
        });
      }
      return route.fulfill({
        json: {
          ref,
          projectRef,
          fileName: ref + "д".repeat(60) + ".png",
          currentRevisionRef: "rev_fixture",
          previewAvailable: true,
          nextActions: ["DOWNLOAD"],
          mediaType: "image/png",
        },
      });
    }
    if (path === "/chat/rooms/" + room.ref + "/messages") {
      expect(request.headers()["if-match"]).toBe('"1"');
      const payload = request.postDataJSON() as SendChatRoomMessageInput;
      const key = request.headers()["idempotency-key"] ?? "";
      sent.push({ payload, key });
      if (sent.length < 4)
        return route.fulfill({
          status: 503,
          json: { status: 503, code: "UNAVAILABLE", retryable: true },
        });
      const ref = "message_" + String(sent.length);
      messages.unshift({
        ...original,
        ...payload,
        ref,
        authorRef: userRef,
        authorName: "Автор",
        artifacts: payload.attachmentSetRef ? ["artifact_pic_upload"] : [],
      });
      if (payload.mentions.length === 2) {
        for (const author of [bot, second]) {
          messages.unshift({
            ...answer,
            ref: "pending_" + author.ref,
            authorRef: author.ref,
            authorName: author.name,
            text: "",
            state: "RUNNING",
            replyRef: ref,
          });
        }
      }
      return route.fulfill({ json: { ref } });
    }
    return route.fallback();
  });
  await installRoomUpload(page, projectRef);
  const path = "/projects/" + projectRef + "/runs";
  await page.setViewportSize({
    width,
    height: width > 600 ? 900 : width === 320 ? 640 : 740,
  });
  if (width > 600) {
    // В широком профиле перед сменой роли загружается главная страница.
    // Дожидаемся и содержимого, чтобы переход не оборвал загрузку её стилей.
    await expect(page.locator(".home-dashboard")).toBeAttached();
    await page.goto(path);
    const sidebar = page.locator("#primary-navigation");
    await expect(sidebar).toBeVisible();
    await sidebar.getByRole("button", { name: "Чаты", exact: true }).click();
    await sidebar.getByText("Общие беседы", { exact: true }).click();
  } else await page.goto(path + "?chatRoom=list");
  const modal = page.getByRole("dialog").first();
  const button = (name: string) =>
    modal.getByRole("button", { name, exact: true });
  async function checkWidth() {
    const over = await modal.evaluate((node) =>
      [
        node,
        ...Array.from(
          node.querySelectorAll(
            ".modal__body,.compose,.feed,.picks,.thread,.room-editor,.room-files,.mentions,.quote,.original",
          ),
        ),
      ]
        .filter((element) => element.scrollWidth - element.clientWidth > 2)
        .map((element) => element.getAttribute("class")),
    );
    expect(over).toEqual([]);
  }
  await button("Создать беседу").click();
  await modal.getByLabel("Название беседы").fill(room.title);
  await expect(modal.locator(".modal__footer")).toBeHidden();
  if (await modal.locator("select").count())
    await modal.locator("select").selectOption(projectRef);
  const selectMembers = async () => {
    if (await modal.locator("select").count())
      await modal.locator("select").selectOption(projectRef);
    for (const entry of [peer, bot, second])
      await modal.getByRole("checkbox", { name: entry.name }).check();
  };
  await selectMembers();
  const hideEditor = async () => {
    await page.evaluate(() => {
      Object.defineProperty(document, "hidden", {
        configurable: true,
        value: true,
      });
      document.dispatchEvent(new Event("visibilitychange"));
    });
    try {
      await expect(modal.getByRole("checkbox")).toHaveCount(0, {
        timeout: 3000,
      });
    } finally {
      await page.evaluate(() => {
        Reflect.deleteProperty(document, "hidden");
        document.dispatchEvent(new Event("visibilitychange"));
      });
    }
  };
  await hideEditor();
  await expect(modal.getByLabel("Название беседы")).toHaveValue(room.title);
  await selectMembers();
  await button("Создать беседу").click();
  await expect.poll(() => denyCreation).toBe(false);
  await expect(modal.getByRole("checkbox")).toHaveCount(0);
  await expect(button("Создать беседу")).toBeDisabled();
  await hideEditor();
  await selectMembers();
  await checkWidth();
  await button("Создать беседу").click();
  await expect(page).toHaveURL(new RegExp("chatRoom=" + room.ref));
  const previous = modal.locator('[data-message="message_old"]');
  if (width === 390) {
    await modal.locator(".feed").evaluate((feed) => (feed.scrollTop = 0));
    await expect(previous).toHaveCount(1);
    await expect(button("Предыдущие сообщения")).toHaveCount(0);
  }
  // На широком экране автоматическая загрузка начинается ещё до перехода по цитате.
  try {
    if (width === 1440) await expect.poll(() => historyRequested).toBe(true);
    await button("К исходному сообщению").click();
  } finally {
    continueHistory();
  }
  await expect(previous).toBeFocused();
  await expect(previous.locator(".thumbnails img")).toHaveCount(10);
  // Новые сообщения должны прокручивать только ленту, поля ввода остаются на месте.
  await expect(modal.locator(".feed")).toBeVisible();
  await expect(button("Общие беседы")).toBeInViewport();
  await expect(button("Состав беседы")).toBeInViewport();
  if (width <= 390) {
    const feed = await modal.locator(".feed").boundingBox();
    expect(feed?.height).toBeGreaterThan(270);
  }
  expect(
    await modal
      .locator(".modal__body")
      .evaluate((body) => body.scrollHeight - body.clientHeight),
  ).toBeLessThanOrEqual(2);
  await checkWidth();
  const thumb = previous.locator(".thumbnails button").first();
  await thumb.focus();
  await thumb.click();
  const gallery = page.getByRole("dialog").nth(1);
  await expect(gallery.locator(".original")).toBeVisible();
  await page.keyboard.press("ArrowRight");
  await expect(gallery).toContainText("2 / 10");
  await page.keyboard.press("ArrowLeft");
  await expect(gallery).toContainText("1 / 10");
  await page.keyboard.press("Escape");
  await expect(gallery).toHaveCount(0);
  await expect(thumb).toBeFocused();
  // Старая вкладка ещё содержит миниатюры, но просмотр уже отозван.
  const blob = await thumb.locator("img").getAttribute("src");
  deniedPreview = "artifact_pic_0";
  await thumb.click();
  await expect(previous.getByText("Файл недоступен")).toBeVisible();
  await expect(gallery).toHaveCount(0);
  await expect(previous.locator(".thumbnails img")).toHaveCount(9);
  expect(await thumb.locator("img").getAttribute("src")).not.toBe(blob);
  await thumb.click();
  await expect(gallery.locator(".original")).toBeVisible();
  deniedPreview = "artifact_pic_2";
  await page.keyboard.press("ArrowRight");
  await expect(gallery).toHaveCount(0);
  await expect(previous.locator(".thumbnails img")).toHaveCount(8);
  await thumb.click();
  await expect(gallery.locator(".original")).toBeVisible();
  historyUnavailable = true;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect(gallery).toHaveCount(0);
  await expect(previous.locator(".room-files")).toHaveCount(0);
  deniedPreview = "";
  historyUnavailable = false;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect(previous.locator(".thumbnails img")).toHaveCount(10);
  await thumb.click();
  await expect(gallery.locator(".original")).toBeVisible();
  // Галерея вынесена в body. При возврате до ответа сервера должны оставаться
  // скрытыми и история, и открытая фотография. За время ожидания доступ отозван.
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {
      value: true,
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(gallery).toHaveCount(0);
  await expect(previous).toHaveCount(0);
  galleryRevoked = true;
  try {
    await page.evaluate(() => {
      Reflect.deleteProperty(document, "hidden");
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await expect.poll(() => checkingGallery).toBe(true);
    await expect(page.locator(".original")).toHaveCount(0);
    await expect(previous).toHaveCount(0);
  } finally {
    continueGallery();
  }
  await expect(previous).toContainText(original.text);
  await expect(previous.locator(".room-files")).toHaveCount(0);
  // При отзыве в видимой вкладке старая галерея ещё смонтирована.
  // История должна закрыть её даже без предварительного скрытия страницы.
  galleryRevoked = false;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect(previous.locator(".thumbnails img")).toHaveCount(10);
  await thumb.click();
  await expect(gallery.locator(".original")).toBeVisible();
  galleryRevoked = true;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect(gallery).toHaveCount(0);
  await expect(previous.locator(".room-files")).toHaveCount(0);
  await expect(previous).toContainText(original.text);
  await modal.locator('input[type="file"]').setInputFiles(
    Array.from({ length: 11 }, (_, i) => ({
      name: String(i) + ".png",
      mimeType: "image/png",
      buffer: Buffer.from([1]),
    })),
  );
  await expect(modal).toContainText("до 10 изображений");
  await previous.getByText("Ответить").click();
  const text = modal.getByRole("textbox");
  await text.fill("Обсуждаем @текст");
  await button("Отправить").click();
  await button("Повторить отправку").click();
  await expect(text).toHaveValue("");
  expect(sent).toHaveLength(4);
  expect(new Set(sent.map((item) => item.key)).size).toBe(1);
  expect(sent[0]?.key).toBeTruthy();
  for (const item of sent)
    expect(item.payload).toEqual({
      text: "Обсуждаем @текст",
      replyRef: original.ref,
      mentions: [],
    });
  await modal
    .locator('[data-message="message_ai"]')
    .getByText("Ответить")
    .click();
  await text.fill("Сверьте @коо");
  await button("@" + bot.name).click();
  await button("Упомянуть ИИ-сотрудника").click();
  await button("@" + second.name).click();
  await checkWidth();
  await button("Отправить").click();
  await expect(text).toHaveValue("");
  expect(sent[4]?.payload).toEqual({
    text: "Сверьте",
    replyRef: answer.ref,
    mentions: [bot.ref, second.ref],
  });
  const parallel = modal.locator('article[data-message^="pending_"]');
  await expect(parallel).toHaveCount(2);
  for (const author of [bot, second]) {
    const row = parallel.filter({ hasText: author.name });
    await expect(row).toContainText("Выполняется");
    await expect(row.locator(".respond")).toBeDisabled();
    await expect(row.locator(".quoted")).toContainText("Сверьте");
    const result = messages.find(
      (item) => item.ref === "pending_" + author.ref,
    );
    if (!result) throw new Error("Missing agent message");
    result.state = "SUCCEEDED";
    result.text = "Ответ " + author.name;
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await expect(row).toContainText(result.text);
    await expect(row.locator(".respond")).toBeEnabled();
  }
  await page.reload();
  await expect(parallel).toHaveCount(2);
  await expect(modal.locator('[data-message="message_5"]')).toBeVisible();
  expect(sent).toHaveLength(5);
  await text.fill("Проверим вместе");
  await page.evaluate(() => {
    Object.defineProperty(document, "hidden", {
      value: true,
      configurable: true,
    });
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(modal.locator("article")).toHaveCount(0);
  messages.unshift({
    ...original,
    ref: "peer_new",
    text: "Новое сообщение от коллеги",
    artifacts: [
      "artifact_pic_hidden",
      "artifact_pic_late1",
      "artifact_pic_late2",
      "artifact_pic_late3",
    ],
  });
  await page.evaluate(() => {
    Reflect.deleteProperty(document, "hidden");
    document.dispatchEvent(new Event("visibilitychange"));
  });
  await expect(text).toHaveValue("Проверим вместе");
  await expect(modal.getByText("Новое сообщение от коллеги")).toBeVisible();
  await expect(modal.getByText("Файл недоступен")).toBeVisible();
  await expect(modal.getByText(/artifact_pic_hidden/)).toHaveCount(0);
  // До окончания проверки не показываем временную кнопку с длинным именем файла.
  try {
    await expect.poll(() => previewRequested).toBe(true);
    await expect(
      modal.locator('[data-message="peer_new"] .attachment'),
    ).toHaveCount(0, { timeout: 1000 });
  } finally {
    continuePreview();
  }
  // Возврат в беседу должен оставить последнюю реплику видимой и после загрузки изображений.
  await expect(
    modal.locator('[data-message="peer_new"] .thumbnails img'),
  ).toHaveCount(3);
  await expect
    .poll(() =>
      modal
        .locator(".feed")
        .evaluate((log) =>
          Math.abs(log.scrollHeight - log.clientHeight - log.scrollTop),
        ),
    )
    .toBeLessThanOrEqual(2);
  await modal.locator('input[type="file"]').setInputFiles({
    name: "лист.png",
    mimeType: "image/png",
    buffer: Buffer.from([1]),
  });
  await button("Отправить").click();
  await expect(text).toHaveValue("");
  expect(sent[5]?.payload).toEqual({
    text: "Проверим вместе",
    mentions: [],
    attachmentSetRef: "aset_gallery",
  });
  await expect(modal.locator('[data-message="message_6"] img')).toHaveCount(1);
  // Догружаем историю обычной прокруткой, без перехода по цитате.
  // В уже показанной части есть миниатюры, их карточки обновятся с новой страницей.
  const previewsBeforePaging = previews;
  archive = [
    ...messages,
    { ...original, artifacts: [] },
    ...Array.from({ length: 48 - messages.length - 1 }, (_, index) => ({
      ...original,
      ref: "archived_" + String(index),
      artifacts: [],
      text: "Запись " + String(index),
    })),
  ];
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  const feed = modal.locator(".feed");
  const rows = feed.locator("article[data-message]");
  await expect(rows).toHaveCount(30);
  const position = await feed.evaluate((log) => {
    log.scrollTop = 64;
    const row = log.querySelector<HTMLElement>("article[data-message]");
    if (!row) throw new Error("Missing first row");
    return {
      ref: row.dataset.message,
      offset: row.getBoundingClientRect().top - log.getBoundingClientRect().top,
    };
  });
  await expect(rows).toHaveCount(archive.length);
  await expect(feed.locator(".scroll-loader")).toHaveCount(0);
  expect(
    await rows.evaluateAll((elements) =>
      elements.map((row) => row.getAttribute("data-message")),
    ),
  ).toEqual(archive.map((row) => row.ref).reverse());
  const offset = await feed.evaluate((log, ref) => {
    const row = Array.from(
      log.querySelectorAll<HTMLElement>("article[data-message]"),
    ).find((item) => item.dataset.message === ref);
    if (!row) throw new Error("Reading position was lost");
    return row.getBoundingClientRect().top - log.getBoundingClientRect().top;
  }, position.ref);
  expect(Math.abs(offset - position.offset)).toBeLessThanOrEqual(2);
  expect(previews).toBe(previewsBeforePaging);
  // В ответе сотрудника больше изображений, чем мест в галерее.
  answer.artifacts = Array.from(
    { length: 11 },
    (_, i) => "artifact_pic_output_" + String(i),
  );
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  const output = modal.locator('[data-message="message_ai"]');
  await expect(output.locator(".thumbnails img")).toHaveCount(10);
  await expect(output.locator(".attachment")).toContainText(
    "artifact_pic_output_10",
  );
  await checkWidth();

  // Отложенный ответ из другого сообщения не должен перекрыть второй выбор.
  pauseOpening = true;
  const completed = page.waitForResponse(
    (r) =>
      r.url().includes("/artifact_pic_upload/") && r.url().includes("/content"),
  );
  try {
    await modal
      .locator('[data-message="message_6"] .thumbnails button')
      .click();
    await expect.poll(() => opening).toBe(true);
    await output.locator(".thumbnails button").first().click();
    await expect(gallery.locator(".original")).toHaveAttribute(
      "alt",
      /^artifact_pic_output_0/,
    );
  } finally {
    releaseOpening();
  }
  await (await completed).finished();
  await page.keyboard.press("ArrowRight");
  await expect(gallery.locator(".original")).toHaveAttribute(
    "alt",
    /^artifact_pic_output_1/,
  );
  await expect(page.locator(".original")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await expect(page.locator(".original")).toHaveCount(0);
  await button("Состав беседы").click();
  await modal.getByRole("checkbox", { name: peer.name }).uncheck();
  await button("Сохранить").click();
  await expect(modal.getByText(/Участники · 1/)).toBeVisible();
  removed = true;
  await page.evaluate(() =>
    document.dispatchEvent(new Event("visibilitychange")),
  );
  await expect(modal).toContainText("Беседа недоступна");
  await expect(modal.locator("article,textarea,img")).toHaveCount(0);
  expect(unexpected).toEqual([]);
}

// Первый отказ относится только к запуску сотрудника. Второй закрывает
// саму беседу. Пока ответ о членстве задержан, нельзя показывать историю.
export async function chatRoomSendDenial(
  page: Page,
  status: 403 | 404,
  agent: Agent,
  userRef: string,
) {
  const unexpected: string[] = [];
  const { projectRef } = agent;
  const room: ChatRoom = {
    ref: "room_access_check",
    title: "Рабочая группа",
    projectRef,
    version: 1,
    users: [{ ref: userRef, name: "Автор" }],
    agents: [{ ref: agent.ref, name: agent.name }],
    launchableAgentRefs: [agent.ref],
    canManage: false,
  };
  const answer: ChatRoomMessage = {
    ref: "message_assignment",
    text: "Предварительный результат",
    fromAgent: true,
    authorRef: agent.ref,
    authorName: agent.name,
    state: "SUCCEEDED",
    occurredAt: "2026-12-01T10:01:00Z",
    replyRef: "",
    mentions: [],
    artifacts: [],
  };
  const history = [answer];
  const draft = "Проверьте приложение";
  const file = "приложение.png";
  const sent: { body: SendChatRoomMessageInput; key: string }[] = [];
  const denied = {
    status,
    json: {
      status,
      code: status === 403 ? "FORBIDDEN" : "NOT_FOUND",
      retryable: false,
    },
  };
  const endpoint = "/chat/rooms/" + room.ref;
  let checking = false;
  let release!: () => void;
  const resume = new Promise<void>((resolve) => {
    release = resolve;
  });
  let roomDenied = false;
  page.on("pageerror", (error) => unexpected.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error" && !message.text().includes(String(status)))
      unexpected.push(message.text());
  });
  await page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname.slice("/api/v1".length);
    if (path === endpoint && request.method() === "GET") {
      if (roomDenied) return route.fulfill(denied);
      if (sent.length === 1) {
        checking = true;
        await resume;
      }
      return route.fulfill({
        json: { room, items: history.map(pinned), nextCursor: "" },
      });
    }
    if (path === endpoint + "/messages" && request.method() === "POST") {
      expect(request.headers()["if-match"]).toBe('"1"');
      const body = request.postDataJSON() as SendChatRoomMessageInput;
      const key = request.headers()["idempotency-key"] ?? "";
      sent.push({ body, key });
      if (sent.length === 1) {
        room.launchableAgentRefs = [];
        return route.fulfill(denied);
      }
      if (sent.length === 2) {
        expect(body).toEqual({
          text: draft,
          mentions: [],
          attachmentSetRef: "aset_gallery",
        });
        history.unshift({
          ...answer,
          ref: "message_plain",
          fromAgent: false,
          authorRef: userRef,
          authorName: "Автор",
          text: draft,
          state: "SENT",
          artifacts: ["artifact_pic_upload"],
        });
        return route.fulfill({ json: { ref: "message_plain" } });
      }
      roomDenied = true;
      return route.fulfill(denied);
    }
    if (path === "/artifacts/artifact_pic_upload") {
      // История закрепляет rev_fixture. Поздняя редакция видна только
      // в карточке и не должна подменять снимок из сообщения.
      return route.fulfill({
        json: {
          ref: "artifact_pic_upload",
          projectRef,
          fileName: "другая-редакция.png",
          currentRevisionRef: "rev_later",
          previewAvailable: true,
          nextActions: ["DOWNLOAD"],
          mediaType: "image/png",
        },
      });
    }
    if (path.startsWith("/artifacts/artifact_pic_upload/")) {
      unexpected.push("Запрошено содержимое другой редакции");
      return route.fulfill(denied);
    }
    return route.fallback();
  });
  const uploads = await installRoomUpload(page, projectRef);
  await page.setViewportSize(
    status === 403 ? { width: 1440, height: 900 } : { width: 390, height: 844 },
  );
  await page.goto("/projects/" + projectRef + "/runs?chatRoom=" + room.ref);
  const modal = page.getByRole("dialog").first();
  const compose = modal.locator(".compose");
  const input = compose.locator("textarea");
  const row = modal.locator('[data-message="message_assignment"]');
  const respond = row.locator(".respond");
  const mention = compose.getByRole("button", {
    name: "Упомянуть ИИ-сотрудника",
  });
  const option = compose.locator(".mention-options button");
  const submit = compose.locator('button[type="submit"]');
  await respond.click();
  await input.fill(draft);
  await mention.click();
  await expect(option).toHaveText("@" + agent.name);
  await option.click();
  await compose.locator('input[type="file"]').setInputFiles({
    name: file,
    mimeType: "image/png",
    buffer: Buffer.from([1]),
  });
  try {
    await submit.click();
    await expect.poll(() => checking).toBe(true);
    await expect(row).toHaveCount(0);
    await expect(modal.locator(".feed,.roster")).toHaveCount(0);
    await expect(input).toBeAttached();
    await expect(input).toBeHidden();
  } finally {
    release();
  }
  expect(sent[0]?.body).toEqual({
    text: draft,
    mentions: [agent.ref],
    replyRef: answer.ref,
    attachmentSetRef: "aset_gallery",
  });
  await expect(row).toContainText(answer.text);
  await expect(respond).toBeDisabled();
  await expect(respond).toContainText("нельзя поручить задачу");
  await expect(input).toHaveValue(draft);
  await expect(compose.getByText(file, { exact: true })).toBeVisible();
  await expect(compose.locator(".problem-notice")).toBeVisible();
  await expect(compose.locator(".quote")).toContainText(answer.text);
  await expect(submit).toBeDisabled();
  await input.press("Control+Enter");
  await expect(compose.locator(".audience")).toContainText("Не все сотрудники");
  expect(sent).toHaveLength(1);
  // Снимаем оба способа адресации явно. Одного снятия недостаточно.
  await compose
    .locator(".picks button")
    .filter({ hasText: "@" + agent.name })
    .click();
  await expect(submit).toBeDisabled();
  await compose
    .locator(".quote")
    .getByRole("button", { name: "Отмена" })
    .click();
  await mention.click();
  await expect(option).toBeDisabled();
  await expect(option).toContainText("нельзя поручить задачу");
  await mention.click();
  await expect(compose.locator(".audience")).toContainText("без запуска ИИ");
  await expect(input).toHaveValue(draft);
  await submit.click();
  const plain = modal.locator('[data-message="message_plain"]');
  await expect(plain).toContainText(draft);
  await expect(plain).toContainText("Файл недоступен");
  await expect(plain.locator("img,.attachment")).toHaveCount(0);
  await expect(plain).not.toContainText("другая-редакция.png");
  await expect(input).toHaveValue("");
  expect(uploads).toEqual({ uploads: 1, finalized: 1 });
  expect(sent).toHaveLength(2);
  expect(sent[0]?.key).toBeTruthy();
  expect(sent[1]?.key).toBeTruthy();
  expect(sent[1]?.key).not.toBe(sent[0]?.key);
  await input.fill("Проверка доступа к беседе");
  await submit.click();
  await expect(modal).toContainText("Беседа недоступна");
  await expect(modal.locator("article,textarea,.compose,.roster")).toHaveCount(
    0,
  );
  expect(roomDenied).toBe(true);
  expect(sent).toHaveLength(3);
  expect(unexpected).toEqual([]);
}
