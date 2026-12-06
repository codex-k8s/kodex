import { readFileSync } from "node:fs";

import { afterEach, describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  reactive,
  ssrContextKey,
  type ComputedRef,
  type Ref,
  type SetupContext,
} from "vue";
import type { ContextResourceState } from "@/shared/api/generated/openapi/types.gen";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ContextCatalog from "./ContextCatalog.vue";
import type { ContextKind } from "./api";

const listContext = vi.hoisted(() =>
  vi.fn().mockResolvedValue({ items: [], total: 0, nextPageToken: "" }),
);
vi.mock("./api", () => ({ listContext }));

afterEach(() => {
  vi.useRealTimers();
});

const source = readFileSync(
  new URL("./ContextCatalog.vue", import.meta.url),
  "utf8",
);

describe("каталог контекстных ресурсов", () => {
  it("держит каталог в той же панели без бесполезного полноэкранного режима", () => {
    expect(source).toContain('class="context-catalog panel"');
    expect(source).not.toContain("Maximize2");
  });

  it("показывает компактную таблицу с типовой иконкой и сохраняет контекст сотрудника", () => {
    expect(source).toContain('class="context-catalog__table"');
    expect(source).toContain('class="context-row"');
    expect(source).toContain(
      "<EntityIcon :kind=\"kind === 'skills' ? 'SKILL' : 'MEMORY'\" />",
    );
    expect(source).toContain("query: agentRef ? { agentRef } : {},");
    expect(source).not.toContain("<code>{{ item.ref }}</code>");
  });
});

it("допускает истёкший срок только в памяти и проверяет байты поиска до запроса", async () => {
  vi.useFakeTimers();
  const props = reactive<{ kind: ContextKind }>({ kind: "memory" });
  type CatalogState = {
    query: Ref<string>;
    state: Ref<ContextResourceState>;
    stateOptions: ComputedRef<ContextResourceState[]>;
    emptyMessage: ComputedRef<string>;
    queryTooLong: ComputedRef<boolean>;
  };
  let catalog!: CatalogState;
  const component = ContextCatalog as unknown as {
    setup(props: { kind: ContextKind }, context: SetupContext): CatalogState;
  };
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_props, context) {
        catalog = component.setup(props, context);
        return () => null;
      },
    }),
  );
  app.provide(ssrContextKey, {});
  app.mount({});
  try {
    catalog.state.value = "EXPIRED";
    await vi.advanceTimersByTimeAsync(500);
    expect(listContext).toHaveBeenLastCalledWith(
      "memory",
      expect.objectContaining({ state: "EXPIRED" }),
    );
    expect(catalog.emptyMessage.value).toBe(
      "contextResources.emptyStates.EXPIRED",
    );

    props.kind = "skills";
    await vi.advanceTimersByTimeAsync(500);
    expect(catalog.stateOptions.value).toEqual([
      "ACTIVE",
      "ARCHIVED",
      "PURGED",
    ]);
    expect(listContext).toHaveBeenLastCalledWith(
      "skills",
      expect.objectContaining({ state: "ACTIVE" }),
    );
    expect(catalog.emptyMessage.value).toBe("contextResources.emptySkills");

    const permitted = "я".repeat(128);
    catalog.query.value = ` ${permitted} `;
    await vi.advanceTimersByTimeAsync(500);
    expect(listContext).toHaveBeenLastCalledWith(
      "skills",
      expect.objectContaining({ query: permitted }),
    );
    expect(catalog.emptyMessage.value).toBe("contextResources.emptySearch");
    listContext.mockClear();

    catalog.query.value = permitted + "я";
    await vi.advanceTimersByTimeAsync(500);
    expect(catalog.queryTooLong.value).toBe(true);
    expect(listContext).not.toHaveBeenCalled();

    catalog.query.value = "   ";
    catalog.state.value = "ARCHIVED";
    await vi.advanceTimersByTimeAsync(500);
    expect(catalog.queryTooLong.value).toBe(false);
    expect(listContext).toHaveBeenCalledOnce();
    expect(listContext).toHaveBeenLastCalledWith(
      "skills",
      expect.objectContaining({ query: "", state: "ARCHIVED" }),
    );
    expect(catalog.emptyMessage.value).toBe(
      "contextResources.emptyStates.ARCHIVED",
    );
  } finally {
    app.unmount();
  }
});
