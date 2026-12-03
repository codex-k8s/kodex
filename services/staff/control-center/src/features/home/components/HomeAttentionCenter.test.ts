import { readFileSync } from "node:fs";
import { renderToString } from "@vue/server-renderer";
import { createSSRApp, defineComponent, h } from "vue";

import { afterEach, describe, expect, it, vi } from "vitest";
import { i18n } from "@/app/i18n";
import type {
  OwnerGate,
  ProviderAccount,
  Run,
} from "@/shared/api/generated/openapi/types.gen";
import { normalizeProblem } from "@/shared/api/problem";
import {
  gateAttentionId,
  providerAttentionId,
  runAttentionId,
  useHomeAttentionReadState,
  type HomeAttentionScope,
} from "../attention-read";
import HomeAttentionCenter from "./HomeAttentionCenter.vue";

vi.mock("@/shared/locale", () => ({ currentLocale: () => "ru" }));

const source = readFileSync(
  new URL("./HomeAttentionCenter.vue", import.meta.url),
  "utf8",
);
const template = source.slice(
  source.indexOf("<template>"),
  source.indexOf("<style scoped>"),
);

const scope = { organizationRef: "org_fixture", userRef: "user_fixture" };

function renderAttention(
  props: InstanceType<typeof HomeAttentionCenter>["$props"],
) {
  const app = createSSRApp({ render: () => h(HomeAttentionCenter, props) });
  app.use(i18n);
  app.component(
    "RouterLink",
    defineComponent({
      setup:
        (_, { slots }) =>
        () =>
          h("a", slots.default?.()),
    }),
  );
  return renderToString(app);
}

function readState(
  identity: HomeAttentionScope | undefined,
  apply: (marks: ReturnType<typeof useHomeAttentionReadState>) => void,
) {
  return renderToString(
    createSSRApp({
      setup() {
        apply(useHomeAttentionReadState(() => identity));
        return () => null;
      },
    }),
  );
}

afterEach(() => vi.unstubAllGlobals());

describe("HomeAttentionCenter states", () => {
  it("разделяет решения и аварийные запуски", () => {
    expect(template).toContain('v-if="visibleGates.length"');
    expect(template).toContain('v-if="visibleFailedRuns.length"');
    expect(template).toContain("gate.contextSummary");
    expect(template).toContain("runListSummary(run)");
  });

  it("имеет отдельные loading, error и empty состояния", () => {
    expect(template).toContain('v-if="initialLoading"');
    expect(template).toContain('v-if="gatesProblem"');
    expect(template).toContain('v-if="runsProblem"');
    expect(template).toContain("tabTotal === 0");
  });

  it("показывает повтор подключения вместо вечной загрузки", async () => {
    const app = createSSRApp({
      render: () =>
        h(HomeAttentionCenter, {
          gates: [],
          failedRuns: [],
          providerAccounts: [],
          projects: [],
          gatesReady: false,
          runsReady: false,
          providerReady: false,
          gatesLoading: true,
          runsLoading: true,
          providerLoading: true,
          connectionProblem: normalizeProblem({
            status: 503,
            code: "UNAVAILABLE",
            retryable: true,
          }),
        }),
    });
    app.use(i18n);
    const html = await renderToString(app);
    expect(html).toContain('role="alert"');
    expect(html).toContain("Повторить");
    expect(html).not.toContain("home-attention__skeleton");
    expect(html).not.toContain("home-attention__empty");
  });

  it("показывает только подтверждённую потерю авторизации, без выдуманного срока", () => {
    expect(template).toContain('v-if="visibleProviderAccounts.length"');
    expect(template).toContain("account.state");
    expect(template).not.toContain("account.authorization?.expiresAt");
  });

  it("дозагружает предупреждения по cursor и оставляет явный retry ошибки", () => {
    expect(source).toContain("useAdaptiveCursorPageSize");
    expect(source).toContain("useCursorInfiniteScroll");
    expect(template).toContain('ref="providerSentinel"');
    expect(template).toContain("visibleLimit < tabTotal");
    expect(template).toContain("emit('retryMoreProviders', providerPageSize)");
  });

  it("оставляет не больше пяти компактных строк в viewport без пустого footer", () => {
    const bodyStyle = source.match(/\.home-attention__body \{([^}]+)\}/)?.[1];
    const itemStyle = source.match(/\.home-attention__item \{([^}]+)\}/)?.[1];
    const sentinelStyle = source.match(
      /\.home-attention__provider-sentinel \{([^}]+)\}/,
    )?.[1];
    expect(bodyStyle).toContain("max-height: min(420px, 55vh)");
    expect(bodyStyle).toContain("overflow-y: auto");
    expect(itemStyle).toContain("min-height: 84px");
    expect(sentinelStyle).toContain("padding: 0");
    expect(template).not.toContain("<footer");
    expect(source).not.toContain("setInterval");
  });

  it("ограничивает первый render пятью записями, сохраняя общий счётчик", async () => {
    const failedRuns = Array.from(
      { length: 15 },
      (_, index): Run => ({
        ref: `run_${String(index)}`,
        version: 1,
        rootRunRef: `run_${String(index)}`,
        sessionRef: `session_${String(index)}`,
        activitySummary: "Ошибка запуска",
        target: {
          type: "AGENT",
          ref: "agent_example",
          displayName: "Помощник",
          version: 1,
        },
        title: `Запуск ${String(index)}`,
        titleSource: "SERVER_DEFAULT",
        state: "FAILED",
        source: "CONTROL_CENTER",
        initiator: { ref: "owner", displayName: "Владелец" },
        attempt: 1,
        graphRevision: 1,
        lastEventSequence: 1,
        usage: {
          totalTokens: 0,
          inputTokens: 0,
          cachedInputTokens: 0,
          cacheWriteInputTokens: 0,
          outputTokens: 0,
          reasoningOutputTokens: 0,
          modelContextWindow: 0,
        },
        artifactRefs: [],
        gateRefs: [],
        nextActions: [],
        createdAt: "2026-10-04T11:00:00Z",
      }),
    );
    const html = await renderAttention({
      gates: [],
      failedRuns,
      providerAccounts: [],
      projects: [],
      gatesReady: true,
      runsReady: true,
      providerReady: true,
    });
    expect((html.match(/class="home-attention__item"/g) ?? []).length).toBe(5);
    expect(html).toMatch(/home-attention__count[^>]*>15</);
    expect(source).toContain("visibleLimit.value += 5");
    expect(source).toContain("max-height: min(420px, 55vh)");
    expect(source).toContain("overflow-y: auto");
    expect(html).toContain('tabindex="0"');
  });

  it("восстанавливает отметки после пересоздания экрана только для той же организации и пользователя", async () => {
    const data = new Map<string, string>();
    vi.stubGlobal("window", {
      localStorage: {
        getItem: (key: string) => data.get(key),
        setItem: (key: string, value: string) => data.set(key, value),
      },
    });
    const run = { ref: "shared_fixture", attempt: 1 } as Run;
    const gate = { ref: run.ref, state: "OPEN" } as OwnerGate;
    const provider = {
      ref: run.ref,
      version: 1,
      authorization: {
        ref: "authorization_fixture",
        method: "API_KEY",
        state: "AUTHORIZED",
      },
    } as ProviderAccount;
    await readState(scope, (marks) => {
      expect(marks.markRead(runAttentionId(run))).toBe(true);
      expect(marks.markRead(providerAttentionId(provider))).toBe(true);
      expect(marks.isRead(gateAttentionId(gate))).toBe(false);
    });
    await readState({ ...scope }, (marks) => {
      expect(marks.isRead(runAttentionId({ ...run, version: 2 }))).toBe(true);
      expect(marks.isRead(runAttentionId({ ...run, attempt: 2 }))).toBe(false);
      expect(
        marks.isRead(providerAttentionId({ ...provider, version: 2 })),
      ).toBe(true);
      expect(
        marks.isRead(
          providerAttentionId({
            ...provider,
            authorization: {
              ref: "next_authorization",
              method: "API_KEY",
              state: "AUTHORIZED",
            },
          }),
        ),
      ).toBe(false);
    });
    for (const otherScope of [
      { ...scope, userRef: "another_user" },
      { ...scope, organizationRef: "another_organization" },
      undefined,
    ]) {
      await readState(otherScope, (marks) => {
        expect(marks.isRead(runAttentionId(run))).toBe(false);
        expect(marks.isRead(providerAttentionId(provider))).toBe(false);
      });
    }
    await readState(scope, (marks) => {
      expect(marks.markRead(gateAttentionId(gate))).toBe(true);
    });
    const html = await renderAttention({
      readScope: scope,
      gates: [gate],
      failedRuns: [],
      providerAccounts: [],
      projects: [],
      gatesReady: true,
      runsReady: true,
      providerReady: true,
    });
    expect(html).toMatch(/home-attention__count[^>]*>0</);
    expect(html).toContain('class="home-attention__all"');
    expect(html).not.toContain('class="home-attention__item"');
    expect(gate.state).toBe("OPEN");
  });

  it("остаётся непрочитанным при отказе браузера записать отметку", async () => {
    vi.stubGlobal("window", {
      get localStorage() {
        throw new Error("Storage is unavailable");
      },
    });
    await readState(scope, (marks) => {
      expect(marks.markRead("notification_fixture")).toBe(false);
      expect(marks.isRead("notification_fixture")).toBe(false);
    });
  });
});
