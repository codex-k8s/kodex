import { captureSetupState } from "@/test-utils/setup-harness";
import { describe, expect, it, vi } from "vitest";
import { createSSRApp, h, type ComputedRef, type Ref } from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import Preview from "./GitSourcePreview.vue";
import * as git from "./git-source";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";
import Panel from "./GitSourcePanel.vue";

const preview = {
  ref: "mcswork_candidate",
  commitSha: "a".repeat(40),
  rawContentSha256: "b".repeat(64),
  canonicalContentSha256: "c".repeat(64),
  packageKey: "openapi-mcp",
  packageVersion: "1.0.0",
  requiredConfigurationFields: ["base_url"],
  operations: [
    {
      key: "op.test",
      risk: "WRITE",
      resourceScope: "HTTPS_RESOURCE",
      approvalPolicy: "HUMAN_EACH_EFFECT" as const,
    },
  ],
};
const options = { preview, disabled: false, stale: false };
function translations() {
  return createI18n({
    legacy: false,
    locale: "ru",
    missingWarn: false,
    fallbackWarn: false,
  });
}
describe("проверка внешнего пакета до публикации", () => {
  it("показывает коммит, обе суммы и согласование операции", async () => {
    const app = createSSRApp({ render: () => h(Preview, options) });
    app.use(translations());
    const html = await renderToString(app);
    for (const text of [
      preview.commitSha,
      preview.rawContentSha256,
      preview.canonicalContentSha256,
      "HUMAN_EACH_EFFECT",
      "op.test",
      "base_url",
    ])
      expect(html).toContain(text);
  });
  it("сверяет независимую сумму с файлом, не с канонической редакцией", async () => {
    const state = (await captureSetupState(
      Preview,
      (app) => app.use(translations()),
      options,
    )) as {
      expectedFileDigest: Ref<string>;
      digestMismatch: ComputedRef<boolean>;
    };
    expect(state.digestMismatch.value).toBe(false);
    state.expectedFileDigest.value = preview.canonicalContentSha256;
    expect(state.digestMismatch.value).toBe(true);
    state.expectedFileDigest.value = preview.rawContentSha256.toUpperCase();
    expect(state.digestMismatch.value).toBe(false);
  });
  it("закрывает ошибку Git вместе с окном, сохраняя неизвестный исход", async () => {
    vi.stubGlobal("sessionStorage", { getItem: () => null });
    try {
      const state = (await captureSetupState(
        Panel,
        (app) => app.use(translations()),
        {
          configuration: {
            ref: "cfg",
            kind: "INTEGRATION_DEFINITION",
            managedBy: "UI",
          },
        },
      )) as {
        problem: Ref<{ status: number } | undefined>;
        open: Ref<boolean>;
        pending: Ref<unknown>;
        closeDialog(): void;
      };
      state.open.value = true;
      state.problem.value = { status: 403 };
      state.closeDialog();
      expect(state.open.value).toBe(false);
      expect(state.problem.value).toBeUndefined();
      state.open.value = true;
      state.problem.value = { status: 503 };
      state.pending.value = { action: "APPLY" };
      state.closeDialog();
      expect(state.open.value).toBe(false);
      expect(state.problem.value.status).toBe(503);
    } finally {
      vi.unstubAllGlobals();
    }
  });
  it("перепроверяет область после выбора и не записывает попытку при отзыве доступа", async () => {
    const setItem = vi.fn();
    vi.stubGlobal("sessionStorage", { getItem: () => null, setItem });
    const read = vi.spyOn(git, "gitSourceConnection");
    const execute = vi.spyOn(git, "executeGitSource");
    try {
      const state = (await captureSetupState(
        Panel,
        (app) => app.use(translations()),
        {
          configuration: {
            ref: "cfg",
            kind: "INTEGRATION_DEFINITION",
            managedBy: "UI",
            version: 1,
          },
        },
      )) as {
        repository: Ref<string>;
        refName: Ref<string>;
        path: Ref<string>;
        connectionOption: (item: IntegrationConnection) => {
          disabled: boolean;
        };
        selected: Ref<unknown>;
        selectionIssue: ComputedRef<string | undefined>;
        run: (action: "configure") => Promise<void>;
      };
      const item: IntegrationConnection = {
        ref: "connect_one",
        version: 1,
        definitionKey: "github",
        name: "GitHub",
        credentialPolicy: "PROJECT_SHARED",
        credentialsConfigured: true,
        credentialsHint: "",
        capabilities: [],
        grants: [],
        nextActions: [],
        definitionVersion: "1.0.0",
        definitionDigest: "a".repeat(64),
        state: "CONNECTED",
        publicConfiguration: { owner: "team", repository: "packages" },
      };
      state.path.value = "example/package.json";
      state.refName.value = preview.commitSha;
      state.repository.value = "team/other";
      expect(state.connectionOption(item).disabled).toBe(true);
      state.repository.value = "team/packages";
      const choice = state.connectionOption(item);
      expect(choice.disabled).toBe(false);
      state.selected.value = choice;
      state.repository.value = "other/packages";
      await state.run("configure");
      expect(state.selectionIssue.value).toBe("gitSource.otherRepository");
      expect(read).not.toHaveBeenCalled();
      state.repository.value = "team/packages";
      read.mockResolvedValueOnce({
        ...item,
        version: 2,
        publicConfiguration: { owner: "team", repository: "other" },
      });
      await state.run("configure");
      expect(read).toHaveBeenCalledOnce();
      expect(state.selectionIssue.value).toBe("gitSource.otherRepository");
      const gitLab = {
        ...item,
        definitionKey: "gitlab",
        publicConfiguration: {
          scope_kind: "PROJECT",
          project_path: "team/packages",
        },
      };
      const group = {
        ...gitLab,
        publicConfiguration: { scope_kind: "GROUP", group_path: "team" },
      };
      expect(state.connectionOption(group).disabled).toBe(true);
      state.selected.value = state.connectionOption(gitLab);
      expect(state.selectionIssue.value).toBeUndefined();
      read.mockResolvedValueOnce(group);
      await state.run("configure");
      expect(state.selectionIssue.value).toBe(
        "packageFile.gitlabProjectRequired",
      );
      expect(setItem).not.toHaveBeenCalled();
      expect(execute).not.toHaveBeenCalled();
    } finally {
      vi.restoreAllMocks();
      vi.unstubAllGlobals();
    }
  });
  it("выбирает разные файлы и сбрасывает предыдущий SHA без запроса публикации", async () => {
    vi.stubGlobal("sessionStorage", { getItem: () => null });
    try {
      const state = (await captureSetupState(
        Panel,
        (app) => app.use(translations()),
        {
          configuration: {
            ref: "cfg",
            kind: "INTEGRATION_DEFINITION",
            managedBy: "UI",
          },
        },
      )) as {
        selectPackage: (path: string) => void;
        repository: Ref<string>;
        refName: Ref<string>;
        path: Ref<string>;
        format: Ref<string>;
        selectedGitHubPackage: ComputedRef<boolean>;
        packagePaths: { path: string }[];
      };
      expect(state.packagePaths.map((item) => item.path)).toEqual([
        "searxng/package.json",
        "crawl4ai/package.json",
      ]);
      for (const item of state.packagePaths) {
        state.refName.value = preview.commitSha;
        state.selectPackage(item.path);
        expect(state.repository.value).toBe("codex-k8s/kodex-integrations");
        expect(state.format.value).toBe("JSON");
        expect(state.path.value).toBe(item.path);
        expect(state.refName.value).toBe("");
        expect(state.selectedGitHubPackage.value).toBe(true);
      }
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("выбор версии из Git-каталога", () => {
  it("использует сохранённый снимок, но повторно проверяет подключение и закрывает выбор при сбое", async () => {
    const values = new Map<string, string>();
    vi.stubGlobal("sessionStorage", {
      getItem: (key: string) => values.get(key) ?? null,
      setItem: (key: string, value: string) => values.set(key, value),
      removeItem: (key: string) => values.delete(key),
    });
    const connection: IntegrationConnection = {
      ref: "connect_one",
      version: 7,
      definitionKey: "github",
      name: "GitHub",
      credentialPolicy: "PROJECT_SHARED",
      credentialsConfigured: true,
      credentialsHint: "",
      capabilities: [],
      grants: [],
      nextActions: [],
      definitionVersion: "1.0.0",
      definitionDigest: "d".repeat(64),
      state: "CONNECTED",
      publicConfiguration: { owner: "team", repository: "packages" },
    };
    const source = {
      ref: "mcsrc_example",
      connectionRef: connection.ref,
      providerKey: "github",
      repositoryRef: "team/packages",
      refName: preview.commitSha,
      path: "kodex-catalog.v1.json",
      state: "PREVIEW_READY",
      previewConfigurationVersion: 9,
      catalog: {
        ref: "mcswork_index",
        commitSha: preview.commitSha,
        rawContentSha256: "f".repeat(64),
        entries: [
          {
            key: "openapi-mcp",
            version: "1.0.0",
            path: "api/package.json",
            sha256: preview.rawContentSha256,
          },
        ],
      },
    };
    const read = vi
      .spyOn(git, "gitSourceConnection")
      .mockResolvedValue(connection);
    const write = vi
      .spyOn(git, "executeGitSource")
      .mockRejectedValue({ status: 403 });
    try {
      for (const status of ["SYNC_BLOCKED", "PREVIEW_READY"]) {
        const state = (await captureSetupState(
          Panel,
          (app) => app.use(translations()),
          {
            configuration: {
              ref: "cfg",
              kind: "INTEGRATION_DEFINITION",
              managedBy: "UI",
              version: 9,
              gitSource: { ...source, state: status },
            },
          },
        )) as {
          catalogSelection: Ref<string>;
          catalogCurrent: ComputedRef<boolean>;
          run: (action: "package") => Promise<void>;
        };
        expect(state.catalogCurrent.value).toBe(status === "PREVIEW_READY");
        state.catalogSelection.value = "api/package.json";
        await state.run("package");
        if (status === "SYNC_BLOCKED") expect(write).not.toHaveBeenCalled();
      }
      expect(read).toHaveBeenCalledTimes(3);
      for (const status of ["READY", "SYNC_BLOCKED", "DETACHED"]) {
        const state = (await captureSetupState(
          Panel,
          (app) => app.use(translations()),
          {
            configuration: {
              ref: "cfg",
              kind: "INTEGRATION_DEFINITION",
              managedBy: "GIT",
              version: 10,
              gitSource: {
                ...source,
                path: "api/package.json",
                state: status,
                acceptedCommitSha: preview.commitSha,
                acceptedContentSha256: preview.rawContentSha256,
                previewConfigurationVersion: undefined,
              },
            },
          },
        )) as {
          historicalCatalog: ComputedRef<typeof source.catalog | undefined>;
          catalogCurrent: ComputedRef<boolean>;
          catalogSelection: Ref<string>;
          run: (action: "package") => Promise<void>;
        };
        expect(state.historicalCatalog.value).toEqual(
          status === "DETACHED" ? undefined : source.catalog,
        );
        expect(state.catalogCurrent.value).toBe(false);
        state.catalogSelection.value = "api/package.json";
        await state.run("package");
        expect(write).toHaveBeenCalledTimes(1);
      }
      expect(write.mock.calls[0]?.[0].input).toEqual({
        catalogRef: "mcswork_index",
        connectionRef: connection.ref,
        expectedConnectionVersion: 7,
        repositoryRef: "team/packages",
        refName: preview.commitSha,
        contentFormat: "JSON",
        path: "api/package.json",
        previewOnly: true,
      });
    } finally {
      read.mockRestore();
      write.mockRestore();
      vi.unstubAllGlobals();
    }
  });
});
