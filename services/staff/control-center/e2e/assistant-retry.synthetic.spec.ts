import { createHash } from "node:crypto";
import { expect, test, type Page } from "@playwright/test";
import type {
  AssistantConversation,
  Run,
  RunEvent,
} from "../src/shared/api/generated/openapi/types.gen";
import {
  AssistantRetryNetwork,
  failedRunRef,
  firstConversationRef,
  retriedRunRef,
} from "./fixtures/assistant-retry.network";

interface Diagnostic {
  initialized: boolean;
  route: string;
  state: string;
  runState: Record<string, { state: string }>;
  runLoading: Record<string, boolean>;
  selectedRef?: string;
  conversations: AssistantConversation[];
  runs: Record<string, Run>;
  artifacts: Record<string, unknown>;
}
async function diagnostic(page: Page): Promise<Diagnostic> {
  return JSON.parse(
    (await page.getByTestId("retry-state").textContent()) ?? "{}",
  ) as Diagnostic;
}
async function openAssistant(page: Page, locale: "ru" | "en"): Promise<void> {
  await page
    .getByRole("button", {
      name: locale === "ru" ? "Открыть Kodex" : "Open Kodex",
      exact: true,
    })
    .click();
  await expect(page.locator("#assistant-workspace")).toBeVisible();
  if ((await diagnostic(page)).selectedRef !== firstConversationRef) {
    const entry = page.locator(
      `.assistant-conversation-entry[data-conversation-ref="${firstConversationRef}"] .assistant-conversation-entry__select`,
    );
    if (!(await entry.isVisible()))
      await page
        .getByRole("button", {
          name: locale === "ru" ? "История диалогов" : "Conversation history",
          exact: true,
        })
        .click();
    await entry.click();
  }
}

for (const scope of ["SYSTEM", "PROJECT"] as const)
  test(`Запрашивает сохранённый модельный вход помощника только в режиме отладки ${scope}`, async ({
    page,
  }) => {
    const network = new AssistantRetryNetwork(scope);
    const workspace = network.runs.get(failedRunRef);
    const turn = network.conversations.get(firstConversationRef)?.turns[0];
    const node = workspace?.graph.nodes[0];
    if (!workspace || !turn || !node)
      throw new Error("Synthetic diagnostic execution is missing");
    node.turnRef = turn.ref;
    workspace.graph.sequence = workspace.run.lastEventSequence = 1;

    const requestRef = `request_${"a".repeat(48)}`;
    const event: RunEvent = {
      ref: "ev_diagnostic_fixture",
      runRef: failedRunRef,
      sequence: 1,
      type: "TURN_PROGRESS",
      messageKind: "STATE",
      summary: "i18n:MODEL_MEASUREMENT_RECORDED",
      occurredAt: turn.createdAt,
      graphRevision: workspace.run.graphRevision,
      run: workspace.run,
      execution: {
        runRef: failedRunRef,
        sessionRef: workspace.run.sessionRef,
        nodeRef: node.ref,
        turnRef: turn.ref,
        turnNumber: turn.sequence,
        attempt: workspace.run.attempt,
      },
    };
    const protectedReads: string[] = [];
    const historyReads: boolean[] = [];
    await network.install(page);
    await page.route(`**/runs/${failedRunRef}/events?*`, (route) => {
      const debug = new URL(route.request().url()).searchParams.has("debug");
      historyReads.push(debug);
      const measured: RunEvent = {
        ...event,
        modelMeasurement: {
          ref: requestRef,
          source: "HTTP_REQUEST",
          phase: "NORMAL",
          outcome: "COMPLETED",
          completeness: "UNKNOWN",
        },
      };
      return route.fulfill({
        json: { items: [debug ? measured : event], complete: true },
      });
    });
    await page.route(`**/runs/${failedRunRef}/model-inputs?*`, (route) => {
      const query = new URL(route.request().url()).searchParams;
      expect(query.get("requestRef")).toBe(requestRef);
      const formed = query.get("formed") === "true";
      const marker = formed
        ? "Синтетический шаблон"
        : "Синтетический вход модели";
      protectedReads.push(marker);
      const bytes = Buffer.from(JSON.stringify({ diagnostic: marker }));
      return route.fulfill({
        json: {
          selected: {
            requestRef,
            sessionRef: workspace.run.sessionRef,
            turnRef: turn.ref,
            runtimeRevisionRef: "rr_fixture",
            phase: "NORMAL",
            kind: "primary",
            status: "CAPTURED",
            occurredAt: turn.createdAt,
            provider: "fixture",
            model: "fixture-model",
            partCount: 1,
            totalBytes: bytes.length,
            sha256: createHash("sha256").update(bytes).digest("hex"),
          },
          partIndex: 0,
          part: bytes.toString("base64"),
        },
      });
    });
    await page.goto(
      `/e2e/fixtures/assistant-retry.html?scope=${scope}&locale=ru`,
    );
    await expect.poll(async () => (await diagnostic(page)).state).toBe("live");
    await openAssistant(page, "ru");
    await expect.poll(() => historyReads.length).toBeGreaterThan(0);
    expect(historyReads).not.toContain(true);
    expect(protectedReads).toEqual([]);

    const debug = page.getByRole("button", { name: "Режим отладки" });
    await expect(debug).toHaveAttribute("aria-pressed", "false");
    await debug.press("Space");
    await expect(debug).toHaveAttribute("aria-pressed", "true");
    await expect.poll(() => historyReads).toContain(true);
    await page
      .getByRole("button", { name: "Вход модели", exact: true })
      .last()
      .click();
    const inspector = page.getByRole("dialog", { name: "Вход модели" });
    await inspector
      .getByRole("checkbox", { name: "Полный безопасный JSON" })
      .check();
    await expect(
      inspector.getByText("Синтетический вход модели"),
    ).toBeVisible();
    await inspector.getByRole("button", { name: "Сформировано Kodex" }).click();
    await expect(inspector.getByText("Синтетический шаблон")).toBeVisible();
    await page.keyboard.press("Escape");
    await debug.click();
    await expect(debug).toHaveAttribute("aria-pressed", "false");
    await expect(page.getByRole("button", { name: "Вход модели" })).toHaveCount(
      0,
    );
    expect(protectedReads).toEqual([
      "Синтетический вход модели",
      "Синтетический шаблон",
    ]);
    expect(network.unexpected).toEqual([]);
  });

for (const scope of ["SYSTEM", "PROJECT"] as const)
  for (const [width, locale] of [
    [1440, "ru"],
    [390, "en"],
  ] as const)
    test(`retry exact ${scope} ${String(width)} ${locale}: OCC→fresh read→lost ACK→same-chat/rejoin`, async ({
      page,
    }, testInfo) => {
      await page.setViewportSize({ width, height: 1000 });
      const errors: string[] = [];
      page.on("pageerror", (error) => errors.push(error.message));
      page.on("console", (message) => {
        // Единственные ожидаемые ошибки transport — проверяемый OCC и потеря ACK.
        if (
          ["warning", "error"].includes(message.type()) &&
          !/status of (412|503)/.test(message.text())
        )
          errors.push(message.text());
      });
      const network = new AssistantRetryNetwork(scope);
      await network.install(page);
      await page.goto(
        `/e2e/fixtures/assistant-retry.html?scope=${scope}&locale=${locale}`,
      );
      await expect
        .poll(async () => (await diagnostic(page)).state)
        .toBe("live");
      await openAssistant(page, locale);
      if (scope === "SYSTEM")
        await expect
          .poll(() => network.systemAttachmentChecks)
          .toBeGreaterThan(0);
      await expect(
        page.locator("#assistant-workspace .attachment-composer"),
      ).toHaveCount(0);
      const before = await diagnostic(page);
      const neighbors = before.conversations.filter(
        (value) => value.ref !== firstConversationRef,
      );
      expect(neighbors).toHaveLength(9);
      const first = before.conversations.find(
        (value) => value.ref === firstConversationRef,
      );
      expect(first?.assistantScope).toBe(scope);
      await page.screenshot({
        path: testInfo.outputPath(
          `assistant-turn-link-${scope}-${String(width)}-${locale}.png`,
        ),
        fullPage: true,
      });
      const openRun = page.locator(
        '.assistant-message[data-turn-sequence="1"] .assistant-message__run-link',
      );
      await expect(openRun).toHaveAttribute(
        "href",
        scope === "PROJECT"
          ? `/projects/prj_retry_fixture/runs/${failedRunRef}`
          : `/runs/${failedRunRef}`,
      );
      await openRun.click();
      await expect
        .poll(async () => (await diagnostic(page)).route)
        .toContain(failedRunRef);
      const retry = page.getByRole("button", {
        name: locale === "ru" ? "Повторить попытку" : "Retry attempt",
        exact: true,
      });
      await expect(retry).toBeVisible();
      await expect
        .poll(async () => Object.keys((await diagnostic(page)).artifacts))
        .toContain("art_retry_child");
      await expect
        .poll(
          async () => (await diagnostic(page)).runState[failedRunRef]?.state,
        )
        .toBe("live");
      await expect
        .poll(async () => (await diagnostic(page)).runLoading[failedRunRef])
        .toBe(false);
      const beforeConflict = structuredClone([
        ...network.conversations.values(),
      ]);
      network.staleVersion();
      await retry.click();
      await expect.poll(() => network.commands.length).toBe(3);
      await expect(retry).toBeEnabled();
      expect(network.commands[0]).toMatchObject({
        runRef: failedRunRef,
        version: '"1"',
        status: 412,
      });
      expect(network.commands.map((value) => value.status)).toEqual([
        412, 412, 412,
      ]);
      expect(
        new Set(network.commands.map((value) => value.idempotencyKey)).size,
      ).toBe(1);
      expect([...network.conversations.values()]).toEqual(beforeConflict);
      expect(network.runs.has(retriedRunRef)).toBe(false);
      await page.reload();
      await expect
        .poll(async () => (await diagnostic(page)).state)
        .toBe("live");
      await openAssistant(page, locale);
      await page
        .locator(
          '.assistant-message[data-turn-sequence="1"] .assistant-message__run-link',
        )
        .click();
      await expect(retry).toBeVisible();
      network.loseAcknowledgement = true;
      await retry.click();
      await expect
        .poll(async () => (await diagnostic(page)).route)
        .toContain(retriedRunRef);
      expect(network.commands.map((value) => value.status)).toEqual([
        412, 412, 412, 503, 200,
      ]);
      expect(network.commands[3]?.version).toBe('"2"');
      expect(network.commands[4]?.version).toBe('"2"');
      expect(network.commands[3]?.idempotencyKey).toBe(
        network.commands[4]?.idempotencyKey,
      );
      expect(network.commands[0]?.idempotencyKey).not.toBe(
        network.commands[3]?.idempotencyKey,
      );
      const afterRun = (await diagnostic(page)).runs[retriedRunRef];
      expect(afterRun).toMatchObject({
        ref: retriedRunRef,
        sessionRef: "ses_retry_fixture",
        attempt: 2,
        retryOfRunRef: failedRunRef,
      });
      await expect(page.locator('[data-edge-type="RETRY_OF"]')).toHaveCount(1);
      await expect
        .poll(
          async () =>
            (await diagnostic(page)).conversations
              .find((value) => value.ref === firstConversationRef)
              ?.turns.at(-1)?.runRef,
        )
        .toBe(retriedRunRef);
      const after = await diagnostic(page);
      expect(
        after.conversations.filter(
          (value) => value.ref !== firstConversationRef,
        ),
      ).toEqual(neighbors);
      const retriedConversation = after.conversations.find(
        (value) => value.ref === firstConversationRef,
      );
      expect(retriedConversation?.assistantRef).toBe(first?.assistantRef);
      expect(retriedConversation?.assistantProfileRef).toBe(
        first?.assistantProfileRef,
      );
      expect(retriedConversation?.projectRef).toBe(first?.projectRef);
      expect(retriedConversation?.turns).toHaveLength(2);
      const resumes = network.resumes.length;
      await network.restart();
      await expect.poll(() => network.resumes.length).toBeGreaterThan(resumes);
      await expect
        .poll(async () => (await diagnostic(page)).state)
        .toBe("live");
      await expect
        .poll(
          async () => (await diagnostic(page)).runs[retriedRunRef]?.sessionRef,
        )
        .toBe("ses_retry_fixture");
      const rejoined = await diagnostic(page);
      await expect
        .poll(async () => Object.keys((await diagnostic(page)).artifacts))
        .toContain("art_retry_child");
      const graphPanel = page.locator("#run-graph-panel");
      await expect(graphPanel).toBeVisible();
      await expect(graphPanel.locator(".graph-viewport")).toBeVisible();
      await expect(graphPanel.locator(".run-node")).toHaveCount(2);
      await expect(
        graphPanel.locator('[data-edge-type="RETRY_OF"]'),
      ).toHaveCount(1);
      await expect(page.locator(".run-node__kind")).toHaveText([
        locale === "ru" ? "Помощник Kodex" : "Kodex assistant",
        locale === "ru" ? "Помощник Kodex" : "Kodex assistant",
      ]);
      const legend = graphPanel.locator(".graph-legend");
      await expect(legend).toBeVisible();
      const legendToggle = legend.getByRole("button", {
        name: locale === "ru" ? "связи графа" : "graph connections",
        exact: true,
      });
      if (await legendToggle.isVisible()) {
        await legendToggle.click();
        await expect(legendToggle).toHaveAttribute("aria-expanded", "true");
      }
      await expect(legend.locator(".graph-legend__states")).toBeVisible();
      await expect(legend.locator(".graph-legend__states")).toContainText(
        locale === "ru" ? "Помощник Kodex" : "Kodex assistant",
      );
      await expect(page.locator(".run-node__role").first()).toHaveAttribute(
        "title",
        locale === "ru" ? "Помощник Kodex" : "Kodex assistant",
      );
      expect(
        rejoined.conversations.filter(
          (value) => value.ref !== firstConversationRef,
        ),
      ).toEqual(neighbors);
      expect(rejoined.runs[retriedRunRef]?.sessionRef).toBe(
        "ses_retry_fixture",
      );
      expect(network.unexpected).toEqual([]);
      expect(network.reads).toContain(retriedRunRef);
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth > innerWidth,
      );
      expect(overflow).toBe(false);
      await graphPanel
        .getByRole("button", {
          name: locale === "ru" ? "Весь граф" : "Whole graph",
          exact: true,
        })
        .click();
      await expect
        .poll(() =>
          page.locator(".run-node").evaluateAll((nodes) => {
            const canvas = document
              .querySelector("#run-graph-panel")
              ?.getBoundingClientRect();
            return (
              !!canvas &&
              nodes.length === 2 &&
              nodes.every((node) => {
                const bounds = node.getBoundingClientRect();
                return (
                  bounds.left >= canvas.left &&
                  bounds.right <= canvas.right &&
                  bounds.top >= canvas.top &&
                  bounds.bottom <= canvas.bottom
                );
              })
            );
          }),
        )
        .toBe(true);
      await page.screenshot({
        path: testInfo.outputPath(
          `assistant-retry-${scope}-${String(width)}-${locale}.png`,
        ),
        fullPage: true,
      });
      expect(errors).toEqual([]);
    });
