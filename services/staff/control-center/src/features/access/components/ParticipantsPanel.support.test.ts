import {
  defineComponent,
  nextTick,
  reactive,
  ref,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { afterEach, expect, it, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { createDeferred } from "@/test-utils/create-deferred";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import type {
  AccessSubject,
  Membership,
} from "@/shared/api/generated/openapi/types.gen";
import { fetchAccessSubjects, fetchPlatformMembershipPage } from "../api";
import ParticipantsPanel from "./ParticipantsPanel.vue";

vi.mock("../api", () => ({
  fetchAccessSubjects: vi.fn(),
  fetchPlatformMembershipPage: vi.fn(),
}));

const user: AccessSubject = {
  ref: "usr_target",
  displayName: "Тёзка",
  kind: "USER",
  active: true,
  oidcGroupRefs: [],
};
const other = { ...user, ref: "usr_other" };
const member: Membership = {
  ref: "member_target",
  user,
  version: 1,
  active: true,
  permissions: [],
  platformRole: "MEMBER",
  nextActions: [],
};
const dispose: Array<() => void> = [];
afterEach(() => {
  for (const stop of dispose.splice(0)) stop();
  vi.resetAllMocks();
});

function mountPanel(
  options: Partial<InstanceType<typeof ParticipantsPanel>["$props"]> = {},
  allowed = true,
) {
  const props = reactive({
    subjects: [user],
    projectMemberships: [],
    groups: [],
    projects: [],
    bindings: [],
    platformMemberships: [] as Membership[],
    platformMembershipNextPageToken: "member_page",
    ...options,
  });
  const canStart = ref(allowed);
  type State = {
    selectedSubject: Ref<AccessSubject | undefined>;
    selectParticipant(ref: string): void;
    supportMembership: Ref<Membership | undefined>;
    canViewSelected: Ref<boolean>;
    membershipProblem: Ref<unknown>;
  };
  let state!: State;
  const panel = ParticipantsPanel as unknown as {
    setup: (props: object, context: SetupContext) => State;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = panel.setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.provide("kodex-support-allowed", canStart);
  app.mount({});
  dispose.push(() => app.unmount());
  return { state, props, canStart };
}

it("после повторного входа находит участника по memberRef и его членство за разными страницами", async () => {
  vi.mocked(fetchAccessSubjects)
    .mockResolvedValueOnce({
      items: [{ ...other, ref: "usr_third" }],
      nextPageToken: "subject_next",
    })
    .mockResolvedValueOnce({ items: [user] });
  vi.mocked(fetchPlatformMembershipPage)
    .mockResolvedValueOnce({
      items: [{ ...member, user: other }],
      nextActions: [],
      nextPageToken: "members_next",
    })
    .mockResolvedValueOnce({ items: [member], nextActions: [] });
  const { state, props, canStart } = mountPanel({
    subjects: [other],
    selectedSubjectRef: user.ref,
    nextPageToken: "subjects",
  });
  expect(state.selectedSubject.value).toBeUndefined();
  await vi.waitFor(() => expect(state.canViewSelected.value).toBe(true));
  expect(state.selectedSubject.value?.ref).toBe(user.ref);
  expect(state.supportMembership.value?.user.ref).toBe(user.ref);
  expect(
    vi.mocked(fetchAccessSubjects).mock.calls.map(([input]) => input.pageToken),
  ).toEqual(["subjects", "subject_next"]);
  expect(
    vi.mocked(fetchPlatformMembershipPage).mock.calls.map(([token]) => token),
  ).toEqual(["member_page", "members_next"]);
  expect(props.subjects).toEqual([other]);
  expect(props.platformMemberships).toEqual([]);
  canStart.value = false;
  await nextTick();
  expect(state.canViewSelected.value).toBeFalsy();
  expect(state.supportMembership.value).toBeUndefined();
});

it("дополняет результат поиска и сразу учитывает отзыв при обновлении снимка", async () => {
  vi.mocked(fetchPlatformMembershipPage).mockResolvedValue({
    items: [member],
    nextActions: [],
  });
  const { state, props } = mountPanel({ initialQuery: user.displayName });
  await vi.waitFor(() => expect(state.canViewSelected.value).toBe(true));
  props.platformMemberships = [{ ...member, active: false, version: 2 }];
  await nextTick();
  expect(state.canViewSelected.value).toBeFalsy();
  expect(fetchAccessSubjects).not.toHaveBeenCalled();
});

it.each(["OWNER", "ADMINISTRATOR", "PROJECT", "INACTIVE"] as const)(
  "не разрешает просмотр по неподходящей записи %s",
  async (kind) => {
    const { state } = mountPanel({
      platformMemberships: [
        {
          ...member,
          active: kind !== "INACTIVE",
          platformRole:
            kind === "OWNER" || kind === "ADMINISTRATOR" ? kind : "MEMBER",
          projectRef: kind === "PROJECT" ? "project_test" : undefined,
        },
      ],
    });
    await nextTick();
    expect(state.canViewSelected.value).toBeFalsy();
    expect(fetchPlatformMembershipPage).not.toHaveBeenCalled();
  },
);

it("в режиме просмотра и без допуска не дочитывает чужие страницы", async () => {
  const { state } = mountPanel(
    {
      subjects: [other],
      selectedSubjectRef: user.ref,
      nextPageToken: "subjects",
    },
    false,
  );
  await nextTick();
  expect(state.canViewSelected.value).toBeFalsy();
  expect(fetchAccessSubjects).not.toHaveBeenCalled();
  expect(fetchPlatformMembershipPage).not.toHaveBeenCalled();
});

it("не предлагает просмотр с недоступными назначениями и в области проекта", async () => {
  for (const options of [
    { bindingsUnavailable: true },
    { projectRef: "project_fixture" },
  ]) {
    const { state } = mountPanel({ ...options, platformMemberships: [member] });
    await nextTick();
    expect(state.canViewSelected.value).toBeFalsy();
  }
});

it.each(["ссылки", "выбора"] as const)(
  "смена %s во время загрузки не восстанавливает прежнего участника",
  async (change) => {
    const pending =
      createDeferred<Awaited<ReturnType<typeof fetchAccessSubjects>>>();
    vi.mocked(fetchAccessSubjects).mockReturnValueOnce(pending.promise);
    const { state, props } = mountPanel({
      subjects: [other],
      selectedSubjectRef: user.ref,
      nextPageToken: "subjects",
      platformMemberships: [{ ...member, user: other }],
    });
    if (change === "ссылки") props.selectedSubjectRef = other.ref;
    else state.selectParticipant(other.ref);
    await nextTick();
    expect(
      vi.mocked(fetchAccessSubjects).mock.calls[0]?.[0].signal?.aborted,
    ).toBe(true);
    pending.resolve({ items: [user] });
    await pending.promise;
    await nextTick();
    expect(state.selectedSubject.value?.ref).toBe(other.ref);
    expect(state.supportMembership.value?.user.ref).toBe(other.ref);
    expect(fetchPlatformMembershipPage).not.toHaveBeenCalled();
  },
);

it("не возвращает карточку после смены оператора во время чтения", async () => {
  const pending =
    createDeferred<Awaited<ReturnType<typeof fetchPlatformMembershipPage>>>();
  vi.mocked(fetchPlatformMembershipPage).mockReturnValueOnce(pending.promise);
  const { state } = mountPanel();
  expect(fetchPlatformMembershipPage).toHaveBeenCalledOnce();
  resetOwnerRequests();
  pending.resolve({ items: [member], nextActions: [] });
  await pending.promise;
  await nextTick();
  expect(state.canViewSelected.value).toBeFalsy();
  expect(state.supportMembership.value).toBeUndefined();
});

it("останавливается при повторе курсора и не выдаёт действие", async () => {
  vi.mocked(fetchPlatformMembershipPage).mockResolvedValue({
    items: [],
    nextActions: [],
    nextPageToken: "member_page",
  });
  const { state } = mountPanel();
  await vi.waitFor(() => expect(state.membershipProblem.value).toBeDefined());
  expect(fetchPlatformMembershipPage).toHaveBeenCalledOnce();
  expect(state.canViewSelected.value).toBeFalsy();
});
