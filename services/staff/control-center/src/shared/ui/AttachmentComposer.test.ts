import {
  createSSRApp,
  defineComponent,
  h,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { renderToString } from "@vue/server-renderer";
import { createI18n } from "vue-i18n";
import { describe, expect, it, vi } from "vitest";

import AttachmentComposer from "@/shared/ui/AttachmentComposer.vue";
import type { Artifact } from "@/shared/api/generated/openapi/types.gen";
import * as draftStore from "@/shared/api/attachment-set-store";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";

const messages = {
  ru: {
    common: { retry: "Повторить", version: "Версия {version}" },
    attachments: {
      add: "Добавить файлы",
      dropHint: "или перетащите сюда",
      formats: "PDF, DOCX",
      chatHint: "Добавить файлы. {formats}",
      drop: "Отпустите файлы для загрузки",
      remove: "Убрать загруженный файл «{name}» из вложений",
      detach: "Убрать файл «{name}» из текущих вложений",
      retry: "Повторить загрузку файла «{name}»",
      uploading: "Загружается файл «{name}»",
      uploadFailed: "Не удалось загрузить файл",
      syncFailed: "Не удалось подготовить набор вложений",
      progress: "Подготовлено {uploaded} из {count}",
      aggregateLimit: "Превышен лимит",
      existing: {
        choose: "Выбрать загруженные",
        title: "Доступные файлы",
        hint: "Поиск выполняется на сервере",
        label: "Выбор загруженных файлов",
        search: "Найти файл",
        loading: "Загружаем файлы",
        loadingMore: "Загружаем ещё",
        empty: "Доступных проверенных файлов нет",
        error: "Не удалось загрузить доступные файлы",
        attached: "Добавлен во вложения",
        detachHint: "Файл останется в хранилище",
      },
      states: {
        QUEUED: "В очереди",
        UPLOADING: "Загружается",
        SCANNING: "Проверяется",
        UPLOADED: "Готов",
        FAILED: "Ошибка",
      },
    },
  },
};

describe("AttachmentComposer", () => {
  it("закрывает только открытый подборщик и возвращает фокус, сохраняя выбор", () => {
    interface PickerState {
      existingPickerOpen: Ref<boolean>;
      existingFilesButton: Ref<{ focus: () => void }>;
      existingRefs: Ref<string[]>;
      closeExistingPicker(event: KeyboardEvent): void;
    }
    let picker!: PickerState;
    const component = AttachmentComposer as unknown as {
      setup(props: object, context: SetupContext): PickerState;
    };
    const app = createNoopRenderer().createApp(
      defineComponent({
        setup(_, context) {
          picker = component.setup(
            {
              projectRef: "project_1",
              purpose: "RUN_INPUT",
              externalSelections: [],
              reservedBytes: 0,
            },
            context,
          );
          return () => null;
        },
      }),
    );
    app.provide(ssrContextKey, { modules: new Set<string>() });
    app.use(createI18n({ legacy: false, locale: "ru", messages }));
    app.mount({});
    try {
      const focus = vi.fn();
      const preventDefault = vi.fn();
      const stopPropagation = vi.fn();
      const event = {
        preventDefault,
        stopPropagation,
        isComposing: false,
      } as unknown as KeyboardEvent;
      picker.existingFilesButton.value = { focus };
      picker.existingRefs.value = ["selected"];
      picker.closeExistingPicker(event);
      expect(preventDefault).not.toHaveBeenCalled();
      picker.existingPickerOpen.value = true;
      picker.closeExistingPicker(event);
      expect(picker.existingPickerOpen.value).toBe(false);
      expect(picker.existingRefs.value).toEqual(["selected"]);
      expect(stopPropagation).toHaveBeenCalledOnce();
      expect(focus).toHaveBeenCalledOnce();
    } finally {
      app.unmount();
    }
  });

  it("различает выбранные одноимённые документы по пути или версии и времени", async () => {
    const fileName = "данные".repeat(26) + ".pdf";
    const createdAt = "2026-12-17T10:11:12Z";
    const externalSelections = [
      "Сводка №1/А & Б",
      "Сводка №1/В",
      undefined,
    ].map((folderPath, index) => ({
      name: fileName,
      ref: `file_${String(index)}`,
      size: 2048,
      mediaType: "application/pdf",
      artifact: {
        fileName,
        folderPath,
        revision: index + 1,
        createdAt,
      } as Artifact,
    }));
    const app = createSSRApp({
      render: () =>
        h(AttachmentComposer, {
          projectRef: "project_1",
          purpose: "SESSION_TURN",
          compact: true,
          additionsDisabled: true,
          externalSelections,
        }),
    });
    app.use(createI18n({ legacy: false, locale: "ru", messages }));
    const html = await renderToString(app);
    for (const context of [
      "Сводка №1/А &amp; Б",
      "Сводка №1/В",
      `Версия 3 · ${new Date(createdAt).toLocaleString("ru")}`,
    ]) {
      expect(html).toContain(
        `aria-label="Убрать файл «${fileName} · ${context}» из текущих вложений"`,
      );
      expect(html).toContain(`>${context}</small>`);
    }
    expect(html).not.toContain("undefined");
  });

  it("показывает единый drop surface и выбор существующих Project-файлов", async () => {
    const app = createSSRApp({
      render: () =>
        h(AttachmentComposer, {
          projectRef: "project_1",
          purpose: "RUN_INPUT",
        }),
    });
    app.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages,
      }),
    );

    const html = await renderToString(app);

    expect(html).toContain('class="attachment-composer');
    expect(html).toContain("Добавить файлы");
    expect(html).toContain("или перетащите сюда");
    expect(html).toContain("Выбрать загруженные");
    expect(html).not.toContain("Удалить файл");
  });

  it("оставляет вложения доступными глобальному assistant без Project", async () => {
    const app = createSSRApp({
      render: () =>
        h(AttachmentComposer, {
          purpose: "ASSISTANT_MESSAGE",
        }),
    });
    app.use(
      createI18n({
        legacy: false,
        locale: "ru",
        messages,
      }),
    );

    const html = await renderToString(app);

    expect(html).toContain("Добавить файлы");
    expect(html).toContain("Выбрать загруженные");
    expect(html).not.toContain("disabled");
  });

  it("оставляет выбранный файл без панели добавления при отозванном праве", async () => {
    const app = createSSRApp({
      render: () =>
        h(AttachmentComposer, {
          projectRef: "project_1",
          purpose: "SESSION_TURN",
          compact: true,
          additionsDisabled: true,
          externalSelections: [
            {
              ref: "attached-file",
              name: "fixture.txt",
              mediaType: "text/plain",
              size: 12,
            },
          ],
        }),
    });
    app.use(createI18n({ legacy: false, locale: "ru", messages }));

    const html = await renderToString(app);

    expect(html).toContain("fixture.txt");
    expect(html).not.toContain("attachment-composer__controls");
    expect(html).toContain("attachment-composer__remove");
  });

  it("блокирует снятие выбранного файла во время отправки", async () => {
    const store = vi.spyOn(draftStore, "createAttachmentSetDraftStore");
    store.mockReturnValue({
      state: () => ({ busy: false, references: ["attached-file"] }),
      reconcile: () => Promise.resolve(),
      retry: () => Promise.resolve(),
      finalize: () => Promise.resolve(undefined),
      reset: () => undefined,
    });

    try {
      const app = createSSRApp({
        render: () =>
          h(AttachmentComposer, {
            projectRef: "project_1",
            purpose: "RUN_INPUT",
            disabled: true,
            externalSelections: [
              {
                ref: "attached-file",
                name: "fixture.txt",
                mediaType: "text/plain",
                size: 12,
              },
            ],
          }),
      });
      app.use(createI18n({ legacy: false, locale: "ru", messages }));
      const html = await renderToString(app);
      expect(html).toMatch(
        /<button[^>]*attachment-composer__remove[^>]*disabled[^>]*aria-label="Убрать файл «fixture\.txt» из текущих вложений"/,
      );
    } finally {
      store.mockRestore();
    }
  });
});
