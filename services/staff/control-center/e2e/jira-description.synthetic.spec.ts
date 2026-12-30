import { expect, test } from "@playwright/test";
import type { OwnerGate } from "../src/shared/api/generated/openapi/types.gen";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import { syntheticCatalogRun } from "./fixtures/catalog-run";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

for (const width of [390, 1280]) {
  test(`Jira Server/DC показывает точное описание и сохраняет одно решение при ширине ${String(width)}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await installSyntheticCsrf(page.context(), "j");
    const failures: string[] = [];
    const submissions: unknown[] = [];
    page.on("pageerror", (error) => failures.push(error.message));
    const before = "Старая строка. ".repeat(42) + "До согласования";
    const after = [
      "h2. Памятка",
      "||Имя||Формат||",
      "|ID|Строка|",
      "* [Пример|https://example.invalid]",
      "Время UTC. ".repeat(55) + "Конец памятки",
    ].join("\n");
    const gate: OwnerGate = {
      ref: "gate_addressed",
      version: 2,
      scopeKind: "PROJECT",
      organizationRef: "org_synthetic",
      projectRef: "project_navigation",
      runRef: "run_navigation",
      nodeRef: "node_navigation",
      title: "Описание задачи",
      contextSummary: "Изменить описание",
      consequencesSummary: "Заменить одно поле",
      requestedBy: { ref: "user_navigation", displayName: "Координатор" },
      state: "OPEN",
      openedAt: "2026-12-30T00:00:00Z",
      nextActions: ["RESOLVE_GATE"],
      allowedDecisions: ["APPROVE", "REJECT"],
      decisionConsequences: [
        {
          decision: "APPROVE",
          safeSummary: "i18n:GATE_CONSEQUENCE_EXTERNAL_EFFECT",
          executesExternalEffect: true,
          terminalForRun: false,
        },
        {
          decision: "REJECT",
          safeSummary: "i18n:GATE_CONSEQUENCE_REJECT_EFFECT",
          executesExternalEffect: false,
          terminalForRun: false,
        },
      ],
      integrationIntent: {
        definitionKey: "jira-server-dc",
        operation: "jira.issue.description.update",
        capabilityKey: "jira.issue.description.update",
        connectionName: "Тестовый проект Jira",
        connectionRef: "connection_jira",
        effectKey: `eff_${"c".repeat(32)}`,
        resourceScope: {
          kind: "JIRA_PROJECT",
          values: { project_key: "DEMO" },
          digest: "a".repeat(64),
        },
        effectPreview: {
          risk: "WRITE",
          approvalPolicy: "HUMAN_EACH_EFFECT",
          contentComplete: true,
          approvalAvailable: true,
          fields: Object.entries({
            issue_key: "DEMO-1",
            issue_id: "123",
            source_receipt_ref: "efr_source",
            updated: "2026-12-30T11:00:00.000+0400",
            description_sha256: "b".repeat(64),
            current_description: before,
            description_wiki: after,
          }).map(([key, value]) => ({
            key,
            value,
            type: "STRING",
            bytes: new TextEncoder().encode(value).length,
            required: true,
            important: true,
            truncated: false,
            opaque: false,
            format:
              key === "current_description" || key === "description_wiki"
                ? "CODE"
                : "SHORT_TEXT",
          })),
        },
      },
    };
    const path = "/api/v1/owner-gates";
    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname === `${path}/${gate.ref}/resolution`) {
        submissions.push(request.postDataJSON());
        expect(request.headers()["if-match"]).toBe('"2"');
        expect(request.headers()["idempotency-key"]).toBeTruthy();
        expect(request.headers()["x-csrf-token"]).toBe("j".repeat(43));
        gate.state = "APPROVED";
        gate.decision = "APPROVE";
        gate.nextActions = [];
        gate.version++;
        gate.decidedAt = "2026-12-30T01:00:00Z";
        await route.fulfill({
          json: {
            gate,
            run: {
              ...syntheticCatalogRun(0, gate.projectRef ?? ""),
              ref: gate.runRef,
              rootRunRef: gate.runRef,
              state: "RUNNING",
            },
            graph: {
              runRef: gate.runRef,
              revision: 2,
              sequence: 2,
              nodes: [],
              edges: [],
            },
          },
        });
      } else if (url.pathname === `${path}/${gate.ref}`) {
        await route.fulfill({ json: gate });
      } else if (url.pathname === "/api/v1/projects/project_navigation") {
        await route.fulfill({
          json: {
            ref: gate.projectRef,
            version: 1,
            name: "Проверка Jira",
            lifecycle: "ACTIVE",
            nextActions: [],
          },
        });
      } else if (
        [
          path,
          "/api/v1/projects",
          "/api/v1/runs",
          "/api/v1/audit-events",
        ].includes(url.pathname)
      ) {
        const items =
          url.pathname === path &&
          url.searchParams.getAll("states").includes(gate.state)
            ? [gate]
            : [];
        await route.fulfill({
          json: { items, total: items.length, nextPageToken: "" },
        });
      } else if (url.pathname.startsWith("/api/")) {
        failures.push(url.pathname);
        await route.abort();
      } else await forwardSyntheticStaticRequest(route);
    });
    await page.goto(
      "/e2e/fixtures/gate-navigation.html?projectRef=project_navigation",
    );
    const panel = page.locator(".decision-detail");
    const preview = panel.locator(".decision-integration-intent");
    await expect(preview).toContainText("DEMO-1");
    const blocks = preview.locator("pre:visible code");
    await expect(blocks).toHaveCount(2);
    expect(await blocks.allTextContents()).toEqual([before, after]);
    await expect(
      preview.locator('a[href^="https://example.invalid"]'),
    ).toHaveCount(0);
    const approve = panel
      .locator(".decision-actions--quick")
      .getByRole("button", { name: "Одобрить", exact: true });
    await approve.click();
    await expect.poll(() => submissions.length).toBe(1);
    await expect(approve).toHaveCount(0);
    await page.reload();
    await expect(preview).toContainText("DEMO-1");
    await expect(approve).toHaveCount(0);
    expect(submissions).toEqual([{ decision: "APPROVE" }]);
    expect(failures).toEqual([]);
  });
}
