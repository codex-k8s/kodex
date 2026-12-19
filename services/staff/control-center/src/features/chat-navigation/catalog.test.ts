import { effectScope, nextTick, ref } from "vue";
import { expect, it, vi } from "vitest";
import { createDeferred } from "@/test-utils/create-deferred";
import { useChatTreePage } from "./catalog";

type Page = { items: string[]; nextPageToken?: string };
it("объединяет страницы без повторов и восстанавливает объём открытой ветки", async () => {
  const scope = effectScope();
  const read = vi.fn(async (cursor?: string): Promise<Page> => {
    await nextTick();
    if (!cursor) return { items: ["one", "two"], nextPageToken: "A" };
    if (cursor === "A") return { items: ["two", "three"], nextPageToken: "B" };
    return { items: ["four"], nextPageToken: "A" };
  });
  const tree = scope.run(() =>
    useChatTreePage(
      () => "project",
      read,
      (entry) => entry,
    ),
  );
  if (!tree) throw new Error("Missing branch");
  await vi.waitFor(() => expect(tree.loading.value).toBe(false));
  await Promise.all([tree.load(true), tree.load(true)]);
  expect(read).toHaveBeenCalledTimes(2);
  expect(tree.items.value).toEqual(["one", "two", "three"]);
  await tree.load();
  expect(read).toHaveBeenCalledTimes(4);
  expect(tree.items.value).toEqual(["one", "two", "three"]);
  await tree.load(true);
  expect(tree.items.value).toEqual(["one", "two", "three"]);
  expect(tree.problem.value?.code).toBe("INVALID_CATALOG_CURSOR");
  read.mockResolvedValueOnce({ items: ["four"] });
  await tree.load(true);
  expect(tree.items.value).toEqual(["one", "two", "three", "four"]);
  expect(tree.cursor.value).toBeUndefined();
  scope.stop();
});

it("отменяет чтение при смене фильтра и закрытии ветки", async () => {
  const scope = effectScope();
  const selected = ref("active");
  const pending = createDeferred<Page>();
  const signals: AbortSignal[] = [];
  const tree = scope.run(() =>
    useChatTreePage(
      () => selected.value,
      (_cursor, signal) => {
        signals.push(signal);
        return selected.value === "active"
          ? pending.promise
          : Promise.resolve({ items: ["archived"] });
      },
      (entry) => entry,
    ),
  );
  selected.value = "archived";
  await nextTick();
  expect(signals[0]?.aborted).toBe(true);
  pending.resolve({ items: ["stale"] });
  await nextTick();
  expect(tree?.items.value).toEqual(["archived"]);
  scope.stop();
  expect(signals[1]?.aborted).toBe(true);
});
