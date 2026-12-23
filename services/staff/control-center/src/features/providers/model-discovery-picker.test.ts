import { reactive, ref } from "vue";
import { describe, expect, it, vi } from "vitest";
import {
  discoveryLoader,
  useDiscoverySelections,
} from "./model-discovery-picker";
import { defaultModelDiscoveryFilters } from "./model-discovery-filters";

const api = vi.hoisted(() => ({ loadModelDiscovery: vi.fn() }));
vi.mock("./model-discovery-api", () => api);
function page(providerId: string, nextPageToken = "") {
  return {
    items: [
      {
        providerId,
        providerName: providerId.toUpperCase(),
        name: "Chat",
        modelId: "org/chat",
      },
    ],
    nextPageToken,
    source: { catalogSha256: "x" },
  };
}
describe("Подсказки справочного каталога", () => {
  const signal = new AbortController().signal;
  const label = (kind: string) => kind;
  it("чередует типы и продолжает только неполные потоки по их курсорам", async () => {
    api.loadModelDiscovery
      .mockReset()
      .mockResolvedValueOnce(page("a"))
      .mockResolvedValueOnce(page("a", "next"))
      .mockResolvedValueOnce(page("b"));
    const load = discoveryLoader("search", () => "unused", label);
    const a = await load("ch", undefined, signal, 6);
    expect(a.items.map((i) => i.title)).toEqual([
      "provider · A",
      "model · Chat",
    ]);
    const b = await load("ch", a.nextPageToken, signal, 6);
    expect(b.nextPageToken).toBeUndefined();
    expect(b.items[0]?.ref).not.toEqual(a.items[1]?.ref);
    expect(api.loadModelDiscovery).toHaveBeenCalledTimes(3);
    expect(api.loadModelDiscovery).toHaveBeenLastCalledWith(
      "ch",
      "next",
      signal,
      expect.objectContaining({ providerId: "" }),
      6,
      "MODEL",
    );
  });
  it("выбирает точную пару, меняет область поиска и сбрасывает только зависимые поля", async () => {
    const filters = reactive({
      ...defaultModelDiscoveryFilters(),
      family: "chat",
    });
    const query = ref("c");
    const state = useDiscoverySelections(filters, query, label);
    api.loadModelDiscovery
      .mockReset()
      .mockResolvedValueOnce(page("a"))
      .mockResolvedValueOnce(page("a"))
      .mockResolvedValueOnce(page("b"));
    const load = discoveryLoader("model", () => filters.providerId, label);
    const a = await load("chat", undefined, signal);
    if (!a.items[0]) throw new Error("Missing model");
    expect(a.items[0].title).toBe("Chat");
    state.choose("model", a.items[0]);
    expect(filters).toMatchObject({ providerId: "a", modelId: "org/chat" });
    expect(query.value).toBe("");
    expect(state.options.value.model?.title).toBe("Chat");
    await load("chat", undefined, signal);
    expect(api.loadModelDiscovery).toHaveBeenLastCalledWith(
      "chat",
      "",
      signal,
      expect.objectContaining({ providerId: "a" }),
      20,
      "MODEL",
    );
    state.clear("model");
    expect(filters).toMatchObject({ providerId: "a", modelId: "" });
    state.choose("model", a.items[0]);
    const b = await discoveryLoader("provider", () => "", label)(
      "b",
      undefined,
      signal,
    );
    if (!b.items[0]) throw new Error("Missing provider");
    state.choose("provider", b.items[0]);
    expect(filters).toMatchObject({
      providerId: "b",
      modelId: "",
      family: "chat",
    });
    state.typeSearch("новый запрос");
    expect(query.value).toBe("новый запрос");
    expect(filters).toMatchObject({
      providerId: "",
      modelId: "",
      family: "chat",
    });
  });
});
