import { createPinia, setActivePinia } from "pinia";
import {
  defineComponent,
  nextTick,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { createI18n } from "vue-i18n";
import { afterEach, expect, it, vi } from "vitest";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { callbackReturnPath } from "@/features/session/callback";
import {
  recordLoginReturnPath,
  takeLoginReturnPath,
} from "@/features/session/login-return";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createDeferred } from "@/test-utils/create-deferred";
import { memoryStorage } from "@/test-utils/memory-storage";
import type { Project, Run } from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";
import NewRunPage from "./NewRunPage.vue";

const targetRead = vi.hoisted(() => vi.fn());
vi.mock("@/features/new-run/api", () => ({ readNewRunTarget: targetRead }));
const checkEligibility = vi.hoisted(() => vi.fn());
vi.mock("@/features/new-run/attachment-eligibility", () => ({
  loadAttachmentEligibility: checkEligibility,
}));
vi.mock("@/features/telegram-notifications/api", () => ({
  readSubscription: () => Promise.resolve({ launchChannels: [] }),
}));
vi.mock("@/features/telegram-notifications/mattermost-api", () => ({
  readMattermostSubscription: () => Promise.resolve({}),
}));

interface FormState {
  form: { task: string; title: string; targetRef: string };
  selectedArtifactItems: Ref<{ ref: string }[]>;
  inputContext(): string;
  setSessionMode(mode: "NEW" | "CONTINUE"): void;
  selectSession(run: Run): void;
  attachmentComposer: Ref<{ finalize(): Promise<string>; clear(): void }>;
  attachmentState: Ref<{ folderMap?: string; count: number }>;
  folderTask: Ref<string | undefined>;
  imageReviewRequired: Ref<boolean>;
  modelChoice: Ref<string>;
  attachmentEligibility: Ref<
    { eligible: boolean; modelChoices?: { ref: string }[] } | undefined
  >;
  canSubmit: Ref<boolean>;
  submit(): Promise<void>;
}

afterEach(() => vi.unstubAllGlobals());

it.each([
  "owner",
  "unmount",
  "revoked",
  "project",
  "queued",
  "review-revoked",
  "review",
  "unknown",
  "stale",
  "folder",
  "model-choice",
  "retry-model-with-file",
  "continuation-drafts",
  "folder-revoked",
  "folder-stale",
  "folder-missing",
] as const)(
  "после входа восстанавливает черновик и исключает самопроизвольную отправку при %s",
  async (change) => {
    checkEligibility
      .mockReset()
      .mockResolvedValue(
        change === "queued"
          ? { eligible: false, reason: "RUNTIME_NOT_READY" }
          : { eligible: true, reason: "AVAILABLE" },
      );
    const storage = memoryStorage();
    vi.stubGlobal(
      "window",
      Object.assign(new EventTarget(), { sessionStorage: storage }),
    );
    const pinia = createPinia();
    setActivePinia(pinia);
    const platform = usePlatformStore();
    platform.bootstrap = {
      organizationRef: "org_fixture",
      currentUser: { ref: "usr_fixture" },
    } as NonNullable<typeof platform.bootstrap>;
    useRealtimeStore().platformState.state = "live";
    vi.spyOn(platform, "loadProject").mockImplementation((ref) => {
      platform.projects[ref] = { ref, nextActions: ["CREATE_RUN"] } as Project;
      return Promise.resolve();
    });
    const launch = vi
      .spyOn(platform, "launch")
      .mockResolvedValue({ ref: "run_fixture" } as Run);
    targetRead.mockReset().mockResolvedValue({
      ref: "agt_fixture",
      projectRef: "prj_fixture",
      enabled: true,
      nextActions: ["LAUNCH"],
    });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        {
          path: "/projects/:projectRef/runs/new",
          name: "new-run",
          component: NewRunPage,
        },
        {
          path: "/projects/:projectRef/runs/:runRef",
          name: "project-run",
          component: { render: () => null },
        },
      ],
    });
    const path =
      change === "continuation-drafts"
        ? "/projects/prj_fixture/runs/new?targetType=AGENT&targetRef=agt_fixture"
        : "/projects/prj_fixture/runs/new?chat=1&targetType=AGENT&targetRef=agt_fixture";
    await router.push(path);
    let form!: FormState;
    const mount = () => {
      const component = NewRunPage as unknown as {
        setup(props: object, context: SetupContext): FormState;
      };
      const app = createNoopRenderer().createApp(
        defineComponent({
          setup(props, context) {
            form = component.setup(props, context);
            return () => null;
          },
        }),
      );
      app.provide(ssrContextKey, { modules: new Set<string>() });
      app
        .use(pinia)
        .use(router)
        .use(
          createI18n({
            legacy: false,
            locale: "ru",
            missingWarn: false,
            fallbackWarn: false,
          }),
        );
      app.mount({});
      return app;
    };
    const before = mount();
    form.form.task = "Черновик до входа";
    const model = "choice_" + "1".repeat(64);
    const attachment = {
      finalize: () => Promise.resolve("aset_final"),
      clear: vi.fn(),
    };
    const resume = vi.spyOn(platform, "continueSession");
    const previous = { ref: "run_first", sessionRef: "ses_first" } as Run;
    const second = { ref: "run_second", sessionRef: "ses_second" } as Run;
    if (change === "continuation-drafts") {
      await vi.waitFor(() => expect(form.canSubmit.value).toBe(true));
      checkEligibility.mockResolvedValue({
        eligible: true,
        modelChoices: [{ ref: model }],
      });
      form.form.title = "Новая работа";
      form.setSessionMode("CONTINUE");
      form.selectSession(previous);
      expect(form.form.title).toBe("");
      expect(form.form.task).toBe("");
      form.form.task = "Продолжение первой работы";
      form.modelChoice.value = model;
      await vi.waitFor(() => expect(form.canSubmit.value).toBe(true));
      resume.mockRejectedValueOnce(new Error("Lost response"));
      await form.submit();
      expect(resume).toHaveBeenCalledOnce();
      expect(resume.mock.calls[0]?.[2]).toBeTruthy();
    }
    if (change === "retry-model-with-file") {
      await vi.waitFor(() => expect(form.canSubmit.value).toBe(true));
      const eligibility = { eligible: true, modelChoices: [{ ref: model }] };
      checkEligibility.mockResolvedValue(eligibility);
      form.attachmentEligibility.value = eligibility;
      form.modelChoice.value = model;
      form.attachmentComposer.value = attachment;
      launch.mockRejectedValueOnce(new Error("Lost response"));
      await form.submit();
      expect(launch).toHaveBeenCalledOnce();
      expect(launch.mock.calls[0]?.[0]).toMatchObject({
        modelChoiceRef: model,
        attachmentSetRef: "aset_final",
      });
      expect(launch.mock.calls[0]?.[1]).toBeTruthy();
      expect(attachment.clear).not.toHaveBeenCalled();
    }
    recordLoginReturnPath(storage, {
      state: "fresh",
      path: path + "&code=ignored",
    });
    before.unmount();
    const returnPath = takeLoginReturnPath(storage, "fresh");
    await router.replace(
      callbackReturnPath(
        { kind: "login", returnPath },
        true,
        (value) => router.resolve(value).name === "new-run",
      ),
    );
    const after = mount();
    try {
      await vi.waitFor(() => expect(form.canSubmit.value).toBe(true));
      expect(form.form.task).toBe("Черновик до входа");
      if (change === "continuation-drafts") {
        expect(form.form.title).toBe("Новая работа");
        expect(form.modelChoice.value).toBe("");
        expect(launch).not.toHaveBeenCalled();
        expect(resume).toHaveBeenCalledOnce();
        form.setSessionMode("CONTINUE");
        form.selectSession(second);
        expect(form.form.task).toBe("");
        expect(form.modelChoice.value).toBe("");
        form.form.task = "Продолжение второй работы";
        resume.mockRejectedValueOnce(new Error("Lost response"));
        await form.submit();
        expect(resume.mock.calls[1]?.[0]).toBe(second.sessionRef);
        expect(resume.mock.calls[1]?.[2]).not.toBe(resume.mock.calls[0]?.[2]);
        form.attachmentComposer.value = attachment;
        const secondInput = form.inputContext();
        form.selectedArtifactItems.value = [{ ref: "art_second" }];
        form.selectSession(previous);
        expect(form.inputContext()).not.toBe(secondInput);
        expect(attachment.clear).not.toHaveBeenCalled();
        expect(form.selectedArtifactItems.value).toEqual([]);
        form.attachmentComposer.value = {
          finalize: () => Promise.resolve(""),
          clear: vi.fn(),
        };
        expect(form.form.task).toBe("Продолжение первой работы");
        expect(form.modelChoice.value).toBe(model);
        await vi.waitFor(() => expect(form.canSubmit.value).toBe(true));
        const delayed = createDeferred<Run>();
        resume.mockReturnValueOnce(delayed.promise);
        const retry = form.submit();
        await vi.waitFor(() => expect(resume).toHaveBeenCalledTimes(3));
        expect(resume.mock.calls[2]).toEqual(resume.mock.calls[0]);
        form.setSessionMode("NEW");
        delayed.resolve(previous);
        await retry;
        expect(router.currentRoute.value.name).toBe("new-run");
        expect(form.form.task).toBe("Черновик до входа");
        expect(form.form.title).toBe("Новая работа");
        return;
      }
      if (change === "retry-model-with-file") {
        expect(form.modelChoice.value).toBe(model);
        expect(launch).toHaveBeenCalledOnce();
        form.attachmentComposer.value = attachment;
        await form.submit();
        expect(launch).toHaveBeenCalledTimes(2);
        expect(launch.mock.calls[1]).toEqual(launch.mock.calls[0]);
        expect(attachment.clear).toHaveBeenCalledOnce();
        expect(form.modelChoice.value).toBe("");
        expect(form.form.task).toBe("");
        return;
      }
      expect(launch).not.toHaveBeenCalled();
      if (change === "model-choice") {
        const ref = "choice_" + "1".repeat(64);
        form.attachmentEligibility.value = {
          eligible: false,
          modelChoices: [{ ref }],
        };
        form.modelChoice.value = "unavailable";
        await form.submit();
        expect(launch).not.toHaveBeenCalled();
        form.modelChoice.value = ref;
        await form.submit();
        expect(launch).toHaveBeenCalledOnce();
        expect(launch.mock.calls[0]?.[0]).toMatchObject({
          modelChoiceRef: ref,
        });
        return;
      }
      if (change.startsWith("folder")) {
        await vi.waitFor(() =>
          expect(form.folderTask.value).toBe("Черновик до входа"),
        );
        const map = "Данные\n1. Выбор/А/отчёт.txt";
        form.attachmentState.value.folderMap = map;
        form.attachmentState.value.count = 1;
        const prepared = createDeferred<string>();
        const finalize = vi.fn(() => prepared.promise);
        const clear = vi.fn();
        form.attachmentComposer.value = { finalize, clear };
        const pending = form.submit();
        expect(finalize).toHaveBeenCalledWith(map);
        if (change === "folder-revoked")
          form.attachmentEligibility.value = { eligible: false };
        if (change === "folder-stale")
          form.attachmentState.value.folderMap = "other";
        prepared.resolve(change === "folder-missing" ? "" : "aset");
        await pending;
        if (change === "folder") {
          expect(launch).toHaveBeenCalledOnce();
          expect(launch.mock.calls[0]?.[0]).toMatchObject({
            title: "Черновик до входа",
            task: "~~~\n" + map + "\n~~~\n\nЧерновик до входа",
            attachmentSetRef: "aset",
          });
          expect(clear).toHaveBeenCalledOnce();
        } else {
          expect(launch).not.toHaveBeenCalled();
          expect(clear).not.toHaveBeenCalled();
          expect(form.form.task).toBe("Черновик до входа");
        }
        return;
      }
      if (change === "queued") {
        expect(form.attachmentEligibility.value?.eligible).toBe(false);
        form.attachmentState.value.count = 1;
        expect(form.canSubmit.value).toBe(false);
        form.attachmentState.value.count = 0;
        launch.mockResolvedValueOnce({
          ref: "run_fixture",
          state: "QUEUED",
          queueReason: "PREPARING_IMAGES",
        } as Run);
        await form.submit();
        expect(router.currentRoute.value.fullPath).toBe(
          "/projects/prj_fixture/runs/run_fixture?chat=1",
        );
        expect(form.form.task).toBe("");
        expect(form.imageReviewRequired.value).toBe(false);
        platform.roleImageRealtimeRevision++;
        window.dispatchEvent(new Event("focus"));
        await nextTick();
        expect(launch).toHaveBeenCalledOnce();
        return;
      }
      if (
        change === "review-revoked" ||
        change === "review" ||
        change === "unknown" ||
        change === "stale"
      ) {
        const clear = vi.fn();
        form.attachmentComposer.value = {
          finalize: () => Promise.resolve(""),
          clear,
        };
        const failure = new AppProblem({
          status: change === "unknown" ? 503 : 409,
          kind: change === "unknown" ? "unavailable" : "conflict",
          code: "ROLE_IMAGE_REVIEW_REQUIRED",
          retryable: change === "unknown",
        });
        const response = createDeferred<Run>();
        launch.mockReturnValueOnce(response.promise);
        checkEligibility.mockClear();
        const submission = form.submit();
        await vi.waitFor(() => expect(launch).toHaveBeenCalledOnce());
        if (change === "stale") {
          form.form.targetRef = "agt_other";
          form.form.targetRef = "agt_fixture";
          checkEligibility.mockClear();
        }
        response.reject(failure);
        await submission;
        await nextTick();
        expect(form.form.task).toBe("Черновик до входа");
        expect(clear).not.toHaveBeenCalled();
        if (change === "unknown" || change === "stale") {
          expect(form.imageReviewRequired.value).toBe(false);
          window.dispatchEvent(new Event("focus"));
          expect(checkEligibility).not.toHaveBeenCalled();
          expect(launch).toHaveBeenCalledOnce();
          return;
        }
        expect(form.imageReviewRequired.value).toBe(true);
        expect(checkEligibility).toHaveBeenCalledOnce();
        platform.roleImageRealtimeRevision++;
        await nextTick();
        expect(checkEligibility).toHaveBeenCalledTimes(2);
        const stale = createDeferred<{ eligible: boolean }>();
        checkEligibility.mockReturnValueOnce(stale.promise);
        window.dispatchEvent(new Event("focus"));
        const oldSignal = checkEligibility.mock.calls[2]?.[1] as AbortSignal;
        window.dispatchEvent(new Event("focus"));
        expect(oldSignal.aborted).toBe(true);
        stale.resolve({ eligible: false });
        await nextTick();
        expect(form.attachmentEligibility.value?.eligible).toBe(true);
        expect(launch).toHaveBeenCalledOnce();
        expect(clear).not.toHaveBeenCalled();
        if (change === "review-revoked") {
          const project = platform.projects.prj_fixture;
          if (!project) throw new Error("Missing test project");
          project.nextActions = [];
          await nextTick();
          window.dispatchEvent(new Event("focus"));
          expect(form.imageReviewRequired.value).toBe(false);
          expect(checkEligibility).toHaveBeenCalledTimes(4);
          expect(form.form.task).toBe("Черновик до входа");
          return;
        }
        await form.submit();
        expect(launch).toHaveBeenCalledTimes(2);
        expect(launch.mock.calls[1]).toEqual(launch.mock.calls[0]);
        expect(clear).toHaveBeenCalledOnce();
        expect(form.form.task).toBe("");
        return;
      }
      const prepared = createDeferred<string>();
      form.attachmentComposer.value = {
        finalize: () => prepared.promise,
        clear: vi.fn(),
      };
      const pending = form.submit();
      if (change === "owner") platform.bootstrap.currentUser.ref = "usr_other";
      if (change === "unmount") after.unmount();
      if (change === "revoked" && platform.projects.prj_fixture)
        platform.projects.prj_fixture.nextActions = [];
      if (change === "project")
        await router.replace(path.replace("prj_fixture", "prj_other"));
      prepared.resolve("");
      await pending;
      expect(launch).not.toHaveBeenCalled();
      if (change === "owner" || change === "project")
        expect(form.form.task).toBe("");
      if (change === "revoked")
        expect(form.form.task).toBe("Черновик до входа");
    } finally {
      if (change !== "unmount") after.unmount();
    }
  },
);
