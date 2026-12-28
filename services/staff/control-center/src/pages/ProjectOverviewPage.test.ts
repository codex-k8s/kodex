import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  reactive,
  ref,
  ssrContextKey,
  type ComputedRef,
  type Ref,
  type SetupContext,
} from "vue";

import type {
  Project,
  ProjectInput,
} from "@/shared/api/generated/openapi/types.gen";
import { AppProblem } from "@/shared/api/problem";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";

import ProjectOverviewPage from "./ProjectOverviewPage.vue";

vi.mock("vue-router", () => ({
  useRoute: () => ({ params: { projectRef: project.ref }, query: {} }),
}));
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => store,
}));
vi.mock("@/features/realtime/store", () => ({
  useRealtimeStore: () => ({ platformState: connection }),
}));
vi.mock("@/features/runtime/store", () => ({
  useRuntimeStore: () => ({ environments: {} }),
}));

const project: Project = {
  ref: "prj_fixture",
  version: 3,
  name: "Проект",
  purpose: "Исходное назначение",
  language: "ru",
  lifecycle: "ACTIVE",
  agentCount: 0,
  workflowCount: 0,
  activeRunCount: 0,
  pendingGateCount: 0,
  integrationState: "NONE",
  updatedAt: "2026-12-01T10:00:00Z",
  nextActions: ["EDIT"],
};

const connection = reactive({ state: "live", problemCode: "" });
const snapshotAvailable = ref(true);
const store = {
  projects: reactive<Record<string, Project>>({ [project.ref]: project }),
  realtimeSnapshot: () => (snapshotAvailable.value ? {} : undefined),
  saveProject: vi.fn(),
  loadProject: vi.fn(),
};
const disposers: Array<() => void> = [];

interface SettingsState {
  projectUnavailable: ComputedRef<boolean>;
  canEditProject: ComputedRef<boolean>;
  settingsTarget: Ref<Project | undefined>;
  settingsForm: ProjectInput;
  settingsValid: Ref<boolean>;
  settingsProblem: Ref<AppProblem | undefined>;
  canSaveSettings: ComputedRef<boolean>;
  openProjectSettings: () => void;
  saveProjectSettings: () => Promise<void>;
}

function mountSettings(): SettingsState {
  let state!: SettingsState;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = (
          ProjectOverviewPage as unknown as {
            setup: (props: object, context: SetupContext) => SettingsState;
          }
        ).setup({}, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  disposers.push(() => app.unmount());
  return state;
}

describe("Настройки проекта", () => {
  beforeEach(() => {
    store.projects[project.ref] = project;
    connection.state = "live";
    connection.problemCode = "";
    snapshotAvailable.value = true;
    store.saveProject.mockReset().mockResolvedValue(project);
    store.loadProject.mockReset().mockResolvedValue(undefined);
  });

  afterEach(() => {
    disposers.splice(0).forEach((dispose) => dispose());
  });

  it("отличает недоступный проект от ожидания снимка и проекта без запусков", () => {
    snapshotAvailable.value = false;
    delete store.projects.prj_fixture;
    const state = mountSettings();
    expect(state.projectUnavailable.value).toBe(false);
    connection.state = "offline";
    connection.problemCode = "PLATFORM_UNAVAILABLE";
    expect(state.projectUnavailable.value).toBe(true);
    connection.state = "live";
    snapshotAvailable.value = true;
    expect(state.projectUnavailable.value).toBe(true);
    store.projects[project.ref] = project;
    expect(state.projectUnavailable.value).toBe(false);
  });

  it("доступны только после снимка проекта с действием EDIT", () => {
    snapshotAvailable.value = false;
    const state = mountSettings();
    expect(state.canEditProject.value).toBe(false);
    state.openProjectSettings();
    expect(state.settingsTarget.value).toBeUndefined();

    store.projects[project.ref] = { ...project, nextActions: [] };
    snapshotAvailable.value = true;
    expect(state.canEditProject.value).toBe(false);
    state.openProjectSettings();
    expect(state.settingsTarget.value).toBeUndefined();
  });

  it("сохраняет новые поля с точной версией открытой формы", async () => {
    const state = mountSettings();
    state.openProjectSettings();
    state.settingsValid.value = true;
    expect(state.canSaveSettings.value).toBe(false);

    state.settingsForm.name = "Обновлённый проект";
    state.settingsForm.purpose = "Обновлённое назначение";
    state.settingsForm.language = "en";
    await state.saveProjectSettings();

    expect(store.saveProject).toHaveBeenCalledExactlyOnceWith(
      {
        name: "Обновлённый проект",
        purpose: "Обновлённое назначение",
        language: "en",
      },
      project,
    );
    expect(state.settingsTarget.value).toBeUndefined();
  });

  it("сохраняет черновик при конфликте и не подменяет версию автоматически", async () => {
    const state = mountSettings();
    state.openProjectSettings();
    state.settingsValid.value = true;
    state.settingsForm.name = "Мой черновик";
    const newer = { ...project, name: "Сохранённое изменение", version: 4 };
    store.projects[project.ref] = newer;
    store.saveProject.mockRejectedValueOnce(
      new AppProblem({
        status: 409,
        code: "VERSION_CONFLICT",
        kind: "conflict",
        retryable: false,
      }),
    );

    await state.saveProjectSettings();
    expect(store.saveProject).toHaveBeenCalledExactlyOnceWith(
      {
        name: "Мой черновик",
        purpose: project.purpose,
        language: project.language,
      },
      project,
    );
    expect(state.settingsForm.name).toBe("Мой черновик");
    expect(state.settingsProblem.value?.kind).toBe("conflict");
    expect(state.canSaveSettings.value).toBe(false);
    expect(store.loadProject).toHaveBeenCalledExactlyOnceWith(project.ref);

    await state.saveProjectSettings();
    expect(store.saveProject).toHaveBeenCalledTimes(1);
    state.openProjectSettings();
    expect(state.settingsForm.name).toBe(newer.name);
    expect(state.settingsTarget.value?.version).toBe(newer.version);
  });
});
