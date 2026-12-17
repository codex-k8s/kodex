import { createPinia, setActivePinia } from "pinia";
import {
  defineComponent,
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
import NewRunPage from "./NewRunPage.vue";

const targetRead = vi.hoisted(() => vi.fn());
vi.mock("@/features/new-run/api", () => ({ readNewRunTarget: targetRead }));
vi.mock("@/features/new-run/attachment-eligibility", () => ({
  loadAttachmentEligibility: () => Promise.resolve({ eligible: true }),
}));
vi.mock("@/features/telegram-notifications/api", () => ({
  readSubscription: () => Promise.resolve({ launchChannels: [] }),
}));
vi.mock("@/features/telegram-notifications/mattermost-api", () => ({
  readMattermostSubscription: () => Promise.resolve({}),
}));

interface FormState {
  form: { task: string; targetRef: string };
  attachmentComposer: Ref<{ finalize(): Promise<string>; clear(): void }>;
  canSubmit: Ref<boolean>;
  submit(): Promise<void>;
}

afterEach(() => vi.unstubAllGlobals());

it.each(["owner", "unmount", "revoked", "project"] as const)(
  "после входа восстанавливает черновик запуска и не отправляет его при смене контекста %s",
  async (change) => {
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
      "/projects/prj_fixture/runs/new?chat=1&targetType=AGENT&targetRef=agt_fixture";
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
      expect(launch).not.toHaveBeenCalled();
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
