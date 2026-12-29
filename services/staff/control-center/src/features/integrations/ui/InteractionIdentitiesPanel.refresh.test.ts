import {
  createRenderer,
  defineComponent,
  nextTick,
  reactive,
  ssrContextKey,
  type Ref,
  type SetupContext,
} from "vue";
import { createI18n } from "vue-i18n";
import { expect, it, vi } from "vitest";
import type { IntegrationConnection } from "@/shared/api/generated/openapi/types.gen";

const read = vi.hoisted(() =>
  vi.fn(() => Promise.resolve({ items: [], nextPageToken: "" })),
);
const hash = vi.hoisted(() => vi.fn<(id: string) => Promise<string>>());
vi.mock("../interaction-identities", () => ({
  mattermostUserDigest: hash,
  validMattermostUserID: (id: string) => id.length === 26,
  readInteractionIdentities: read,
  validIdentityInput: () => false,
  createInteractionIdentity: vi.fn(),
  removeInteractionIdentity: vi.fn(),
}));
import Panel from "./InteractionIdentitiesPanel.vue";

it("обновление того же подключения сохраняет форму, смена версии закрывает её", async () => {
  const connection: IntegrationConnection = {
    ref: "connection_identity",
    version: 3,
    definitionKey: "mattermost",
    definitionVersion: "1",
    definitionDigest: "a".repeat(64),
    name: "Подключение",
    state: "CONNECTED",
    credentialPolicy: "PROJECT_SHARED",
    credentialsConfigured: true,
    credentialsHint: "",
    capabilities: [],
    grants: [],
    nextActions: [],
    publicConfiguration: {},
  };
  const props = reactive({ connection });
  type Props = typeof props;
  let state!: {
    openCreate(): void;
    createOpen: Ref<boolean>;
    input: { subjectRef: string; externalUserDigest: string };
    mattermostID: Ref<string>;
    digestFailed: Ref<boolean>;
  };
  const setup = (
    Panel as unknown as {
      setup: (props: Props, context: SetupContext) => typeof state;
    }
  ).setup;
  const renderer = createRenderer<object, object>({
    patchProp() {},
    insert() {},
    remove() {},
    createElement: () => ({}),
    createText: () => ({}),
    createComment: () => ({}),
    setText() {},
    setElementText() {},
    parentNode: () => null,
    nextSibling: () => null,
  });
  const app = renderer.createApp(
    defineComponent({
      setup(_props, context) {
        state = setup(props, context);
        return () => null;
      },
    }),
  );
  app.use(createI18n({ legacy: false, locale: "ru", messages: { ru: {} } }));
  app.provide(ssrContextKey, {});
  app.mount({});
  try {
    await nextTick();
    state.openCreate();
    state.input.subjectRef = "user_selected";
    props.connection = { ...connection };
    await nextTick();
    expect(state.createOpen.value).toBe(true);
    expect(state.input.subjectRef).toBe("user_selected");
    expect(read).toHaveBeenCalledTimes(1);
    let resolveOld!: (value: string) => void;
    hash
      .mockReturnValueOnce(
        new Promise<string>((resolve) => {
          resolveOld = resolve;
        }),
      )
      .mockResolvedValueOnce("b".repeat(64));
    state.mattermostID.value = "a".repeat(26);
    state.mattermostID.value = "b".repeat(26);
    await nextTick();
    resolveOld("a".repeat(64));
    await nextTick();
    expect(state.input.externalUserDigest).toBe("b".repeat(64));
    state.mattermostID.value = "bad-id";
    expect(state.input.externalUserDigest).toBe("");
    hash.mockRejectedValueOnce(new Error("Unavailable"));
    state.mattermostID.value = "c".repeat(26);
    await nextTick();
    expect(state.digestFailed.value).toBe(true);
    state.createOpen.value = false;
    expect(state.mattermostID.value).toBe("");
    expect(state.digestFailed.value).toBe(false);
    state.openCreate();
    hash.mockReturnValueOnce(
      new Promise<string>((resolve) => {
        resolveOld = resolve;
      }),
    );
    state.mattermostID.value = "d".repeat(26);
    props.connection = { ...connection, version: 4 };
    await nextTick();
    expect(state.createOpen.value).toBe(false);
    expect(read).toHaveBeenCalledTimes(2);
    resolveOld("d".repeat(64));
    await nextTick();
    expect(state.input.externalUserDigest).toBe("");
    expect(state.mattermostID.value).toBe("");
  } finally {
    app.unmount();
  }
});
