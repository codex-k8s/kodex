<script setup lang="ts">
import { Check, Images, Shuffle } from "@lucide/vue";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";

import {
  businessGroups,
  portraitPresets,
  randomPortrait,
  type AvatarPreset,
  type EditableAvatarKind,
} from "@/shared/lib/avatar-presets";
import ModalDialog from "@/shared/ui/ModalDialog.vue";

const props = defineProps<{
  kind: EditableAvatarKind;
  disabled: boolean;
}>();
const emit = defineEmits<{ apply: [file: File] }>();
const { t } = useI18n();
const open = ref(false);
const processing = ref(false);
const failed = ref(false);
const selected = shallowRef<AvatarPreset>();
const library = ref<HTMLElement>();
const groups = computed(() =>
  props.kind === "agent"
    ? [{ id: "portraits", items: portraitPresets }]
    : businessGroups,
);

function label(item: AvatarPreset): string {
  return props.kind === "agent"
    ? t("avatarLibrary.portrait", { number: item.id })
    : t(`avatarLibrary.${item.id}`);
}

async function shuffle(): Promise<void> {
  selected.value = randomPortrait(selected.value);
  await nextTick();
  library.value
    ?.querySelector('[aria-pressed="true"]')
    ?.scrollIntoView({ block: "nearest" });
}

function close(): void {
  open.value = false;
  failed.value = false;
  selected.value = undefined;
}
watch(() => [props.disabled, props.kind], close);
onBeforeUnmount(close);

async function apply(): Promise<void> {
  const item = selected.value;
  if (!item || processing.value || props.disabled) return;
  failed.value = false;
  processing.value = true;
  try {
    const image = new Image();
    image.src = item.source;
    await image.decode();
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 512;
    const context = canvas.getContext("2d");
    if (!context) throw new Error("Avatar canvas unavailable");
    context.drawImage(image, 0, 0, canvas.width, canvas.height);
    const png = await new Promise<Blob | null>((resolve) =>
      canvas.toBlob(resolve, "image/png"),
    );
    if (!png) throw new Error("Avatar encoding failed");
    if (!open.value || selected.value !== item) return;
    close();
    emit("apply", new File([png], "avatar.png", { type: "image/png" }));
  } catch {
    failed.value = true;
  } finally {
    processing.value = false;
  }
}
</script>

<template>
  <button
    class="button button--ghost"
    type="button"
    :disabled="disabled"
    aria-haspopup="dialog"
    @click="open = true"
  >
    <Images :size="17" aria-hidden="true" />{{ $t("avatarLibrary.open") }}
  </button>
  <Teleport to="body">
    <ModalDialog
      v-if="open"
      :title="
        $t(kind === 'agent' ? 'avatarLibrary.avatars' : 'avatarLibrary.icons')
      "
      :busy="processing"
      @close="close"
    >
      <div ref="library" class="avatar-library">
        <span class="sr-only" role="status">{{
          selected ? label(selected) : ""
        }}</span>
        <section v-for="group in groups" :key="group.id">
          <h3 v-if="kind !== 'agent'">{{ $t(`avatarLibrary.${group.id}`) }}</h3>
          <div
            class="avatar-library__grid"
            :class="{ 'avatar-library__grid--people': kind === 'agent' }"
          >
            <button
              v-for="item in group.items"
              :key="item.id"
              type="button"
              class="avatar-library__choice"
              :aria-label="label(item)"
              :aria-pressed="item === selected"
              :disabled="processing"
              @click="selected = item"
            >
              <img :src="item.source" alt="" />
              <span v-if="kind !== 'agent'">{{ label(item) }}</span>
              <Check
                v-if="item === selected"
                class="avatar-library__check"
                :size="18"
                aria-hidden="true"
              />
            </button>
          </div>
        </section>
        <p v-if="failed" role="alert">{{ $t("avatarLibrary.error") }}</p>
      </div>
      <template #actions>
        <div class="avatar-library__actions">
          <button
            v-if="kind === 'agent'"
            type="button"
            class="button"
            :disabled="processing"
            @click="shuffle"
          >
            <Shuffle :size="16" aria-hidden="true" />{{
              $t("avatarLibrary.random")
            }}
          </button>
          <button
            type="button"
            class="button button--primary"
            :disabled="!selected || processing"
            @click="apply"
          >
            <img v-if="selected" :src="selected.source" alt="" />
            {{ $t("avatarLibrary.apply") }}
          </button>
        </div>
      </template>
    </ModalDialog>
  </Teleport>
</template>

<style scoped>
.avatar-library {
  display: grid;
  gap: 18px;
}
.avatar-library h3 {
  margin: 0 0 6px;
  font-size: 0.94rem;
}
.avatar-library p {
  color: var(--danger);
}
.avatar-library__grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 6px;
}
.avatar-library__grid--people {
  grid-template-columns: repeat(6, minmax(0, 1fr));
}
.avatar-library__choice {
  display: grid;
  position: relative;
  align-content: start;
  justify-items: center;
  gap: 5px;
  min-width: 0;
  padding: 6px 2px;
  background: transparent;
  color: inherit;
  font: inherit;
  font-size: 0.8rem;
  border: 2px solid transparent;
  border-radius: 12px;
  cursor: pointer;
}
.avatar-library__choice:hover,
.avatar-library__choice:focus-visible {
  background: var(--accent-soft);
}
.avatar-library__choice[aria-pressed="true"] {
  border-color: var(--accent);
  background: var(--accent-soft);
}
.avatar-library__check {
  position: absolute;
  inset: 3px 3px auto auto;
  padding: 2px;
  background: var(--accent);
  color: white;
  border-radius: 50%;
}
.avatar-library__choice img {
  width: min(100%, 56px);
  border-radius: 50%;
}
.avatar-library__grid--people img {
  width: min(100%, 76px);
}
.avatar-library__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.avatar-library__actions img {
  width: 24px;
  height: 24px;
  border-radius: 50%;
}
@media (max-width: 520px) {
  .avatar-library__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .avatar-library__grid--people {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}
</style>
