import { computed, shallowRef, watch, type Ref } from "vue";
import type {
  AsyncEntityOption,
  AsyncEntityOptionPage,
} from "@/shared/ui/async-entity-picker";
import type { ModelDiscoveryModel } from "@/shared/api/generated/openapi/types.gen";
import { loadModelDiscovery } from "./model-discovery-api";
import {
  defaultModelDiscoveryFilters,
  type ModelDiscoveryFilters,
} from "./model-discovery-filters";

type Kind = "provider" | "model";
export type DiscoveryField = Kind | "search";
interface Suggestion extends AsyncEntityOption {
  provider: AsyncEntityOption;
  model?: AsyncEntityOption;
  modelId?: string;
}
type Cursors = Partial<Record<Kind, string>>;
type Label = (kind: Kind) => string;

function option(
  row: ModelDiscoveryModel,
  kind: Kind,
  label?: Label,
): Suggestion {
  const provider = {
    ref: row.providerId,
    title: row.providerName,
    description: row.providerId,
  };
  const model =
    kind === "model"
      ? {
          ref: JSON.stringify([row.providerId, row.modelId]),
          title: row.name,
          description: [row.providerName, row.providerId, row.modelId].join(
            " · ",
          ),
        }
      : undefined;
  const entry = model ?? provider;
  return {
    ...entry,
    title: label ? label(kind) + " · " + entry.title : entry.title,
    provider,
    model,
    modelId: model ? row.modelId : undefined,
  };
}

export function discoveryLoader(
  field: DiscoveryField,
  providerId: () => string,
  label: Label,
) {
  return async (
    query: string,
    cursor: string | undefined,
    signal: AbortSignal,
    size = 20,
  ): Promise<AsyncEntityOptionPage> => {
    // Курсор каждого потока принадлежит серверу. Завершившийся поток повторно не открываем.
    const cursors: Cursors = cursor
      ? (JSON.parse(cursor) as Cursors)
      : field === "search"
        ? { provider: "", model: "" }
        : { [field]: "" };
    const scopes = (["provider", "model"] as const).filter(
      (k) => cursors[k] !== undefined,
    );
    const pages = await Promise.all(
      scopes.map(async (kind) => {
        const filters = defaultModelDiscoveryFilters();
        if (field === "model") filters.providerId = providerId();
        const page = await loadModelDiscovery(
          query,
          cursors[kind] ?? "",
          signal,
          filters,
          Math.ceil(size / scopes.length),
          kind === "provider" ? "PROVIDER" : "MODEL",
        );
        return { kind, page };
      }),
    );
    const next: Cursors = {};
    const items: Suggestion[] = [];
    for (const { kind, page } of pages) {
      if (
        page.source.catalogSha256 !== pages[0]?.page.source.catalogSha256 ||
        (page.nextPageToken && page.nextPageToken === cursors[kind])
      )
        throw new Error("Inconsistent discovery cursor");
      if (page.nextPageToken) next[kind] = page.nextPageToken;
    }
    for (
      let i = 0;
      i < Math.max(...pages.map(({ page }) => page.items.length));
      i++
    ) {
      for (const { kind, page } of pages) {
        const row = page.items[i];
        if (row)
          items.push(option(row, kind, field === "search" ? label : undefined));
      }
    }
    return {
      items,
      nextPageToken: Object.keys(next).length
        ? JSON.stringify(next)
        : undefined,
    };
  };
}

export function useDiscoverySelections(
  filters: ModelDiscoveryFilters,
  query: Ref<string>,
  label: Label,
) {
  const selected = shallowRef<Suggestion>();
  const combined = shallowRef<Suggestion>();
  const fields = (["search", "provider", "model"] as const).map((kind) => ({
    kind,
    load: discoveryLoader(kind, () => filters.providerId, label),
  }));
  const options = computed(() => ({
    provider: selected.value?.provider,
    model: selected.value?.model,
    search:
      combined.value ??
      (query.value ? { ref: "text", title: query.value } : undefined),
  }));
  function apply(item?: Suggestion) {
    selected.value = item;
    filters.providerId = item?.provider.ref ?? "";
    filters.modelId = item?.modelId ?? "";
  }
  function choose(field: DiscoveryField, item: AsyncEntityOption) {
    const choice = item as Suggestion;
    query.value = "";
    combined.value = field === "search" ? choice : undefined;
    if (
      field === "provider" &&
      selected.value?.provider.ref === choice.provider.ref
    )
      return;
    apply(choice);
  }
  function clear(field: DiscoveryField) {
    query.value = "";
    combined.value = undefined;
    const provider = selected.value?.provider;
    apply(
      field === "model" && provider ? { ...provider, provider } : undefined,
    );
  }
  function typeSearch(text: string) {
    clear("search");
    query.value = text;
  }
  watch(
    () => filters.providerId,
    (id) => {
      if (!id) selected.value = combined.value = undefined;
    },
  );
  return { fields, options, choose, clear, typeSearch };
}
