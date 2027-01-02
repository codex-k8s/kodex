import { expect, test } from "@playwright/test";
import type { OwnerGate } from "../src/shared/api/generated/openapi/types.gen";
import { installSyntheticCsrf } from "./fixtures/browser-session";
import {
  forwardSyntheticStaticRequest,
  handleSyntheticRuntimeRequest,
} from "./synthetic-runtime-route";

for (const width of [390, 1280]) {
  test(`SRE видит коммит сборки и проверяет допуск до выкладки при ширине ${String(width)}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await installSyntheticCsrf(page.context(), "s");
    const failures: string[] = [];
    page.on("pageerror", (e) => failures.push(e.message));
    page.on("console", (m) => {
      if (m.type() === "error") failures.push(m.type());
    });
    const sha = "b".repeat(40);
    const digest = "sha256:" + "c".repeat(64);
    const admission = "d".repeat(64);
    const gate: OwnerGate = {
      ref: "gate_addressed",
      version: 2,
      scopeKind: "PROJECT",
      organizationRef: "org_synthetic",
      projectRef: "project_navigation",
      runRef: "run_navigation",
      nodeRef: "node_navigation",
      title: "Выпуск приложения",
      contextSummary: "Слитый коммит",
      consequencesSummary: "Действие над выбранным приложением",
      requestedBy: { ref: "user_navigation", displayName: "Сотрудник SRE" },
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
    };
    const path = "/api/v1/owner-gates";
    await page.route("**/*", async (route) => {
      const req = route.request(),
        url = new URL(req.url());
      if (await handleSyntheticRuntimeRequest(route, url, failures)) return;
      if (url.pathname.startsWith("/api/")) {
        if (req.method() !== "GET") failures.push("Попытка записи");
        if (url.pathname === path + "/" + gate.ref)
          return route.fulfill({ json: gate });
        if (url.pathname === "/api/v1/projects/project_navigation")
          return route.fulfill({
            json: {
              ref: gate.projectRef,
              version: 1,
              name: "Проверка выпуска",
              lifecycle: "ACTIVE",
              nextActions: [],
            },
          });
        if (
          ![
            path,
            "/api/v1/projects",
            "/api/v1/runs",
            "/api/v1/audit-events",
          ].includes(url.pathname)
        )
          failures.push(url.pathname);
        const items =
          url.pathname === path &&
          url.searchParams.getAll("states").includes("OPEN")
            ? [gate]
            : [];
        return route.fulfill({
          json: { items, total: items.length, nextPageToken: "" },
        });
      }
      await forwardSyntheticStaticRequest(route);
    });
    for (const mode of ["build", "deploy", "incomplete"] as const) {
      const build = mode === "build";
      const operation = build ? "application.build" : "ssh.compose.deploy";
      const fields: Record<string, string> = build
        ? { merge_invocation_ref: "inv_merge", merged_sha: sha }
        : {
            inspect_invocation_ref: "inv_status",
            merged_sha: sha,
            tree_sha: "e".repeat(40),
            bundle_sha256: "f".repeat(64),
            runtime_image: digest,
          };
      if (mode === "deploy") fields.admission_sha256 = admission;
      gate.integrationIntent = {
        definitionKey: "ssh-compose",
        operation,
        capabilityKey: operation,
        connectionName: "Сервер приёмки",
        connectionRef: "connection_ssh",
        effectKey: "eff_" + "c".repeat(32),
        resourceScope: {
          kind: "SSH_TARGET",
          values: {
            project_ref: "project_navigation",
            owner: "example",
            repository: "journal",
            address: "192.0.2.1",
            user: "deployer",
            host_key: "ssh-ed25519 public-fixture",
            published_port: "8080",
            runtime_image: "APPLICATION",
            target_ref: "ssh_" + "a".repeat(32),
          },
          digest: "a".repeat(64),
        },
        effectPreview: {
          risk: build ? "SENSITIVE" : "WRITE",
          approvalPolicy: "HUMAN_EACH_EFFECT",
          contentComplete: true,
          approvalAvailable: true,
          fields: Object.entries(fields).map(([key, value]) => ({
            key,
            value,
            type: "STRING",
            bytes: value.length,
            truncated: false,
            opaque: false,
          })),
        },
      };
      await page.goto(
        "/e2e/fixtures/gate-navigation.html?projectRef=project_navigation",
      );
      const panel = page.locator(".decision-detail");
      const preview = panel.locator(".decision-integration-intent");
      await expect(preview).toContainText(sha);
      await expect(preview).toContainText("192.0.2.1");
      if (!build) await expect(preview).toContainText(digest);
      if (mode === "deploy") await expect(preview).toContainText(admission);
      const approve = panel
        .locator(".decision-actions--quick")
        .getByRole("button", { name: "Одобрить", exact: true });
      if (mode === "incomplete") {
        await expect(
          preview.locator(".decision-preview-warning").first(),
        ).toBeVisible();
        await expect(approve).not.toBeEnabled();
      } else await expect(approve).toBeEnabled();
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= window.innerWidth + 1,
        ),
      ).toBe(true);
    }
    expect(failures).toEqual([]);
  });
}
