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
}));
vi.mock("./result-archive", () => files);
vi.mock("@/shared/ui/download-blob", () => files);

it.each([
  "открытие папки",
  "смена папки",
  "отзыв прав",
  "смена пользователя",
  "отмена загрузки",
  "уход из чата",
  "архив готов, подтверждение",
  "архив готов, отмена",
  "архив готов, отзыв прав",
  "архив готов, смена пользователя",
  "архив готов, уход из чата",
])(
  "управляет загрузкой архива из чата при изменении состояния — %s",
  async (action) => {
    const props = reactive({
      artifact: {
        ref: "art_output",
        projectRef: "prj_archive",
        lifecycleState: "ACTIVE",
        scanState: "CLEAN",
        nextActions: ["DOWNLOAD"],
      },
      folder: {
        name: "Отчёт",
        path: "Отчёт",
        runRef: "run_archive",
        projectRef: "prj_archive",
      },
    });
    const archive = createDeferred<Blob>();
    const started = createDeferred<AbortSignal>();
    files.downloadBlob.mockClear();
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
        savePrepared(): void;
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
    const waitForClick = action.startsWith("архив готов");
    let unmounted = false;
    try {
      vi.stubGlobal("navigator", {
        userActivation: { isActive: !waitForClick },
      });
      const transfer = card.download();
      const signal = await started.promise;
      if (action === "открытие папки") await card.preview();
      if (action === "смена пользователя") resetOwnerRequests();
      if (action === "отмена загрузки") card.cancelDownload();
      if (action === "смена папки") props.folder.path = "Другой отчёт";
      if (action === "отзыв прав") props.artifact.nextActions = [];
      if (action === "уход из чата") {
        app.unmount();
        unmounted = true;
      }
      const bytes = new Blob(["архив"]);
      archive.resolve(bytes);
      await transfer;
      if (waitForClick) {
        expect(files.downloadBlob).not.toHaveBeenCalled();
        expect(card.prepared.value?.body).toBe(bytes);
        if (action === "архив готов, отмена") card.clearPrepared();
        if (action === "архив готов, отзыв прав")
          props.artifact.nextActions = [];
        if (action === "архив готов, смена пользователя") resetOwnerRequests();
        if (action === "архив готов, уход из чата") {
          app.unmount();
          unmounted = true;
        }
        if (action !== "архив готов, подтверждение")
          expect(card.prepared.value).toBeUndefined();
        card.savePrepared();
        card.savePrepared();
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
        card.savePrepared();
        expect(files.downloadBlob).toHaveBeenCalledWith(bytes, "Отчёт.zip");
      } else expect(files.downloadBlob).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
      if (!unmounted) app.unmount();
    }
  },
);
