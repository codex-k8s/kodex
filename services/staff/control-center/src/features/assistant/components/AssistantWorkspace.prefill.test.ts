import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { transpile } from "typescript";
import { computed, effectScope, nextTick, reactive, ref, watch } from "vue";
import { describe, expect, it, vi } from "vitest";
import { tabOwnerKey, useTabValue } from "@/shared/lib/tab-state";
import { AppProblem } from "@/shared/api/problem";
import { createDeferred } from "@/test-utils/create-deferred";

const source = readFileSync(
  new URL("./AssistantWorkspace.vue", import.meta.url),
  "utf8",
);
const prefillSource = source.slice(
  source.indexOf("const contextIdentity = computed"),
  source.indexOf("function hydrateFromRealtimeSnapshot"),
);
class OpenEvent {
  constructor(public detail: unknown) {}
}

function workspace(
  assistantScope: "SYSTEM" | "PROJECT" = "SYSTEM",
  storage = new Map<string, string>(),
) {
  const scope = effectScope();
  const store = reactive({
    assistantScope,
    activeAssistantRef: "assistant_one",
    selectedRef: "conversation_old" as string | undefined,
    loading: false,
  });
  const props = reactive({ context: "screen_one", projectRef: "project_one" });
  const platform = reactive({
    assistant: {} as object | undefined,
    assistantRealtimeScopeKey: "project_one",
    bootstrap: {
      organizationRef: "org_fixture",
      currentUser: { ref: "user_fixture" },
    },
  });
  function useDraftStorage<T>(
    owner: () => string,
    context: () => string,
    name: string,
    initial: T,
    decode: (value: unknown) => T,
  ) {
    return useTabValue(owner, context, name, initial, decode, () => ({
      getItem: (key) => storage.get(key) ?? null,
      setItem: (key, value) => storage.set(key, value),
    }));
  }
  const open = ref(true);
  const focus = vi.fn();
  const requestConfirmation = vi.fn(() => Promise.resolve(true));
  const bindings = scope.run(
    () =>
      runInNewContext(
        transpile(
          `${prefillSource}\n({handleOpenAssistant, prefillGeneration, message, currentDraftKey, draftOwner, readMessageDraft, writeMessageDraft})`,
        ),
        {
          computed,
          ref,
          watch,
          nextTick,
          props,
          store,
          platform,
          tabOwnerKey,
          useTabValue: useDraftStorage,
          open,
          composer: ref({ focus }),
          requestConfirmation,
          assistantContextIdentity: (context: string) => context,
          CustomEvent: OpenEvent,
          show: async () => nextTick(),
          t: (key: string, values?: Record<string, unknown>) =>
            `${key}${values ? JSON.stringify(values) : ""}`,
          isAssistantSettingsRequest: () => false,
          isAssistantSetupRequest: (value: { kind?: string } | undefined) =>
            value?.kind === "SETUP",
          isAssistantRoleImageBuildDebugRequest: (
            value: { kind?: string } | undefined,
          ) => value?.kind === "ROLE_IMAGE_BUILD_DEBUG",
          isAssistantRunDebugRequest: (value: { kind?: string } | undefined) =>
            value?.kind === "RUN_DEBUG",
        },
      ) as {
        handleOpenAssistant: (event: OpenEvent) => void;
        prefillGeneration: { value: number };
        message: { value: string };
        currentDraftKey: { readonly value: string };
        draftOwner: () => string;
        readMessageDraft: (key: string) => string;
        writeMessageDraft: (key: string, value: string) => void;
      },
  );
  if (!bindings) throw new Error("Workspace prefill setup is missing");
  return {
    store,
    props,
    platform,
    message: bindings.message,
    currentDraftKey: bindings.currentDraftKey,
    draftOwner: bindings.draftOwner,
    readMessageDraft: bindings.readMessageDraft,
    writeMessageDraft: bindings.writeMessageDraft,
    prefillGeneration: bindings.prefillGeneration,
    open,
    focus,
    requestConfirmation,
    publish: (revisionRef = "mrev_one") =>
      bindings.handleOpenAssistant(
        new OpenEvent({ configurationRef: "mcfg_one", revisionRef }),
      ),
    dispose: () => {
      ++bindings.prefillGeneration.value;
      scope.stop();
    },
  };
}

async function settle() {
  for (let index = 0; index < 8; index += 1) await nextTick();
}

function creationWorkspace(supportReadOnly = false) {
  const view = workspace();
  let resolveCreate!: () => void;
  let rejectCreate!: (error: Error) => void;
  const creation = new Promise<void>((resolve, reject) => {
    resolveCreate = resolve;
    rejectCreate = reject;
  });
  const store = Object.assign(view.store, {
    busy: false,
    assistant: { nextActions: ["ADD_TURN"] },
    selectedConversation: { state: "ACTIVE" },
    historyQuery: "",
    historyState: "ACTIVE",
    conversationCreationReady: true,
    startConversation: vi.fn(async () => {
      store.busy = true;
      try {
        await creation;
        store.selectedRef = "conversation_created";
      } finally {
        store.busy = false;
      }
    }),
    send: vi.fn(async () => {
      store.busy = true;
      try {
        await Promise.resolve();
      } finally {
        store.busy = false;
      }
    }),
  });
  const clear = vi.fn();
  const finalize = vi.fn<() => Promise<string | undefined>>(() =>
    Promise.resolve(undefined),
  );
  const assistantAttachmentOwner = ref("fixture-owner");
  const startingConversation = ref(false);
  const creationSource = source.slice(
    source.indexOf("async function startConversation()"),
    source.indexOf("async function handleStoreMutation("),
  );
  const sendingSource = source.slice(
    source.indexOf("async function send("),
    source.indexOf("async function stopActiveTurn()"),
  );
  const availabilitySource = source.slice(
    source.indexOf("const canSend = computed("),
    source.indexOf("const isRunContext = computed("),
  );
  const updateSource =
    source.match(
      /function updateMessage\(value: string\): void \{[^]*?\n\}/,
    )?.[0] ??
    "function updateMessage(value: string): void { message.value = value; }";
  const bindings = runInNewContext(
    transpile(
      `${availabilitySource}\n${creationSource}\n${sendingSource}\n${updateSource}\n({startConversation, send, updateMessage, canSend, canStartConversation})`,
    ),
    {
      computed,
      nextTick,
      store,
      supportReadOnly,
      props: { live: true },
      route: { fullPath: "/projects/project_one" },
      requestedConversationRef: ref(null),
      assistantRuntimeState: ref("READY"),
      projectAssistantCanRun: ref(true),
      canCreateConversation: ref(true),
      attachmentState: ref({ ready: true }),
      startingConversation,
      prefillGeneration: view.prefillGeneration,
      open: view.open,
      historyOpen: ref(false),
      titleEditing: ref(false),
      openPlanRef: ref<string>(),
      contextIdentity: computed(() => view.props.context),
      currentDraftKey: view.currentDraftKey,
      draftOwner: view.draftOwner,
      readMessageDraft: view.readMessageDraft,
      writeMessageDraft: view.writeMessageDraft,
      message: view.message,
      assistantAttachmentOwner,
      attachmentComposer: ref({ clear, finalize }),
      composer: ref({ focus: view.focus }),
      scrollToLatest: vi.fn(),
      handleStoreMutation: async (operation: () => Promise<unknown>) => {
        try {
          await operation();
          return true;
        } catch {
          return false;
        }
      },
    },
  ) as {
    startConversation(): Promise<void>;
    send(): Promise<void>;
    updateMessage(value: string): void;
    canSend: { value: boolean };
    canStartConversation: { value: boolean };
  };
  return {
    ...view,
    ...bindings,
    store,
    assistantAttachmentOwner,
    clear,
    finalize,
    resolveCreate,
    rejectCreate,
  };
}

describe("Возврат рецепта запуска на доработку", () => {
  function revisionRequest() {
    const plan = {
      ref: "plan_fixture",
      conversationRef: "conversation_fixture",
      revision: 3,
      auditSummary: "Проверка процесса",
      operations: [{ selected: true, type: "LAUNCH_RUN" }],
    };
    const decision = createDeferred();
    const openPlanRef = ref<string | undefined>(plan.ref);
    const message = ref("Сохранённое замечание");
    const contextIdentity = ref("project_fixture");
    const store = {
      busy: false,
      selectedConversation: { ref: plan.conversationRef, state: "ACTIVE" },
      reject: vi.fn(() => decision.promise),
      send: vi.fn(),
    };
    const closePlan = vi.fn(() => {
      openPlanRef.value = undefined;
      return Promise.resolve();
    });
    const focus = vi.fn();
    const rejectionSource = source.slice(
      source.indexOf("async function requestPlanChanges()"),
      source.indexOf("function documentPointerDown("),
    );
    const mutationSource = source.slice(
      source.indexOf("async function handleStoreMutation("),
      source.indexOf("function temporaryConversationTitle("),
    );
    const request = runInNewContext(
      transpile(`${mutationSource}\n${rejectionSource}\nrequestPlanChanges`),
      {
        AppProblem,
        currentPlan: ref(plan),
        openPlanRef,
        contextIdentity,
        store,
        planVariantNumber: () => 1,
        closePlan,
        message,
        nextTick,
        composer: ref({ focus }),
        t: (_key: string, values: { planRef: string; revision: number }) =>
          `${values.planRef} ${String(values.revision)}: `,
      },
    ) as () => Promise<void>;
    return {
      plan,
      decision,
      openPlanRef,
      contextIdentity,
      store,
      closePlan,
      focus,
      message,
      request,
    };
  }

  it("ждёт отказа владельца, сохраняет замечание и оставляет отправку пользователю", async () => {
    const view = revisionRequest();
    const request = view.request();
    expect(view.store.reject).toHaveBeenCalledWith(view.plan);
    expect(view.closePlan).not.toHaveBeenCalled();
    expect(view.message.value).toBe("Сохранённое замечание");
    view.decision.resolve();
    await request;
    expect(view.openPlanRef.value).toBeUndefined();
    expect(view.message.value).toBe("plan_fixture 3: Сохранённое замечание");
    expect(view.focus).toHaveBeenCalledOnce();
    expect(view.store.send).not.toHaveBeenCalled();
  });

  it("при конфликте редакции оставляет форму и черновик на месте", async () => {
    const view = revisionRequest();
    const request = view.request();
    view.decision.reject(
      new AppProblem({
        status: 409,
        code: "VERSION_MISMATCH",
        retryable: false,
        kind: "conflict",
      }),
    );
    await request;
    expect(view.openPlanRef.value).toBe(view.plan.ref);
    expect(view.closePlan).not.toHaveBeenCalled();
    expect(view.message.value).toBe("Сохранённое замечание");
  });

  it("не записывает черновик в другой проект после поздней квитанции", async () => {
    const view = revisionRequest();
    const request = view.request();
    view.contextIdentity.value = "project_other";
    view.decision.resolve();
    await request;
    expect(view.closePlan).not.toHaveBeenCalled();
    expect(view.message.value).toBe("Сохранённое замечание");
  });
});

describe("AssistantWorkspace создание диалога", () => {
  it("оставляет текст при отзыве возможности во время подготовки вложения", async () => {
    const view = creationWorkspace();
    try {
      let finish!: () => void;
      view.finalize.mockReturnValue(
        new Promise((resolve) => {
          finish = () => resolve("attach_fixture");
        }),
      );
      view.updateMessage("Текст с вложением");
      const sending = view.send();
      view.assistantAttachmentOwner.value = "";
      finish();
      await sending;
      expect(view.store.send).not.toHaveBeenCalled();
      expect(view.message.value).toBe("Текст с вложением");
      await view.send();
      expect(view.store.send).toHaveBeenCalledWith(
        "Текст с вложением",
        undefined,
        "QUEUE",
      );
    } finally {
      view.dispose();
    }
  });

  it("сохраняет черновик и запрещает отправку и новый диалог при просмотре от имени участника", async () => {
    const view = creationWorkspace(true);
    try {
      view.message.value = "Черновик участника";
      expect(view.canSend.value).toBe(false);
      expect(view.canStartConversation.value).toBe(false);
      await view.startConversation();
      await view.send();
      expect(view.store.startConversation).not.toHaveBeenCalled();
      expect(view.finalize).not.toHaveBeenCalled();
      expect(view.store.send).not.toHaveBeenCalled();
      expect(view.message.value).toBe("Черновик участника");
    } finally {
      view.resolveCreate();
      view.dispose();
    }
  });

  it("блокирует поздний ввод и send при delayed create, затем принимает сообщение только нового диалога", async () => {
    const view = creationWorkspace();
    try {
      view.message.value = "Черновик прежнего диалога";
      const creating = view.startConversation();
      expect(view.canSend.value).toBe(false);
      view.updateMessage("Ввод до ответа create");
      await view.send();
      expect(view.store.send).not.toHaveBeenCalled();
      expect(view.message.value).toBe("Черновик прежнего диалога");
      view.resolveCreate();
      await creating;
      expect(view.message.value).toBe("");
      expect(view.canSend.value).toBe(true);
      view.updateMessage("Первое сообщение нового диалога");
      await view.send();
      expect(view.store.send).toHaveBeenCalledOnce();
      expect(view.store.send).toHaveBeenCalledWith(
        "Первое сообщение нового диалога",
        undefined,
        "QUEUE",
      );
      view.store.selectedRef = "conversation_old";
      expect(view.message.value).toBe("Черновик прежнего диалога");
    } finally {
      view.resolveCreate();
      view.dispose();
    }
  });

  it("не запускает второй create при повторном клике", async () => {
    const view = creationWorkspace();
    try {
      const first = view.startConversation();
      const second = view.startConversation();
      view.resolveCreate();
      await Promise.all([first, second]);
      expect(view.store.startConversation).toHaveBeenCalledOnce();
    } finally {
      view.resolveCreate();
      view.dispose();
    }
  });

  it("повторный send после delayed finalize создаёт только одну отправку", async () => {
    const view = creationWorkspace();
    let finish!: () => void;
    const attachments = new Promise<undefined>((resolve) => {
      finish = () => resolve(undefined);
    });
    try {
      view.finalize.mockReturnValue(attachments);
      view.updateMessage("Одно сообщение");
      const first = view.send();
      const second = view.send();
      finish();
      await Promise.all([first, second]);
      expect(view.store.send).toHaveBeenCalledOnce();
      expect(view.message.value).toBe("");
    } finally {
      finish();
      view.dispose();
    }
  });

  it("поздний finalize не отправляет сообщение после смены диалога", async () => {
    const view = creationWorkspace();
    let finish!: () => void;
    const attachments = new Promise<undefined>((resolve) => {
      finish = () => resolve(undefined);
    });
    try {
      view.finalize.mockReturnValue(attachments);
      view.updateMessage("Черновик прежнего диалога");
      const sending = view.send();
      view.store.selectedRef = "conversation_other";
      view.updateMessage("Черновик другого диалога");
      finish();
      await sending;
      expect(view.store.send).not.toHaveBeenCalled();
      expect(view.message.value).toBe("Черновик другого диалога");
      expect(view.clear).not.toHaveBeenCalled();
      view.store.selectedRef = "conversation_old";
      expect(view.message.value).toBe("Черновик прежнего диалога");
    } finally {
      finish();
      view.dispose();
    }
  });

  it.each(["context", "scope", "close"])(
    "поздний create callback не очищает attachments и не возвращает focus после %s",
    async (change) => {
      const view = creationWorkspace();
      try {
        const creating = view.startConversation();
        if (change === "context") view.props.context = "screen_other";
        if (change === "scope") view.store.assistantScope = "PROJECT";
        if (change === "close") view.open.value = false;
        view.resolveCreate();
        await creating;
        expect(view.clear).not.toHaveBeenCalled();
        expect(view.focus).not.toHaveBeenCalled();
      } finally {
        view.resolveCreate();
        view.dispose();
      }
    },
  );

  it("ошибка create сохраняет прежний черновик и открывает composer", async () => {
    const view = creationWorkspace();
    try {
      view.message.value = "Незавершённый черновик";
      const creating = view.startConversation();
      view.rejectCreate(new Error("Synthetic creation failure"));
      await creating;
      expect(view.message.value).toBe("Незавершённый черновик");
      expect(view.canSend.value).toBe(true);
      view.updateMessage("Продолжение прежнего черновика");
      expect(view.message.value).toBe("Продолжение прежнего черновика");
    } finally {
      view.resolveCreate();
      view.dispose();
    }
  });
});

describe("AssistantWorkspace заполнение черновика", () => {
  it("восстанавливает черновики вкладки по диалогу и владельцу", () => {
    const storage = new Map<string, string>();
    const first = workspace("SYSTEM", storage);
    first.message.value = "Черновик первого диалога";
    first.store.selectedRef = "conversation_new";
    expect(first.message.value).toBe("");
    first.message.value = "Черновик второго диалога";
    first.dispose();

    const restored = workspace("SYSTEM", storage);
    try {
      expect(restored.message.value).toBe("Черновик первого диалога");
      restored.store.selectedRef = "conversation_new";
      expect(restored.message.value).toBe("Черновик второго диалога");
      restored.platform.bootstrap.currentUser.ref = "user_other";
      expect(restored.message.value).toBe("");
      restored.message.value = "Черновик другого владельца";
      restored.platform.bootstrap.currentUser.ref = "user_fixture";
      expect(restored.message.value).toBe("Черновик второго диалога");
    } finally {
      restored.dispose();
    }
  });

  it.each(["SYSTEM", "PROJECT"] as const)(
    "ждёт позднего выбора диалога %s и сохраняет изоляцию черновиков",
    async (assistantScope) => {
      const view = workspace(assistantScope);
      try {
        view.message.value = "Черновик прежнего диалога";
        view.store.loading = true;
        view.publish();
        await settle();
        expect(view.message.value).toBe("Черновик прежнего диалога");
        expect(view.requestConfirmation).not.toHaveBeenCalled();

        view.store.selectedRef = "conversation_restored";
        view.store.loading = false;
        await settle();
        const publication = view.message.value;
        expect(publication).toContain("assistant.publishIntegrationRequest");
        expect(publication).toContain('"configurationRef":"mcfg_one"');
        expect(view.requestConfirmation).not.toHaveBeenCalled();
        expect(view.focus).toHaveBeenCalledOnce();

        view.store.selectedRef = "conversation_old";
        expect(view.message.value).toBe("Черновик прежнего диалога");
        view.store.selectedRef = "conversation_restored";
        expect(view.message.value).toBe(publication);
      } finally {
        view.dispose();
      }
    },
  );

  it("ждёт первого SYSTEM снимка перед восстановлением выбранного диалога", async () => {
    const view = workspace();
    try {
      view.platform.assistant = undefined;
      view.store.selectedRef = undefined;
      view.publish();
      await settle();
      expect(view.message.value).toBe("");
      view.platform.assistant = {};
      view.store.selectedRef = "conversation_restored";
      await settle();
      expect(view.message.value).toContain(
        "assistant.publishIntegrationRequest",
      );
    } finally {
      view.dispose();
    }
  });

  it.each([true, false])(
    "подтверждает замену непустого черновика восстановленного диалога: %s",
    async (confirmed) => {
      const view = workspace();
      try {
        view.store.selectedRef = "conversation_restored";
        view.message.value = "Сохранённый черновик";
        view.store.selectedRef = "conversation_old";
        view.store.loading = true;
        view.requestConfirmation.mockResolvedValue(confirmed);
        view.publish();
        await settle();
        view.store.selectedRef = "conversation_restored";
        view.store.loading = false;
        await settle();
        expect(view.requestConfirmation).toHaveBeenCalledOnce();
        expect(view.message.value).toContain(
          confirmed
            ? "assistant.publishIntegrationRequest"
            : "Сохранённый черновик",
        );
      } finally {
        view.dispose();
      }
    },
  );

  it.each(["dialog", "text", "scope", "context", "close"])(
    "не применяет подтверждение после изменения %s",
    async (change) => {
      const view = workspace();
      let confirm!: (value: boolean) => void;
      try {
        view.message.value = "Исходный черновик";
        view.requestConfirmation.mockImplementation(
          () => new Promise<boolean>((resolve) => (confirm = resolve)),
        );
        view.publish();
        await settle();
        expect(view.requestConfirmation).toHaveBeenCalledOnce();
        if (change === "dialog") view.store.selectedRef = "conversation_other";
        if (change === "text") view.message.value = "Новый ручной текст";
        if (change === "scope") view.store.assistantScope = "PROJECT";
        if (change === "context") view.props.context = "screen_other";
        if (change === "close") view.open.value = false;
        const expectedMessage = view.message.value;
        confirm(true);
        await settle();
        expect(view.message.value).toBe(expectedMessage);
        expect(view.focus).not.toHaveBeenCalled();
      } finally {
        view.dispose();
      }
    },
  );

  it("при двух запросах во время загрузки применяет только последний", async () => {
    const view = workspace();
    try {
      view.store.loading = true;
      view.publish("mrev_first");
      await settle();
      view.publish("mrev_second");
      await settle();
      view.store.selectedRef = "conversation_restored";
      view.store.loading = false;
      await settle();
      expect(view.message.value).toContain("mrev_second");
      expect(view.message.value).not.toContain("mrev_first");
      expect(view.focus).toHaveBeenCalledOnce();
    } finally {
      view.dispose();
    }
  });

  it.each(["scope", "context", "close"])(
    "отменяет ожидающее заполнение после выхода и возврата: %s",
    async (change) => {
      const view = workspace();
      try {
        view.store.loading = true;
        view.publish();
        await settle();
        if (change === "scope") {
          view.store.assistantScope = "PROJECT";
          view.store.assistantScope = "SYSTEM";
        }
        if (change === "context") {
          view.props.context = "screen_other";
          view.props.context = "screen_one";
        }
        if (change === "close") {
          view.open.value = false;
          view.open.value = true;
        }
        view.store.loading = false;
        await settle();
        expect(view.message.value).toBe("");
        expect(view.requestConfirmation).not.toHaveBeenCalled();
        expect(view.focus).not.toHaveBeenCalled();
      } finally {
        view.dispose();
      }
    },
  );
});
