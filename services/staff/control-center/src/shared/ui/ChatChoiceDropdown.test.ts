import {
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { expect, it, vi } from "vitest";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import ChatChoiceDropdown from "./ChatChoiceDropdown.vue";

interface Choice {
  ref: string;
  label: string;
}
interface Selection {
  open: Ref<boolean>;
  menu: Ref<object>;
  search: Ref<string>;
  matches: Ref<Choice[]>;
  toggle(ref: string): void;
  navigate(event: KeyboardEvent): void;
}

it("фильтрует варианты, перемещает фокус и исключает отозванный канал без потери обязательного адресата", async () => {
  const first = { ref: "ses_first", label: "Редактор" };
  const second = { ref: "ses_second", label: "Переводчик" };
  const props = reactive({
    options: [first, second],
    modelValue: [first.ref],
    required: true,
    disabled: false,
  });
  const emitted = vi.fn();
  const component = ChatChoiceDropdown as unknown as {
    setup(props: object, context: SetupContext): Selection;
  };
  let state!: Selection;
  const app = createNoopRenderer().createApp({
    setup(_, context) {
      state = component.setup(props, { ...context, emit: emitted });
      return () => null;
    },
  });
  app.provide(ssrContextKey, {});
  class Field {
    focus = vi.fn();
    click = vi.fn();
  }
  vi.stubGlobal("HTMLInputElement", Field);
  app.mount({});
  try {
    state.open.value = true;
    await nextTick();
    state.search.value = "  пЕре ";
    expect(state.matches.value).toEqual([second]);
    const search = new Field(),
      option = new Field();
    state.menu.value = {
      querySelectorAll: (selector: string) =>
        selector.includes("checkbox") ? [option] : [search, option],
    };
    const key = (key: string, target: Field, shiftKey = false) => {
      const event = {
        key,
        target,
        shiftKey,
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      };
      state.navigate(event as unknown as KeyboardEvent);
      expect(event.preventDefault).toHaveBeenCalledOnce();
    };
    key("ArrowDown", search);
    expect(option.focus).toHaveBeenCalledOnce();
    key("Enter", search);
    expect(option.click).toHaveBeenCalledOnce();
    key("Tab", option);
    expect(state.open.value).toBe(false);
    await nextTick();
    expect(state.search.value).toBe("");
    state.open.value = true;
    await nextTick();
    key("Tab", search, true);
    expect(state.open.value).toBe(false);
    emitted.mockClear();
    state.toggle(first.ref);
    expect(emitted).not.toHaveBeenCalled();
    state.toggle(second.ref);
    expect(emitted).toHaveBeenCalledExactlyOnceWith("update:modelValue", [
      first.ref,
      second.ref,
    ]);
    props.required = false;
    props.options = [second];
    emitted.mockClear();
    state.toggle(first.ref);
    expect(emitted).not.toHaveBeenCalled();
    state.toggle(second.ref);
    expect(emitted).toHaveBeenCalledExactlyOnceWith("update:modelValue", [
      second.ref,
    ]);
    state.open.value = true;
    props.disabled = true;
    await nextTick();
    expect(state.open.value).toBe(false);
  } finally {
    app.unmount();
    vi.unstubAllGlobals();
  }
});
