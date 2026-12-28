import { reactive, ssrContextKey, type SetupContext } from "vue";
import { createI18n } from "vue-i18n";
import { expect, it, vi } from "vitest";

import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { createDeferred } from "@/test-utils/create-deferred";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ResultFileCard from "./ResultFileCard.vue";

const files = vi.hoisted(() => ({
  resultArchive: vi.fn(),
  downloadBlob: vi.fn(),
  downloadRevisionContent: vi.fn(),
  readProjectArtifact: vi.fn(),
  readArtifactRevision: vi.fn(),
}));
vi.mock("./result-archive", () => files);
vi.mock("@/shared/api/artifact-revisions", async (original) => ({
  ...(await original<typeof import("@/shared/api/artifact-revisions")>()),
  ...files,
}));
vi.mock("@/shared/ui/download-blob", () => files);

it.each([
  "открытие папки",
  "смена папки",
  "отзыв прав",
  "смена пользователя",
  "отмена загрузки",
  "уход из чата",
  "отложенный файл",
  "отложенный файл, нет прав",
  "отложенный файл, карантин",
  "отложенный файл, смена версии",
  "архив готов, долгая сверка",
  "архив готов, пауза",
  "архив готов, отзыв после сверки",
  "архив готов, подтверждение",
  "архив готов, отказ сервера",
  "архив готов, отзыв при сверке",
  "архив готов, отмена",
  "архив готов, отзыв прав",
  "архив готов, смена пользователя",
  "архив готов, уход из чата",
])(
  "управляет загрузкой архива из чата при изменении состояния — %s",
  async (action) => {
    const single = action.startsWith("отложенный файл");
    const props = reactive({
      artifact: {
        ref: "art_output",
        currentRevisionRef: "rev_first",
        digest: "sha256:" + "a".repeat(64),
        fileName: "Отчёт.txt",
        projectRef: "prj_archive",
        lifecycleState: "ACTIVE",
        scanState: "CLEAN",
        nextActions: ["DOWNLOAD"],
      },
      folder: single
        ? undefined
        : {
            name: "Отчёт",
            path: "Отчёт",
            runRef: "run_archive",
            projectRef: "prj_archive",
          },
    });
    const verify = vi.fn(async () => {
      await Promise.resolve();
      if (action === "архив готов, отказ сервера") throw new Error("Denied");
      if (action === "архив готов, отзыв при сверке") resetOwnerRequests();
    });
    const archive = createDeferred<{ body: Blob; verify: typeof verify }>();
    const started = createDeferred<AbortSignal>();
    files.downloadBlob.mockClear();
    if (!single)
      files.resultArchive.mockImplementationOnce(
        (_: unknown, signal: AbortSignal) => {
          started.resolve(signal);
          return archive.promise;
        },
      );
    const component = ResultFileCard as unknown as {
      setup(
        props: object,
        context: SetupContext,
      ): {
        download(): Promise<void>;
        cancelDownload(): void;
        prepared: { value: { body: Blob } | undefined };
        savePrepared(): Promise<void>;
        clearPrepared(): void;
        preview(): Promise<void>;
      };
    };
    let card!: ReturnType<typeof component.setup>;
    const app = createNoopRenderer().createApp({
      setup(_props, context) {
        card = component.setup(props, context);
        return () => null;
      },
    });
    app.use(createI18n({ legacy: false }));
    app.provide(ssrContextKey, {});
    app.mount({});
    const waitForClick = single || action.startsWith("архив готов");
    let unmounted = false;
    try {
      const userActivation = { isActive: !waitForClick };
      vi.stubGlobal("navigator", { userActivation });
      if (single) {
        const bytes = new Blob(["отчёт"]);
        files.downloadRevisionContent.mockResolvedValueOnce(bytes);
        files.readProjectArtifact.mockResolvedValueOnce({
          ...props.artifact,
          nextActions: action.endsWith("нет прав") ? [] : ["DOWNLOAD"],
        });
        files.readArtifactRevision.mockResolvedValueOnce({
          ...props.artifact,
          sizeBytes: bytes.size,
          scanState: action.endsWith("карантин") ? "QUARANTINED" : "CLEAN",
          digest: action.endsWith("смена версии")
            ? "sha256:" + "b".repeat(64)
            : props.artifact.digest,
        });
        await card.download();
        expect(card.prepared.value?.body).toBe(bytes);
        userActivation.isActive = true;
        await Promise.all([card.savePrepared(), card.savePrepared()]);
        expect(card.prepared.value).toBeUndefined();
        expect(files.downloadBlob).toHaveBeenCalledTimes(
          action === "отложенный файл" ? 1 : 0,
        );
        return;
      }
      const transfer = card.download();
      const signal = await started.promise;
      if (action === "открытие папки") await card.preview();
      if (action === "смена пользователя") resetOwnerRequests();
      if (action === "отмена загрузки") card.cancelDownload();
      if (action === "смена папки" && props.folder)
        props.folder.path = "Другой отчёт";
      if (action === "отзыв прав") props.artifact.nextActions = [];
      if (action === "уход из чата") {
        app.unmount();
        unmounted = true;
      }
      const bytes = new Blob(["архив"]);
      archive.resolve({ body: bytes, verify });
      await transfer;
      if (waitForClick) {
        expect(files.downloadBlob).not.toHaveBeenCalled();
        expect(card.prepared.value?.body).toBe(bytes);
        if (
          [
            "архив готов, долгая сверка",
            "архив готов, пауза",
            "архив готов, отзыв после сверки",
          ].includes(action)
        ) {
          vi.useFakeTimers();
          await card.savePrepared();
          expect(files.downloadBlob).not.toHaveBeenCalled();
          expect(card.prepared.value?.body).toBe(bytes);
          if (action.endsWith("пауза")) vi.advanceTimersByTime(6000);
          if (action.endsWith("после сверки")) resetOwnerRequests();
          userActivation.isActive = true;
          await card.savePrepared();
          expect(verify).toHaveBeenCalledTimes(
            action.endsWith("пауза") ? 2 : 1,
          );
          expect(files.downloadBlob).toHaveBeenCalledTimes(
            action.endsWith("после сверки") ? 0 : 1,
          );
          expect(card.prepared.value).toBeUndefined();
          return;
        }
        userActivation.isActive = true;
        if (action === "архив готов, отмена") card.clearPrepared();
        if (action === "архив готов, отзыв прав")
          props.artifact.nextActions = [];
        if (action === "архив готов, смена пользователя") resetOwnerRequests();
        if (action === "архив готов, уход из чата") {
          app.unmount();
          unmounted = true;
        }
        if (
          ![
            "архив готов, подтверждение",
            "архив готов, отказ сервера",
            "архив готов, отзыв при сверке",
          ].includes(action)
        )
          expect(card.prepared.value).toBeUndefined();
        await Promise.all([card.savePrepared(), card.savePrepared()]);
        expect(verify).toHaveBeenCalledTimes(
          [
            "архив готов, подтверждение",
            "архив готов, отказ сервера",
            "архив готов, отзыв при сверке",
          ].includes(action)
            ? 1
            : 0,
        );
        expect(card.prepared.value).toBeUndefined();
        expect(files.downloadBlob).toHaveBeenCalledTimes(
          action === "архив готов, подтверждение" ? 1 : 0,
        );
        if (action === "архив готов, подтверждение")
          expect(files.downloadBlob).toHaveBeenCalledWith(bytes, "Отчёт.zip");
        return;
      }
      expect(signal.aborted).toBe(action !== "открытие папки");
      if (action === "открытие папки") {
        expect(files.downloadBlob).not.toHaveBeenCalled();
        expect(card.prepared.value?.body).toBe(bytes);
        await card.savePrepared();
        expect(files.downloadBlob).toHaveBeenCalledWith(bytes, "Отчёт.zip");
      } else expect(files.downloadBlob).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
      vi.unstubAllGlobals();
      if (!unmounted) app.unmount();
    }
  },
);
