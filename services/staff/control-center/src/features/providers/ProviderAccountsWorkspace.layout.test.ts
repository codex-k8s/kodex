import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

const workspace = readFileSync(
  new URL("./ProviderAccountsWorkspace.vue", import.meta.url),
  "utf8",
);
const selector = readFileSync(
  new URL("./ProviderAccountSelector.vue", import.meta.url),
  "utf8",
);
const runtime = readFileSync(
  new URL("../agents/detail/AgentRuntimePanel.vue", import.meta.url),
  "utf8",
);
const lifecycle = readFileSync(
  new URL("./ProviderAccountLifecyclePanel.vue", import.meta.url),
  "utf8",
);

const badgeStyles = readFileSync(
  new URL("../../app/styles/base.css", import.meta.url),
  "utf8",
);

describe("provider account layout", () => {
  it("сжимает предков таблицы до viewport и переносит мобильные действия под поиск", () => {
    expect(workspace).toMatch(
      /\.providers-workspace\s*\{[^}]*grid-template-columns: minmax\(0, 1fr\);[^}]*min-width: 0;/,
    );
    expect(workspace).toMatch(
      /\.providers-workspace > \*\s*\{\s*min-width: 0;/,
    );
    expect(workspace).toMatch(/\.providers-toolbar\s*\{[^}]*flex-wrap: wrap;/);
    const mobile = workspace.slice(
      workspace.indexOf("@media (max-width: 560px)"),
    );
    expect(mobile).toMatch(
      /\.providers-toolbar__search\s*\{[^}]*min-width: 0;[^}]*flex-basis: 100%;/,
    );
    expect(mobile).toMatch(
      /\.providers-toolbar > \.button\s*\{[^}]*max-width: 100%;[^}]*white-space: normal;/,
    );
  });
  it("не показывает API key повторно и не предлагает ввод внутренних ref", () => {
    expect(workspace).toContain('type="password"');
    expect(workspace).toContain('autocomplete="off"');
    expect(workspace).toContain('apiKey.value = ""');
    expect(workspace).toContain('<section v-else class="authorization-panel">');
    expect(workspace).toContain('<form v-else class="provider-form"');
    expect(workspace).not.toContain('name="providerAccountRef"');
    expect(selector).not.toContain('placeholder="pacc_');
  });

  it("выдаёт заявку только из авторизованного организационного снимка", () => {
    const gate = workspace.slice(
      workspace.indexOf("const canPrepareRegistration"),
      workspace.indexOf("const accountListLoading"),
    );
    expect(gate).toContain("!props.personal");
    expect(gate).toContain("Boolean(registrationOwner.value)");
    expect(gate).toContain("snapshotReady.value");
    expect(gate).toContain("canCreate.value");
    expect(gate).toContain(
      "pageAllowsAccountCreation(snapshotNextActions.value)",
    );
    expect(gate).toContain("[registrationOwner, canPrepareRegistration]");
    expect(gate).toContain(
      "if (!registrationOpen.value || !canPrepareRegistration.value) return;",
    );
    expect(gate).toContain("downloadBlob(body, name)");
    expect(workspace).toContain(
      'v-if="registrationOpen && canPrepareRegistration"',
    );
  });

  it("использует server search, cursor scroll и безопасные account actions", () => {
    expect(selector).toContain("AsyncEntityPicker");
    expect(selector).toContain(':load-items="optionsLoader"');
    expect(selector).toContain("loadProviderAccounts(");
    expect(selector).toContain(":multiple=\"policyMode !== 'FIXED'\"");
    expect(selector).toContain("nextCursor: page.nextPageToken");
    expect(selector).toContain("eligibleForSelection");
    expect(workspace).toContain("accountAllows(account");
    expect(workspace).toContain("safeVerificationUri");
    expect(workspace).toContain("definitionsNextPageToken");
    expect(workspace).toContain("search.trim()");
    expect(workspace).toContain('"providers.searchEmptyTitle"');
    expect(workspace).toContain('"providers.searchEmptyText"');
    expect(workspace).toContain("requestRevoke(account)");
    expect(workspace).toContain('account.state === "AUTHORIZED"');
    expect(workspace).toContain('"providers.reauthorize"');
  });

  it("подключает богатый selector к runtime без старой заглушки", () => {
    expect(runtime).toContain("<ProviderAccountSelector");
    expect(runtime).toContain('v-model="form.providerAccounts"');
    expect(runtime).not.toContain("accountCatalogUnavailable");
    expect(runtime).not.toContain("ServerOff");
    expect(runtime).toContain(
      '@eligibility-state-change="providerAccountEligibility = $event"',
    );
    expect(selector).toContain('"CONNECTING"');
    expect(selector).toContain("controller.abort()");
  });

  it("показывает реестры таблицами с безопасными действиями и строковым курсором", () => {
    expect(workspace).toContain(
      'v-if="accounts.length > 6 || accountsNextPageToken"',
    );
    expect(workspace).toContain('class="provider-readiness__table"');
    expect(workspace).toContain('class="provider-account-list__table"');
    expect(workspace).toContain('itemSelector: ".provider-account-row"');
    expect(workspace).toContain("estimatedColumns: 1");
    expect(workspace).toContain("account.authorization?.method");
    expect(workspace).not.toContain("provider-account-card");
    expect(workspace).toContain("@media (max-width: 560px)");
    expect(selector).toContain("min-width: min(430px, calc(100vw - 32px))");
  });

  it("получает фоновые verification и deletion переходы из realtime-снимка без HTTP polling", () => {
    expect(workspace).not.toContain("verificationTimer");
    expect(workspace).not.toContain("observeVerification");
    expect(workspace.match(/loadProviderAccount\(/g)).toHaveLength(1);
    expect(workspace).toContain(
      "await loadProviderAccount(ref, controller.signal)",
    );
    expect(lifecycle).not.toContain("pollTimer");
    expect(lifecycle).not.toContain("scheduleObservation");
    expect(lifecycle).toContain("async function rereadAccount()");
    expect(lifecycle).toContain('@click="rereadAccount"');
    expect(lifecycle).toContain(
      "await loadProviderAccount(props.account.ref, signal)",
    );
    expect(lifecycle).toContain("props.account.deletion?.version");
  });

  it("переносит длинный статус внутри ячейки, сохраняя индикатор и локальный scroll таблицы", () => {
    expect(badgeStyles).toMatch(
      /\.status-badge\s*\{[^}]*max-width: 100%;[^}]*white-space: nowrap;/,
    );
    expect(badgeStyles).toMatch(
      /\.status-badge--message\s*\{[^}]*background: transparent;[^}]*white-space: normal;[^}]*overflow-wrap: anywhere;/,
    );
    expect(workspace).toMatch(
      /\.provider-account-list\s*\{[^}]*min-width: 0;[^}]*overflow: auto;/,
    );
    expect(workspace).toContain("min-width: 1120px;");
  });
});
