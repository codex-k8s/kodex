import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import {
  defineComponent,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { resetOwnerRequests } from "@/shared/api/owner-lifetime";
import { createNoopRenderer } from "@/test-utils/create-noop-renderer";
import { parseConfigurationDocument } from "./document";
import { previewPackageFile, type PackageFilePreview } from "./package-file";
import ImportPanel from "./PackageFileImport.vue";

const template = parseConfigurationDocument(
  readFileSync(
    new URL(
      "../../../../../../contracts/integrations/v1/definitions/openapi-mcp.yaml",
      import.meta.url,
    ),
    "utf8",
  ),
  "YAML",
);
const source = JSON.stringify(template).replace('"SHIPPED"', '"GIT"');
function file(content = source) {
  return new File([content], "package.json");
}

interface State {
  choose(file: File): Promise<void>;
  preview: Ref<PackageFilePreview | undefined>;
  expected: Ref<string>;
  failed: Ref<boolean>;
  apply(): void;
  clear(): void;
}
function setup() {
  const props = reactive({ disabled: false, occupied: false });
  const emitted = vi.fn();
  const original = (
    ImportPanel as unknown as {
      setup: (props: object, context: SetupContext) => State;
    }
  ).setup;
  let state: State | undefined;
  const app = createNoopRenderer().createApp(
    defineComponent({
      setup(_, context) {
        state = original(props, { ...context, emit: emitted });
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru" }));
  app.provide(ssrContextKey, { modules: new Set<string>() });
  app.mount({});
  if (!state) throw new Error("Missing package import fixture");
  return { state, props, emitted, app };
}

describe("импорт пакета интеграции с устройства", () => {
  it("вычисляет сумму исходных байтов до декодирования и меняет только происхождение", async () => {
    const raw = "\ufeff" + source + "\r\n";
    const preview = await previewPackageFile(file(raw));
    expect(preview.sha256).toBe(createHash("sha256").update(raw).digest("hex"));
    expect(preview.metadata.origin).toBe("GIT");
    expect(JSON.parse(preview.content)).toEqual({
      ...template,
      metadata: { ...preview.metadata, origin: "UI" },
    });
    expect(preview.spec.capabilities[0]?.openapi?.method).toBe("GET");
  });

  it("отклоняет чужую схему, неполное чтение, повторные ключи, реквизиты и повреждённые байты", async () => {
    const incomplete = file();
    vi.spyOn(incomplete, "arrayBuffer").mockResolvedValue(new ArrayBuffer(0));
    const large = file(" ".repeat(256 * 1024 + 1));
    const read = vi.spyOn(large, "arrayBuffer");
    for (const invalid of [
      incomplete,
      large,
      file(""),
      file("{}"),
      file(source + "!"),
      file(source.replace('"origin":', '"\\u006frigin":"UI","origin":')),
      file(source.replace('"inputSchema":{', '"inputSchema":{"__proto__":{},')),
      file(
        source.replace(
          '"spec":{',
          '"spec":{"credential":{"kind":"TOKEN","secretKey":"token","value":"forbidden"},',
        ),
      ),
      file(
        source.replace(
          '"operationId":',
          '"serverOrigin":"https://user@example.com","operationId":',
        ),
      ),
      new File([new Uint8Array([0xff]), source], "package.json"),
      new File([source], "package.yaml"),
    ])
      await expect(previewPackageFile(invalid)).rejects.toThrow();
    expect(read).not.toHaveBeenCalled();
  });

  it("несовпадение блокирует применение, правильная сумма разрешает один явный перенос", async () => {
    const { state, emitted, app } = setup();
    try {
      await state.choose(file());
      expect(emitted).not.toHaveBeenCalled();
      const preview = state.preview.value;
      if (!preview) throw new Error("Missing package preview");
      state.expected.value = "a".repeat(64);
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
      state.expected.value = preview.sha256.toUpperCase();
      state.apply();
      state.apply();
      expect(emitted).toHaveBeenCalledExactlyOnceWith(
        "apply",
        preview.spec.name,
        preview.content,
      );
      expect(state.preview.value).toBeUndefined();
    } finally {
      app.unmount();
    }
  });

  it("позднее чтение не подменяет новый выбор и не восстанавливает превью после ошибки", async () => {
    const { state, emitted, app } = setup();
    try {
      const first = file();
      let finish: (bytes: ArrayBuffer) => void = () => {
        throw new Error("Missing pending read");
      };
      const delayed = new Promise<ArrayBuffer>((resolve) => {
        finish = resolve;
      });
      vi.spyOn(first, "arrayBuffer").mockReturnValue(delayed);
      const pending = state.choose(first);
      await state.choose(file(source.replace("OpenAPI / MCP", "Новый пакет")));
      finish(await file().arrayBuffer());
      await pending;
      expect(state.preview.value?.spec.name).toBe("Новый пакет");
      await state.choose(file("{}"));
      expect(state.preview.value).toBeUndefined();
      expect(state.failed.value).toBe(true);
      state.apply();
      expect(emitted).not.toHaveBeenCalled();
    } finally {
      app.unmount();
    }
  });
  it("сбрасывает выбор при редактировании, закрытии, смене владельца и уходе со страницы", async () => {
    const { state, props, emitted, app } = setup();
    await state.choose(file());
    props.occupied = true;
    props.occupied = false;
    state.apply();
    await state.choose(file());
    state.clear();
    state.apply();
    await state.choose(file());
    resetOwnerRequests();
    state.apply();
    await state.choose(file());
    props.disabled = true;
    props.disabled = false;
    state.apply();
    const pending = state.choose(file());
    app.unmount();
    await pending;
    state.apply();
    expect(state.preview.value).toBeUndefined();
    expect(emitted).not.toHaveBeenCalled();
  });
});
