import { afterEach, it, expect, vi } from "vitest";
import { defineComponent, reactive } from "vue";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { receiverCatalog, useEventCatalog } from "./catalog";
const api = vi.hoisted(() => ({
  listReceivers: vi.fn(),
  events: vi.fn(),
  listRules: vi.fn(),
}));
vi.mock("./api", () => api);
const project = reactive({ ref: "project", nextActions: ["CREATE_SCHEDULE"] });
vi.mock("@/features/platform/store", () => ({
  usePlatformStore: () => ({
    projects: { project },
    problems: {},
    bootstrap: { currentUser: { ref: "operator" }, organizationRef: "company" },
  }),
}));
afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});
it("не требует прав на подключения для журнала и очищает адреса при отзыве", async () => {
  vi.stubGlobal("window", new EventTarget());
  vi.stubGlobal("document", new EventTarget());
  const page = { items: [], nextPageToken: "" };
  api.listReceivers.mockResolvedValue({
    ...page,
    items: [{ ref: "receiver" }],
  });
  api.events.mockResolvedValue({ ...page, items: [{ ref: "event" }] });
  api.listRules.mockResolvedValue(page);
  let catalog!: ReturnType<typeof useEventCatalog>;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup() {
        catalog = useEventCatalog(
          () => project.ref,
          () => "",
          () => "",
        );
        return () => null;
      },
    }),
  );
  app.mount({});
  try {
    await catalog.refresh();
    expect(api.listReceivers).not.toHaveBeenCalled();
    expect(catalog.history.value.items[0]?.ref).toBe("event");
    project.nextActions = ["CREATE_SCHEDULE", "MANAGE_INTEGRATIONS"];
    await catalog.refresh();
    expect(catalog.receivers.value).toHaveLength(1);
    project.nextActions = ["CREATE_SCHEDULE"];
    expect(catalog.receivers.value).toEqual([]);
    await catalog.refresh();
    expect(catalog.history.value.items).toHaveLength(1);
    project.nextActions = ["MANAGE_INTEGRATIONS"];
    expect(catalog.history.value.items).toEqual([]);
    expect(catalog.owner.value).toBe("");
  } finally {
    app.unmount();
  }
});
it("проверяет все страницы каталога получателей, отклоняет повтор курсора", async () => {
  const signal = new AbortController().signal;
  api.listReceivers
    .mockResolvedValueOnce({ items: [{ ref: "a" }], nextPageToken: "next" })
    .mockResolvedValueOnce({ items: [{ ref: "b" }], nextPageToken: "" });
  await expect(receiverCatalog("project", signal)).resolves.toEqual([
    { ref: "a" },
    { ref: "b" },
  ]);
  api.listReceivers.mockResolvedValue({ items: [], nextPageToken: "again" });
  await expect(receiverCatalog("project", signal)).rejects.toThrow(
    "Repeated automation receiver cursor",
  );
});
