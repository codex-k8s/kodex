import {
  computed,
  nextTick,
  reactive,
  ref,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { expect, it, vi } from "vitest";

import { buildRunActivityItems } from "@/features/runs/run-activity";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { runActivityFixture } from "@/test-utils/run-activity-fixture";
import ChatMessageAttachments from "./ChatMessageAttachments.vue";
import ChatFilesPanel from "@/features/runs/ChatFilesPanel.vue";
import { setSupportContext } from "@/shared/api/support-context";
import { createDeferred } from "@/test-utils/create-deferred";

const verification = ref(0);
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({
    get supportVerification() {
      return verification.value;
    },
  }),
}));

const api = vi.hoisted(() => ({
  readAttachmentSet: vi.fn(),
  readProjectArtifact: vi.fn(),
  loadArtifactRevisionPage: vi.fn(),
}));
vi.mock("@/shared/api/attachment-sets", () => api);
vi.mock("@/shared/api/artifact-revisions", () => api);
it("показывает три отправленные версии с текущими правами и не перечитывает их при обновлении ленты", async () => {
  const run = runActivityFixture({
    activitySummary: "Сверка",
    lastEventSequence: 2,
  });
  const attachments = ref("aset_launch");
  const version = ref(1);
  const items = ["pdf", "docx", "xlsx"].map((artifactRef, index) => ({
    position: index + 1,
    artifactRef,
    artifactRevision: 1,
    digest: "original",
  }));
  api.readAttachmentSet.mockImplementation((ref: string) => ({
    ref,
    projectRef: run.projectRef,
    state: "FINALIZED",
    purpose: ref === "aset_launch" ? "RUN_INPUT" : "SESSION_TURN",
    itemCount: items.length,
    items,
  }));
  api.readProjectArtifact.mockImplementation(
    (projectRef: string, ref: string) => ({
      projectRef,
      ref,
      fileName: ref + ".txt",
      currentRevisionRef: ref + "-1",
      revision: 1,
      digest: "original",
      nextActions: ["DOWNLOAD"],
      ...(ref === "pdf"
        ? {
            revision: 2,
            digest: "new",
            currentRevisionRef: "pdf-2",
            fileName: "changed.txt",
            nextActions: [],
          }
        : {}),
    }),
  );
  api.loadArtifactRevisionPage.mockResolvedValue({
    items: [
      { ref: "pdf-1", revision: 1, digest: "original", fileName: "pdf.txt" },
    ],
  });
  const files = computed(() => {
    const [input] = buildRunActivityItems(
      {
        ...run,
        version: version.value,
        inputAttachmentSetRef: attachments.value,
      },
      [],
      [],
      "Сверь документы",
    );
    if (!input?.inputFiles) throw new Error("Missing attachment fixture");
    return input.inputFiles;
  });
  const component = ChatMessageAttachments as unknown as {
    setup(
      props: object,
      context: SetupContext,
    ): { files: Ref<Artifact[]>; load(): Promise<void> };
  };
  let loaded!: Ref<Artifact[]>;
  let retry!: () => Promise<void>;
  const app = createNoopRenderer().createApp({
    setup(_props, context) {
      const state = component.setup(
        reactive({
          attachmentSetRef: computed(() => files.value.attachmentSetRef),
          projectRef: run.projectRef,
          purpose: computed(() => files.value.purpose),
          expanded: true,
        }),
        context,
      );
      loaded = state.files;
      retry = () => state.load();
      return () => null;
    },
  });
  app.provide(ssrContextKey, {});
  app.mount({});
  try {
    await vi.waitFor(() => expect(loaded.value).toHaveLength(3));
    expect(loaded.value).toMatchObject([
      { fileName: "pdf.txt", currentRevisionRef: "pdf-1", nextActions: [] },
      { fileName: "docx.txt", nextActions: ["DOWNLOAD"] },
      { fileName: "xlsx.txt", nextActions: ["DOWNLOAD"] },
    ]);
    version.value++;
    await nextTick();
    expect(api.readAttachmentSet).toHaveBeenCalledTimes(1);
    expect(api.readProjectArtifact).toHaveBeenCalledTimes(3);
    // После частичной выдачи повторная проверка всего набора может быть запрещена.
    api.readProjectArtifact.mockRejectedValueOnce({ status: 403 });
    attachments.value = "aset_continuation";
    await vi.waitFor(() =>
      expect(api.readProjectArtifact).toHaveBeenCalledTimes(6),
    );
    expect(api.readAttachmentSet).toHaveBeenCalledTimes(2);
    expect(loaded.value).toHaveLength(2);
    expect(loaded.value).toMatchObject([
      { attachmentPosition: 2, fileName: "docx.txt" },
      { attachmentPosition: 3, fileName: "xlsx.txt" },
    ]);
    api.readAttachmentSet.mockRejectedValueOnce({ status: 403 });
    await retry();
    expect(loaded.value).toEqual([]);
  } finally {
    app.unmount();
  }
});

it("делит текущее чтение двух попыток, освобождает его по последнему читателю и не хранит ответ", async () => {
  const { readChatFiles } = await import("./chat-attachment-read");
  const { resetOwnerRequests } = await import("@/shared/api/owner-lifetime");
  const scope = {
    attachmentSetRef: "aset_repeat",
    projectRef: "project",
    purpose: "RUN_INPUT" as const,
  };
  const item = { artifactRef: "a", artifactRevision: 1, digest: "first" };
  const set = {
    ref: scope.attachmentSetRef,
    projectRef: scope.projectRef,
    purpose: scope.purpose,
    state: "FINALIZED",
    itemCount: 1,
    items: [item],
  };
  const signals: AbortSignal[] = [];
  api.readAttachmentSet
    .mockReset()
    .mockImplementation((_ref: string, signal: AbortSignal) => {
      signals.push(signal);
      return set;
    });
  api.readProjectArtifact
    .mockReset()
    .mockResolvedValue({ ref: "a", revision: 1, digest: "first" });
  const first = new AbortController();
  const next = () => readChatFiles(scope, new AbortController().signal);
  const a = readChatFiles(scope, first.signal);
  const b = next();
  first.abort();
  expect(signals).toHaveLength(1);
  expect(signals[0]?.aborted).toBe(false);
  await expect(a).rejects.toMatchObject({ name: "AbortError" });
  await expect(b).resolves.toMatchObject({ set });
  expect(api.readProjectArtifact).toHaveBeenCalledOnce();
  await next();
  expect(signals).toHaveLength(2);
  const stale = next();
  resetOwnerRequests();
  await Promise.all([
    expect(stale).rejects.toMatchObject({ name: "AbortError" }),
    expect(next()).resolves.toMatchObject({ set }),
    expect(
      readChatFiles(
        { ...scope, projectRef: "other" },
        new AbortController().signal,
      ),
    ).rejects.toThrow("scope"),
    expect(
      readChatFiles(
        { ...scope, purpose: "SESSION_TURN" },
        new AbortController().signal,
      ),
    ).rejects.toThrow("scope"),
  ]);
  expect(signals).toHaveLength(6);
  const last = new AbortController();
  const cancelled = readChatFiles(scope, last.signal);
  last.abort();
  expect(signals.at(-1)?.aborted).toBe(true);
  await expect(cancelled).rejects.toMatchObject({ name: "AbortError" });
});

it("при просмотре автоматизации скрывает файлы в сообщении и панели после отзыва прав и заново читает при возврате без потери ввода", async () => {
  const attachmentSetRef = "aset_input";
  const run = runActivityFixture({
    activitySummary: "Заявка",
    lastEventSequence: 1,
  });
  const projectRef = "prj_automation";
  const [message] = buildRunActivityItems(
    {
      ...run,
      projectRef,
      source: "INTEGRATION",
      target: { ...run.target, type: "AGENT" },
      inputAttachmentSetRef: attachmentSetRef,
    },
    [],
    [],
  );
  const inputFiles = message?.inputFiles;
  if (!inputFiles) throw new Error("Missing automation files");
  const set = {
    purpose: "RUN_INPUT",
    ref: attachmentSetRef,
    projectRef,
    state: "FINALIZED",
    itemCount: 1,
    items: [{ artifactRef: "art_input", artifactRevision: 1, digest: "input" }],
  };
  const file = {
    ref: "art_input",
    fileName: "control.txt",
    sizeBytes: 15,
    revision: 1,
    digest: "input",
    currentRevisionRef: "rev_input",
    nextActions: ["DOWNLOAD"],
  };
  const props = reactive({ ...inputFiles, projectRef, expanded: true });
  const panelProps = reactive<{ items: object[]; projectRef: string }>({
    items: [message],
    projectRef,
  });
  api.readAttachmentSet.mockReset().mockResolvedValue(set);
  api.readProjectArtifact.mockReset().mockResolvedValue(file);
  let files!: Ref<Artifact[]>;
  let inputs!: Ref<Artifact[]>;
  let outputs!: Ref<Artifact[]>;
  let query!: Ref<string>;
  const app = createNoopRenderer().createApp({
    setup(_, context) {
      files = (
        ChatMessageAttachments as unknown as {
          setup(
            props: object,
            context: SetupContext,
          ): { files: Ref<Artifact[]> };
        }
      ).setup(props, context).files;
      const panel = (
        ChatFilesPanel as unknown as {
          setup(
            props: object,
            context: SetupContext,
          ): {
            inputs: Ref<Artifact[]>;
            outputs: Ref<Artifact[]>;
            query: Ref<string>;
          };
        }
      ).setup(panelProps, { ...context, expose: vi.fn() });
      inputs = panel.inputs;
      outputs = panel.outputs;
      query = panel.query;
      return () => null;
    },
  });
  setSupportContext("view_fixture");
  vi.stubGlobal("document", { hidden: false });
  app.provide(ssrContextKey, {});
  app.mount({});
  try {
    await vi.waitFor(() => {
      expect(files.value).toHaveLength(1);
      expect(inputs.value).toHaveLength(1);
    });
    for (const list of [files, inputs]) {
      expect(list.value[0]).toMatchObject({
        fileName: "control.txt",
        sizeBytes: 15,
      });
    }
    query.value = "control";
    api.readAttachmentSet.mockResolvedValueOnce({
      ...set,
      purpose: "SESSION_TURN",
    });
    verification.value++;
    await vi.waitFor(() => {
      expect(files.value).toEqual([]);
      expect(inputs.value).toEqual([]);
    });
    expect(api.readProjectArtifact).toHaveBeenCalledOnce();
    verification.value++;
    await vi.waitFor(() => {
      expect(files.value).toHaveLength(1);
      expect(inputs.value).toHaveLength(1);
    });
    const pending = createDeferred<typeof file>();
    api.readProjectArtifact.mockReturnValueOnce(pending.promise);
    verification.value++;
    await vi.waitFor(() =>
      expect(api.readProjectArtifact).toHaveBeenCalledTimes(3),
    );
    verification.value++;
    await nextTick();
    expect(files.value).toHaveLength(1);
    expect(inputs.value).toHaveLength(1);
    expect(api.readProjectArtifact).toHaveBeenCalledTimes(3);
    pending.resolve({ ...file, nextActions: [] });
    await vi.waitFor(() => {
      expect(files.value[0]?.nextActions).toEqual([]);
      expect(inputs.value[0]?.nextActions).toEqual([]);
    });
    api.readAttachmentSet.mockRejectedValueOnce({ status: 404 });
    verification.value++;
    await vi.waitFor(() => {
      expect(files.value).toEqual([]);
      expect(inputs.value).toEqual([]);
    });
    verification.value++;
    await vi.waitFor(() => {
      expect(files.value).toHaveLength(1);
      expect(inputs.value).toHaveLength(1);
    });
    const result = {
      ...file,
      ref: "art_output",
      currentRevisionRef: "rev_output",
      projectRef,
      source: "AGENT_RESULT",
      runRef: "run_fixture",
      lifecycleState: "ACTIVE",
      version: 1,
      scanState: "CLEAN",
    };
    api.readProjectArtifact.mockResolvedValue(result);
    panelProps.items = [{ artifactRef: result.ref, artifact: result }];
    await vi.waitFor(() => expect(outputs.value).toHaveLength(1));
    api.readProjectArtifact.mockRejectedValueOnce({ status: 403 });
    panelProps.items = [
      { artifactRef: result.ref, artifact: { ...result, nextActions: [] } },
    ];
    await vi.waitFor(() => expect(outputs.value).toEqual([]));
    expect(query.value).toBe("control");
  } finally {
    app.unmount();
    setSupportContext("");
    vi.unstubAllGlobals();
  }
});
