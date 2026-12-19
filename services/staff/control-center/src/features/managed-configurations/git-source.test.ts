import { beforeEach, describe, expect, it, vi } from "vitest";
import type {
  ManagedConfiguration,
  RoleImageGitSourceInput,
} from "@/shared/api/generated/openapi/types.gen";
const client = vi.hoisted(() => ({ post: vi.fn(), get: vi.fn() }));
vi.mock("@/shared/api/generated/openapi/client.gen", () => ({ client }));
vi.mock("@/shared/api/client", () => ({
  requestSignal: (signal: AbortSignal) => signal,
}));
vi.mock("@/shared/api/mutation", async () => {
  const { unwrap } = await import("@/shared/api/problem");
  return {
    etag: (version: number) => `"${String(version)}"`,
    idempotencyKey: () => "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
    mutateWithRetry: (
      request: (
        headers: Record<string, string>,
      ) => Parameters<typeof unwrap>[0],
      version: number,
      key: string,
    ) =>
      unwrap(
        request({
          "If-Match": `"${String(version)}"`,
          "Idempotency-Key": key,
          "X-CSRF-Token": "synthetic-csrf",
        }),
      ),
  };
});
import {
  executeGitSource,
  forgetGitSource,
  gitSourceConnection,
  gitSourceRecoveryKey,
  pendingGitSource,
  prepareGitSource,
  prepareGitSourceApply,
  rememberGitSource,
} from "./git-source";
const configuration: ManagedConfiguration = {
  ref: "configuration_synthetic",
  version: 8,
  kind: "ROLE_IMAGE",
  name: "Synthetic",
  managedBy: "UI",
  archived: false,
  nextActions: [],
  source: "UI",
  sourceRevision: "",
  updatedAt: "2026-09-05T00:00:00Z",
};
const input: RoleImageGitSourceInput = {
  connectionRef: "connection_synthetic",
  expectedConnectionVersion: 12,
  repositoryRef: "owner/repository",
  refName: "main",
  path: "role-image.yaml",
  contentFormat: "YAML",
};
function storage() {
  const values = new Map<string, string>();
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
    removeItem: (key: string) => {
      values.delete(key);
    },
  };
}
function receipt() {
  return {
    ...configuration,
    version: 9,
    managedBy: "GIT",
    gitSource: { state: "QUEUED" },
  };
}
describe("Git source mutation recovery", () => {
  beforeEach(() => vi.clearAllMocks());
  it("сохраняет исходный запрос при закрытии формы и не допускает подмену intent", () => {
    const store = storage();
    const original = { ...input };
    const attempt = prepareGitSource(configuration, original);
    original.path = "changed.yaml";
    rememberGitSource(attempt, store);
    const restored = pendingGitSource(configuration.ref, store);
    expect(restored).toEqual(attempt);
    expect(restored?.input?.path).toBe("role-image.yaml");
    expect(() => rememberGitSource({ ...attempt, version: 9 }, store)).toThrow(
      "intent changed",
    );
    forgetGitSource(
      { ...attempt, key: "ffffffff-bbbb-cccc-dddd-eeeeeeeeeeee" },
      store,
    );
    expect(pendingGitSource(configuration.ref, store)).toEqual(attempt);
    forgetGitSource(attempt, store);
    expect(store.getItem(gitSourceRecoveryKey)).toBeNull();
  });
  it.each([
    { privateCredential: "forbidden" },
    { input: { ...input, contentFormat: "TOML" } },
    { version: 0 },
    { input: { ...input, repositoryRef: "я".repeat(129) } },
  ])("закрыто отклоняет повреждённые recovery metadata %j", (extra) => {
    const store = storage();
    store.setItem(
      gitSourceRecoveryKey,
      JSON.stringify([{ ...prepareGitSource(configuration, input), ...extra }]),
    );
    expect(() => pendingGitSource(configuration.ref, store)).toThrow();
    expect(client.post).not.toHaveBeenCalled();
  });
  it.each([
    ["ROLE_IMAGE", "role-image-configurations"],
    ["INTEGRATION_DEFINITION", "integration-definition-configurations"],
  ] as const)(
    "отправляет специализированные Configure/Refresh %s с исходными OCC и ключом",
    async (kind, resource) => {
      for (const configure of [true, false]) {
        const attempt = prepareGitSource(
          { ...configuration, kind },
          configure ? input : undefined,
        );
        client.post.mockResolvedValue({
          data: { ...receipt(), kind },
          response: new Response(null),
        });
        const signal = new AbortController().signal;
        await executeGitSource(attempt, signal);
        await executeGitSource(attempt, signal);
        const options = client.post.mock.lastCall?.[0] as { body?: unknown };
        expect(options).toMatchObject({
          url: `/api/v1/${resource}/{configurationRef}/git-source${configure ? "" : "/refresh"}`,
          path: { configurationRef: configuration.ref },
          headers: { "If-Match": '"8"', "Idempotency-Key": attempt.key },
          signal,
        });
        expect(options.body).toEqual(configure ? input : undefined);
      }
    },
  );
  it.each([
    { ref: "foreign" },
    { kind: "PROMPT_TEMPLATE" },
    { version: 8 },
    { managedBy: "UI" },
    { gitSource: { state: "READY" } },
  ])("не выдаёт несовпавшую квитанцию за успех %j", async (extra) => {
    client.post.mockResolvedValue({
      data: { ...receipt(), ...extra },
      response: new Response(null),
    });
    await expect(
      executeGitSource(
        prepareGitSource(configuration, input),
        new AbortController().signal,
      ),
    ).rejects.toThrow("receipt mismatch");
  });
  it("проверяет идентичность и версию выбранного соединения", async () => {
    client.get.mockResolvedValue({
      data: { ref: "foreign", version: 1 },
      response: new Response(null),
    });
    await expect(
      gitSourceConnection(input.connectionRef, new AbortController().signal),
    ).rejects.toThrow("readback mismatch");
  });
});

describe("публикация просмотренного файла Git", () => {
  const commit = "a".repeat(40);
  const source = {
    ref: "source_fixture",
    version: 3,
    generation: 1,
    connectionRef: input.connectionRef,
    providerKey: "github",
    repositoryRef: "codex-k8s/kodex-integrations",
    path: "searxng/package.json",
    refName: commit,
  } as const;
  const preview = {
    ref: "mcswork_candidate",
    commitSha: commit,
    rawContentSha256: "b".repeat(64),
    canonicalContentSha256: "c".repeat(64),
    packageKey: "openapi-mcp",
    packageVersion: "1.0.0",
    requiredConfigurationFields: ["base_url"],
    operations: [
      {
        key: "search",
        risk: "READ",
        resourceScope: "HTTPS_RESOURCE",
        approvalPolicy: "NONE" as const,
      },
    ],
  };
  const reviewed: ManagedConfiguration = {
    ...configuration,
    kind: "INTEGRATION_DEFINITION",
    gitSource: {
      ...source,
      state: "PREVIEW_READY",
      previewConfigurationVersion: 8,
      preview,
    },
  };
  const published = {
    ...reviewed,
    source: source.ref,
    version: 10,
    managedBy: "GIT",
    sourceRevision: commit,
    gitSource: {
      ...source,
      state: "READY",
      acceptedCommitSha: commit,
      acceptedContentSha256: preview.rawContentSha256,
      acceptedRevisionRef: "revision_reviewed",
    },
    currentRevision: {
      ref: "revision_reviewed",
      state: "PUBLISHED",
      digest: preview.canonicalContentSha256,
    },
  };
  beforeEach(() => vi.clearAllMocks());
  it("восстанавливает точный источник после потери ответа без содержимого пакета", async () => {
    const attempt = prepareGitSourceApply(reviewed);
    const store = storage();
    rememberGitSource(attempt, store);
    const restored = pendingGitSource(reviewed.ref, store);
    if (!restored) throw new Error("Missing Git preview");
    expect(store.getItem(gitSourceRecoveryKey)).not.toContain("operations");
    client.post.mockResolvedValue({
      data: published,
      response: new Response(null),
    });
    await executeGitSource(restored, new AbortController().signal);
    expect(client.post.mock.lastCall?.[0]).toMatchObject({
      path: { configurationRef: reviewed.ref, previewRef: preview.ref },
      headers: { "If-Match": '"8"', "Idempotency-Key": attempt.key },
    });
  });
  it("не повторяет запрос по изменённому пути до получения новой версии", async () => {
    const attempt = prepareGitSourceApply(reviewed);
    await expect(
      executeGitSource(attempt, new AbortController().signal, {
        ...reviewed,
        gitSource: {
          ...source,
          path: "crawl4ai/package.json",
          state: "PREVIEW_READY",
          previewConfigurationVersion: 8,
          preview,
        },
      }),
    ).rejects.toThrow("no longer current");
    expect(client.post).not.toHaveBeenCalled();
  });
  it("не отправляет старую попытку без точного предпросмотра", async () => {
    const legacy = prepareGitSourceApply(reviewed);
    delete legacy.packagePin;
    const store = storage();
    rememberGitSource(legacy, store);
    const signal = new AbortController().signal;
    await expect(executeGitSource(legacy, signal)).rejects.toThrow(
      "no longer current",
    );
    expect(client.post).not.toHaveBeenCalled();
    client.post.mockResolvedValue({
      data: published,
      response: new Response(null),
    });
    await executeGitSource(legacy, signal, reviewed);
    expect(client.post).toHaveBeenCalledOnce();
  });
  it.each([
    { path: "crawl4ai/package.json" },
    { repositoryRef: "another/repository" },
    { connectionRef: "connection_other" },
    { ref: "source_other" },
    { generation: 2 },
    { providerKey: "gitlab" },
    { acceptedContentSha256: "d".repeat(64) },
    { acceptedRevisionRef: "revision_other" },
    { acceptedCommitSha: "d".repeat(40) },
  ])(
    "не подтверждает другую публикацию %j даже при том же коммите",
    async (change) => {
      client.post.mockResolvedValue({
        data: {
          ...published,
          gitSource: { ...published.gitSource, ...change },
        },
        response: new Response(null),
      });
      await expect(
        executeGitSource(
          prepareGitSourceApply(reviewed),
          new AbortController().signal,
        ),
      ).rejects.toThrow("receipt mismatch");
    },
  );
  it("сверяет каноническую сумму отдельно от суммы файла", async () => {
    client.post.mockResolvedValue({
      data: {
        ...published,
        currentRevision: {
          ...published.currentRevision,
          digest: preview.rawContentSha256,
        },
      },
      response: new Response(null),
    });
    await expect(
      executeGitSource(
        prepareGitSourceApply(reviewed),
        new AbortController().signal,
      ),
    ).rejects.toThrow("receipt mismatch");
  });
  it.each([
    { commitSha: "d".repeat(40) },
    { rawContentSha256: "invalid" },
    { canonicalContentSha256: "" },
    { ref: "other" },
  ])("отклоняет повреждённый предпросмотр %j", (change) => {
    expect(() =>
      prepareGitSourceApply({
        ...reviewed,
        gitSource: {
          ...source,
          state: "PREVIEW_READY",
          previewConfigurationVersion: 8,
          preview: { ...preview, ...change },
        },
      }),
    ).toThrow();
  });
  it("сверяет путь до ожидания проверки", async () => {
    const attempt = prepareGitSource(reviewed, {
      ...input,
      repositoryRef: source.repositoryRef,
      path: source.path,
      refName: commit,
      contentFormat: "JSON",
      previewOnly: true,
    });
    client.post.mockResolvedValue({
      data: {
        ...reviewed,
        version: 9,
        gitSource: {
          ...source,
          path: "crawl4ai/package.json",
          state: "QUEUED",
          previewConfigurationVersion: 9,
        },
      },
      response: new Response(null),
    });
    await expect(
      executeGitSource(attempt, new AbortController().signal),
    ).rejects.toThrow("receipt mismatch");
  });
});
