<script setup lang="ts">
import { sameSnapshotValue } from "@/shared/lib/snapshot-equality";
import { supportViewRef } from "@/shared/api/support-context";
import {
  ArrowLeft,
  ExternalLink,
  File,
  Folder,
  RefreshCw,
  Search,
  Upload,
} from "@lucide/vue";
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from "vue";
import { useI18n } from "vue-i18n";
import {
  onSupportFilesResume,
  onSupportFilesVerified,
  readVisiblePages,
  useArtifactCatalogRevision,
} from "./artifact-catalog-revision";
import { projectDirectory } from "./vfs-location";
import { useRoute, useRouter } from "vue-router";
import type {
  VfsNode,
  VfsKind,
  SearchVfsData,
  VfsUploadTarget,
} from "@/shared/api/generated/openapi/types.gen";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { bindArtifactToVfsFolder } from "./api";
import VfsFolderUploadDialog from "./VfsFolderUploadDialog.vue";
import ProblemNotice from "@/shared/ui/ProblemNotice.vue";
import { useServerMessage } from "@/shared/ui/server-message";
import { requestConfirmation } from "@/shared/ui/confirmation";
import { useCursorInfiniteScroll } from "@/shared/ui/async-entity-picker";
import { useAdaptiveCursorPageSize } from "@/shared/ui/cursor-list";
import { loadVfsPage, vfsEntityRoute } from "./vfs";
import {
  parseVfsTrail,
  resultFolderLabel,
  type EmbeddedVfsLocation,
  vfsKinds as availableKinds,
  vfsLifecycleStates as availableStates,
} from "./vfs-location";
import {
  applyVfsAction,
  prepareVfsAction,
  downloadVfsNode,
  vfsAction,
  vfsActionController,
  type VfsBulkAction,
  type VfsPreparedItem,
  type VfsActionReceipt,
} from "./vfs-actions";

const supportReadOnly = Boolean(supportViewRef());
const { locale, t } = useI18n();
const serverMessage = useServerMessage();
const russian = computed(() => locale.value.toLowerCase().startsWith("ru"));
const props = defineProps<{
  projectRef?: string;
  embeddedLocation?: EmbeddedVfsLocation;
}>();
const emit = defineEmits<{
  openArtifact: [ref: string];
  "update:embeddedLocation": [location: EmbeddedVfsLocation];
}>();
const route = useRoute();
const router = useRouter();
const fieldId = useId();
const initialQuery = props.embeddedLocation ?? route.query;
const lifecycleState = ref<
  NonNullable<SearchVfsData["query"]["lifecycleState"]>
>(availableStates.find((state) => state === initialQuery.vfsState) ?? "ACTIVE");
const kinds = ref<VfsKind[]>(
  availableKinds.filter(
    (kind) =>
      typeof initialQuery.vfsKinds === "string" &&
      initialQuery.vfsKinds.split(",").includes(kind),
  ),
);
const checked = ref<VfsNode[]>([]);
const actionBusy = ref(false);
const prepared = ref<VfsPreparedItem[]>([]);
const receipts = ref<VfsActionReceipt[]>([]);
let actionController: AbortController | undefined;
const bulkActions: VfsBulkAction[] = ["REMOVE", "RESTORE", "PURGE"];
const projectFolders = new Set([
  "agents",
  "automations",
  "environments",
  "files",
  "memories",
  "runs",
  "skills",
  "workflows",
]);
function folderLabel(path: string, raw: string, projectRef: string): string {
  const root = `/projects/${projectRef}/`;
  if (!path.startsWith(root)) return serverMessage(raw);
  if (projectFolders.has(raw) && path === root + raw)
    return t(`vfs.folder.${raw}`);

  const [group, ref, workspace, child, ...rest] = path
    .slice(root.length)
    .split("/");
  const isWorkspaceGroup =
    group === "agents" || group === "environments" || group === "runs";
  if (isWorkspaceGroup && ref && workspace === "workspace" && !rest.length) {
    if (raw === "workspace" && child === undefined)
      return t("vfs.folder.workspace");
    if (raw === "inputs" && child === "inputs") return t("vfs.folder.inputs");
    if (group === "runs" && raw === "results" && child === "results")
      return t("vfs.folder.results");
  }
  return serverMessage(raw);
}
function nodeLabel(node: VfsNode): string {
  return node.directory
    ? folderLabel(node.path, node.name, node.projectRef)
    : node.name;
}
function selectable(node: VfsNode): boolean {
  return (
    !supportReadOnly &&
    node.selectable &&
    (checked.value.some((item) => item.ref === node.ref) ||
      checked.value.length < 100)
  );
}
function toggle(node: VfsNode): void {
  if (!selectable(node) || actionBusy.value) return;
  prepared.value = [];
  checked.value = checked.value.some((item) => item.ref === node.ref)
    ? checked.value.filter((item) => item.ref !== node.ref)
    : [...checked.value, node];
}
function allows(action: VfsBulkAction): boolean {
  return (
    checked.value.length > 0 &&
    checked.value.every((node) => vfsAction(node, action))
  );
}
async function prepare(action: VfsBulkAction): Promise<void> {
  if (actionBusy.value || !allows(action)) return;
  actionController?.abort();
  const request = vfsActionController();
  actionController = request;
  actionBusy.value = true;
  problem.value = undefined;
  prepared.value = [];
  receipts.value = [];
  try {
    const result = await prepareVfsAction(
      checked.value,
      action,
      request.signal,
    );
    if (!request.signal.aborted) prepared.value = result;
  } catch (error) {
    if (!request.signal.aborted) problem.value = asProblem(error);
  } finally {
    if (actionController === request) actionBusy.value = false;
  }
}
async function confirm(): Promise<void> {
  const request = actionController;
  if (!request || actionBusy.value || !prepared.value.length) return;
  actionBusy.value = true;
  try {
    request.signal.throwIfAborted();
    const result = await applyVfsAction(prepared.value, request.signal);
    if (request.signal.aborted) return;
    receipts.value = result;
    checked.value = result
      .filter((item) => item.status === "FAILED")
      .map((item) => item.node);
    prepared.value = [];
    await load();
  } catch (error) {
    if (!request.signal.aborted) problem.value = asProblem(error);
  } finally {
    if (actionController === request) actionBusy.value = false;
  }
}
async function download(node: VfsNode): Promise<void> {
  if (actionBusy.value) return;
  const request = vfsActionController();
  actionController?.abort();
  actionController = request;
  actionBusy.value = true;
  try {
    const blob = await downloadVfsNode(node, request.signal);
    if (request.signal.aborted) return;
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = node.name;
    anchor.click();
    URL.revokeObjectURL(url);
  } catch (error) {
    if (!request.signal.aborted) problem.value = asProblem(error);
  } finally {
    if (actionController === request) actionBusy.value = false;
  }
}
const folders = ref(
  props.embeddedLocation
    ? [...props.embeddedLocation.trail]
    : parseVfsTrail(route.query.vfsTrail),
);
const path = computed(() => folders.value.at(-1)?.path ?? "/projects");
const trail = ref<HTMLElement>();
watch(
  [trail, path],
  ([nav], _, cleanup) => {
    if (!nav) return;
    const showCurrent = () => {
      if (!nav.contains(document.activeElement))
        nav.scrollLeft = nav.scrollWidth;
    };
    showCurrent();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(showCurrent);
    observer.observe(nav);
    cleanup(() => observer.disconnect());
  },
  { flush: "post" },
);
const query = ref(
  typeof initialQuery.vfsQuery === "string"
    ? initialQuery.vfsQuery.slice(0, 200)
    : "",
);
const queryNeedsMoreCharacters = computed(
  () => Array.from(query.value.trim()).length === 1,
);
const nodes = ref<VfsNode[]>([]);
const scrollRoot = ref<HTMLElement>();
const sentinel = ref<HTMLElement>();
const pageSize = useAdaptiveCursorPageSize({
  container: scrollRoot,
  itemSelector: ".vfs-entry",
  itemCount: () => nodes.value.length,
  estimatedItemHeight: 56,
  minimum: 8,
  maximum: 100,
});
const selected = ref<VfsNode>();
const entityRoute = computed(() =>
  selected.value ? vfsEntityRoute(selected.value) : undefined,
);
const entityLocation = computed(() => {
  if (!entityRoute.value) return undefined;
  const resolved = router.resolve(entityRoute.value);
  return {
    path: resolved.path,
    query: {
      ...resolved.query,
      vfsReturn: router.resolve({
        path: route.path,
        query: {
          view: "vfs",
          vfsTrail: folders.value.length
            ? JSON.stringify(folders.value)
            : undefined,
          vfsQuery: query.value || undefined,
          vfsState: lifecycleState.value,
          vfsKinds: kinds.value.join(",") || undefined,
        },
      }).fullPath,
    },
  };
});
const nextPageToken = ref("");
const total = ref(0);
const loading = ref(false);
const uploadTarget = ref<VfsUploadTarget>();
const uploadingTo = ref<{ target: VfsUploadTarget; name: string }>();
const uploadButton = ref<HTMLButtonElement>();
const searchInput = ref<HTMLInputElement>();
const problem = ref<AppProblem>();
let controller: AbortController | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
let generation = 0;
const consumedCursors = new Set<string>();
function openFolderUpload(): void {
  const target = uploadTarget.value;
  if (!target || target.path !== path.value) return;
  const name = folders.value
    .map((folder) => folderLabel(folder.path, folder.name, target.projectRef))
    .join(" > ");
  uploadingTo.value = { target, name };
}
async function closeFolderUpload(): Promise<void> {
  const projectRef = props.projectRef;
  const folderPath = path.value;
  uploadingTo.value = undefined;
  await nextTick();
  if (
    projectRef !== props.projectRef ||
    folderPath !== path.value ||
    document.activeElement !== document.body
  )
    return;
  const target =
    uploadButton.value && !uploadButton.value.disabled
      ? uploadButton.value
      : searchInput.value;
  target?.focus({ preventScroll: true });
}
// Подтверждение находится за пределами карточки. Закрываем его сразу,
// даже если смена выбора совпала с нажатием кнопки в диалоге.
let pendingRevoke: AbortController | undefined;
watch([selected, uploadTarget], () => pendingRevoke?.abort(), {
  flush: "sync",
});
async function revokeFolderAccess(): Promise<void> {
  const target = uploadTarget.value;
  const node = selected.value;
  if (
    supportReadOnly ||
    pendingRevoke ||
    !target ||
    !node ||
    target.kind === "PROJECT" ||
    node.parentPath !== target.path ||
    !node.nextActions.includes("BIND") ||
    actionBusy.value
  )
    return;
  const dialog = vfsActionController();
  pendingRevoke = dialog;
  try {
    const confirmed = await requestConfirmation(
      russian.value
        ? `Убрать доступ к «${node.name}» через эту папку?`
        : `Remove access to “${node.name}” through this folder?`,
      dialog.signal,
    );
    if (!confirmed || dialog.signal.aborted) return;
  } finally {
    pendingRevoke = undefined;
    dialog.abort();
  }
  if (
    selected.value !== node ||
    uploadTarget.value !== target ||
    // eslint-disable-next-line @typescript-eslint/no-unnecessary-condition -- Другое действие могло начаться во время подтверждения.
    actionBusy.value
  )
    return;
  actionController?.abort();
  const request = vfsActionController();
  actionController = request;
  actionBusy.value = true;
  try {
    await bindArtifactToVfsFolder(
      { ref: node.entityRef, version: node.version },
      target,
      false,
      request.signal,
    );
    selected.value = undefined;
    await load();
  } catch (error) {
    if (!request.signal.aborted) problem.value = asProblem(error);
  } finally {
    if (actionController === request) actionBusy.value = false;
  }
}
let refreshPending = false;
let verifying = false;
function clearFolder(keepUpload = false): void {
  refreshPending = false;
  actionController?.abort();
  actionBusy.value = false;
  uploadTarget.value = undefined;
  if (!keepUpload) uploadingTo.value = undefined;
  checked.value = [];
  prepared.value = [];
  receipts.value = [];
  nodes.value = [];
  selected.value = undefined;
  nextPageToken.value = "";
  total.value = 0;
  consumedCursors.clear();
}
async function load(
  more = false,
  recheck = false,
  background = false,
): Promise<void> {
  const previous = recheck
    ? { checked: checked.value, selected: selected.value?.ref }
    : undefined;
  if (recheck) clearFolder(true);
  if (queryNeedsMoreCharacters.value) {
    nodes.value = [];
    total.value = 0;
    nextPageToken.value = "";
    loading.value = false;
    return;
  }
  if (more && (loading.value || !nextPageToken.value)) return;
  controller?.abort();
  const request = new AbortController();
  controller = request;
  const current = ++generation;
  verifying = background;
  loading.value = !background;
  if (!more) uploadTarget.value = undefined;
  if (!background) problem.value = undefined;
  try {
    const token = more ? nextPageToken.value : undefined;
    const read = (pageToken: string | undefined, size: number) =>
      loadVfsPage({
        path: path.value,
        query: query.value,
        projectRef: props.projectRef,
        pageToken,
        pageSize: size,
        lifecycleState: lifecycleState.value,
        kinds: kinds.value,
        signal: request.signal,
      });
    const checkedPage = background
      ? await readVisiblePages(
          nodes.value.length,
          request.signal,
          async (cursor, size) => {
            const page = await read(cursor, size);
            return { ...page, nextCursor: page.nextPageToken };
          },
        )
      : undefined;
    const page = checkedPage
      ? {
          items: checkedPage.items,
          nextPageToken: checkedPage.nextCursor ?? "",
          total: checkedPage.total ?? checkedPage.items.length,
          uploadTarget: undefined,
        }
      : await read(token, pageSize.value);
    if (current !== generation || request.signal.aborted) return;
    const entries = more ? [...nodes.value, ...page.items] : page.items;
    if (
      new Set(entries.map((node) => node.ref)).size !== entries.length ||
      (page.nextPageToken &&
        (page.nextPageToken === token ||
          (more && consumedCursors.has(page.nextPageToken))))
    )
      throw new Error("Invalid VFS cursor sequence");
    if (!more) consumedCursors.clear();
    checkedPage?.consumed.forEach((cursor) => consumedCursors.add(cursor));
    problem.value = undefined;
    if (!more)
      uploadTarget.value = supportReadOnly ? undefined : page.uploadTarget;
    const draft = uploadingTo.value?.target;
    if (
      !more &&
      draft &&
      (draft.path !== uploadTarget.value?.path ||
        draft.kind !== uploadTarget.value.kind ||
        draft.projectRef !== uploadTarget.value.projectRef ||
        draft.targetRef !== uploadTarget.value.targetRef)
    )
      uploadingTo.value = undefined;
    if (token) consumedCursors.add(token);
    nodes.value = entries;
    const selection = previous?.checked ?? checked.value;
    checked.value = entries.filter(
      (node) =>
        node.selectable &&
        selection.some(
          (item) =>
            node.ref === item.ref &&
            node.version === item.version &&
            node.revisionRef === item.revisionRef,
        ),
    );
    const focus = previous?.selected ?? selected.value?.ref;
    const focused = entries.find((node) => node.ref === focus);
    if (!background || !sameSnapshotValue(selected.value, focused))
      selected.value = focused;
    total.value = page.total;
    nextPageToken.value = page.nextPageToken;
  } catch (error) {
    if (current === generation && !request.signal.aborted) {
      problem.value = asProblem(error);
      if (
        background ||
        ["forbidden", "not-found", "unauthorized"].includes(problem.value.kind)
      )
        clearFolder();
    }
  } finally {
    if (current === generation) {
      loading.value = false;
      verifying = false;
    }
  }
}
function open(node: VfsNode): void {
  if (!node.directory) {
    selected.value = selected.value?.ref === node.ref ? undefined : node;
    return;
  }
  if (
    !props.embeddedLocation &&
    lifecycleState.value === "ACTIVE" &&
    node.projectRef &&
    projectDirectory(node.projectRef, node.path)
  ) {
    const vfsReturn = router.resolve({
      path: route.path,
      query: {
        view: "vfs",
        vfsTrail: folders.value.length
          ? JSON.stringify(folders.value)
          : undefined,
        vfsQuery: query.value || undefined,
        vfsState: lifecycleState.value,
        vfsKinds: kinds.value.join(",") || undefined,
      },
    }).fullPath;
    void router.push({
      name: "files",
      params: { projectRef: node.projectRef },
      query: { view: "artifacts", folder: node.path, vfsReturn },
    });
    return;
  }
  if (query.value.trim())
    folders.value = [{ path: node.path, name: node.name }];
  else folders.value.push({ path: node.path, name: node.name });
  query.value = "";
}
useCursorInfiniteScroll({
  cursor: nextPageToken,
  root: scrollRoot,
  sentinel,
  enabled: () =>
    !problem.value && Boolean(nextPageToken.value) && !loading.value,
  loadMore: () => load(true),
});
watch(
  [folders, query, lifecycleState, kinds, selected],
  () => {
    const filters = {
      vfsQuery: query.value || undefined,
      vfsState: lifecycleState.value,
      vfsKinds: kinds.value.join(",") || undefined,
    };
    if (props.embeddedLocation) {
      emit("update:embeddedLocation", {
        trail: [...folders.value],
        ...filters,
      });
      return;
    }
    void router.replace({
      query: {
        ...route.query,
        view: "vfs",
        artifactRef:
          selected.value?.resourceKind === "ARTIFACT"
            ? selected.value.entityRef
            : undefined,
        vfsTrail: folders.value.length
          ? JSON.stringify(folders.value)
          : undefined,
        ...filters,
      },
    });
  },
  { deep: true },
);
watch(
  () => props.projectRef,
  () => {
    folders.value = [];
    query.value = "";
  },
);
watch(
  () => [
    props.projectRef,
    path.value,
    query.value,
    lifecycleState.value,
    kinds.value.join(","),
  ],
  () => {
    controller?.abort();
    verifying = false;
    clearFolder();
    generation += 1;
    if (timer) clearTimeout(timer);
    problem.value = undefined;
    loading.value = !queryNeedsMoreCharacters.value;
    if (queryNeedsMoreCharacters.value) return;
    timer = setTimeout(
      () => {
        void load();
      },
      query.value.trim() ? 500 : 0,
    );
  },
  { immediate: true, flush: "sync" },
);
// Перечитываем папку или поиск при смене видимости файлов. Заканчиваем
// начатую пользователем операцию до обновления, сохраняя ввод и очередь загрузки.
function refreshCatalog() {
  if (actionBusy.value) {
    refreshPending = true;
    return;
  }
  if (timer) clearTimeout(timer);
  void load(false, true);
}
if (supportReadOnly) {
  onSupportFilesResume(refreshCatalog);
  onSupportFilesVerified(() => {
    if (!verifying && !loading.value && !actionBusy.value && nodes.value.length)
      void load(false, false, true);
  });
} else
  watch(
    useArtifactCatalogRevision(() => props.projectRef),
    refreshCatalog,
  );
watch(actionBusy, (busy) => {
  if (!busy && refreshPending) refreshCatalog();
});
onBeforeUnmount(() => {
  pendingRevoke?.abort();
  controller?.abort();
  actionController?.abort();
  if (timer) clearTimeout(timer);
  generation += 1;
});
</script>

<template>
  <section class="vfs-browser panel" @keydown.esc="selected = undefined">
    <div class="vfs-toolbar">
      <button
        class="icon-button"
        :disabled="!folders.length || !!query"
        :title="$t('vfs.back')"
        :aria-label="$t('vfs.back')"
        @click="folders.pop()"
      >
        <ArrowLeft :size="18" />
      </button>
      <nav ref="trail" :aria-label="$t('vfs.folders')">
        <button
          class="button button--ghost"
          @click="
            folders = [];
            query = '';
          "
        >
          {{ $t("nav.projects") }}
        </button>
        <template v-for="(folder, index) in folders" :key="folder.path">
          <span class="vfs-breadcrumb-separator" aria-hidden="true">&gt;</span>
          <button
            class="button button--ghost"
            :title="
              folderLabel(
                folder.path,
                folder.name,
                props.projectRef ?? folder.path.split('/')[2] ?? '',
              )
            "
            :aria-current="
              index === folders.length - 1 ? 'location' : undefined
            "
            @click="
              folders = folders.slice(0, index + 1);
              query = '';
            "
          >
            {{
              folderLabel(
                folder.path,
                folder.name,
                props.projectRef ?? folder.path.split("/")[2] ?? "",
              )
            }}
          </button>
        </template>
      </nav>
      <button
        class="icon-button"
        :disabled="loading"
        :title="$t('vfs.refresh')"
        :aria-label="$t('vfs.refresh')"
        @click="load()"
      >
        <RefreshCw :size="18" />
      </button>
      <label class="vfs-search"
        ><Search :size="18" aria-hidden="true" /><input
          ref="searchInput"
          v-model="query"
          :id="`${fieldId}-query`"
          :name="`${fieldId}-query`"
          type="search"
          :aria-label="$t('files.search')"
          :placeholder="$t('files.search')"
          maxlength="200"
      /></label>
      <label class="vfs-filter">
        <span class="sr-only">{{ $t("vfs.lifecycle") }}</span>
        <select
          v-model="lifecycleState"
          :id="`${fieldId}-lifecycle`"
          :name="`${fieldId}-lifecycle`"
          :aria-label="$t('vfs.lifecycle')"
          :disabled="actionBusy"
        >
          <option v-for="state in availableStates" :key="state" :value="state">
            {{ $t(`vfs.lifecycleState.${state}`) }}
          </option>
        </select>
      </label>
      <details class="vfs-kind-filter">
        <summary>
          {{ $t("vfs.filterKinds") }} ({{
            kinds.length || availableKinds.length
          }})
        </summary>
        <fieldset :disabled="actionBusy">
          <legend>{{ $t("vfs.filterKinds") }}</legend>
          <label v-for="kind in availableKinds" :key="kind">
            <input
              v-model="kinds"
              :name="`${fieldId}-kinds`"
              type="checkbox"
              :value="kind"
            />{{ $t(`vfs.kind.${kind}`) }}
          </label>
          <button type="button" class="button" @click="kinds = []">
            {{ $t("vfs.allKinds") }}
          </button>
        </fieldset>
      </details>
    </div>
    <div v-if="uploadTarget" class="vfs-upload-action">
      <button
        ref="uploadButton"
        class="button button--primary"
        type="button"
        :disabled="loading || actionBusy"
        @click="openFolderUpload"
      >
        <Upload :size="17" aria-hidden="true" />
        {{ russian ? "Загрузить файлы сюда" : "Upload files here" }}
      </button>
    </div>
    <div v-if="checked.length" class="vfs-bulk" :aria-busy="actionBusy">
      <span>{{ $t("common.selectedCount", { count: checked.length }) }}</span>
      <span v-if="checked.length === 100">{{ $t("vfs.selectionLimit") }}</span>
      <button
        class="button"
        :disabled="!checked.length || actionBusy"
        @click="
          checked = [];
          prepared = [];
        "
      >
        {{ $t("vfs.clearSelection") }}
      </button>
      <button
        v-for="action in bulkActions"
        :key="action"
        class="button"
        :disabled="actionBusy || !allows(action)"
        @click="prepare(action)"
      >
        {{ $t(`vfs.bulkAction.${action}`) }}
      </button>
    </div>
    <section
      v-if="prepared.length"
      class="vfs-confirmation"
      :aria-label="$t('vfs.confirmTitle')"
    >
      <h2>{{ $t("vfs.confirmTitle") }}</h2>
      <p>{{ $t("vfs.confirmDescription") }}</p>
      <ul>
        <li v-for="item in prepared" :key="item.node.ref">
          {{ item.node.name }} · {{ $t(`vfs.command.${item.action}`) }} ·
          {{
            $t("vfs.version", {
              version: item.node.version,
              revision: item.node.revision,
            })
          }}
          <span v-if="item.impact">
            ·
            {{
              $t("vfs.impact", {
                bindings: item.impact.bindingCount,
                attachments: item.impact.attachmentCount,
              })
            }}</span
          >
        </li>
      </ul>
      <button
        class="button button--danger"
        :disabled="actionBusy"
        @click="confirm"
      >
        {{ $t("vfs.confirm", { count: prepared.length }) }}
      </button>
      <button class="button" :disabled="actionBusy" @click="prepared = []">
        {{ $t("common.cancel") }}
      </button>
    </section>
    <section v-if="receipts.length" :aria-label="$t('vfs.results')">
      <h2>{{ $t("vfs.results") }}</h2>
      <div v-for="receipt in receipts" :key="receipt.node.ref">
        <p>{{ receipt.node.name }} · {{ $t(`states.${receipt.status}`) }}</p>
        <ProblemNotice v-if="receipt.problem" :problem="receipt.problem" />
      </div>
    </section>
    <ProblemNotice v-if="problem" :problem="problem" @retry="load()" />
    <p
      v-if="queryNeedsMoreCharacters"
      class="vfs-browser__notice"
      role="status"
    >
      {{ $t("vfs.searchMinLength") }}
    </p>
    <p
      v-else-if="loading && !nodes.length"
      class="vfs-browser__notice"
      role="status"
    >
      {{ $t("common.loading") }}
    </p>
    <p v-else-if="!nodes.length && !problem" class="vfs-browser__notice">
      {{ $t("common.empty") }}
    </p>
    <div class="vfs-content" :class="{ 'vfs-content--selected': selected }">
      <div ref="scrollRoot" class="vfs-list" :aria-busy="loading">
        <div v-for="node in nodes" :key="node.ref" class="vfs-entry">
          <span
            v-if="
              supportReadOnly ||
              (node.directory && node.resourceKind !== 'SKILL_BUNDLE')
            "
            class="vfs-entry__selection-placeholder"
            aria-hidden="true"
          />
          <input
            v-else
            :name="`${fieldId}-selection`"
            type="checkbox"
            :value="node.ref"
            :checked="checked.some((item) => item.ref === node.ref)"
            :disabled="actionBusy || !selectable(node)"
            :aria-label="$t('vfs.selectNode', { name: nodeLabel(node) })"
            :title="$t(`vfs.selectionReason.${node.selectionReason}`)"
            @change="toggle(node)"
          />
          <button
            class="vfs-row"
            :class="{ 'vfs-row--selected': selected?.ref === node.ref }"
            :aria-pressed="
              node.directory ? undefined : selected?.ref === node.ref
            "
            @click="open(node)"
            @keydown.enter.prevent="open(node)"
          >
            <component :is="node.directory ? Folder : File" :size="20" />
            <span
              ><strong>{{ nodeLabel(node) }}</strong
              ><small>{{ $t(`vfs.kind.${node.kind}`) }}</small>
              <small
                v-if="
                  query.trim() &&
                  node.kind === 'RESULT' &&
                  resultFolderLabel(node.parentPath)
                "
              >
                {{ resultFolderLabel(node.parentPath) }}
              </small>
              <small v-if="!node.selectable && !node.directory">{{
                $t(`vfs.selectionReason.${node.selectionReason}`)
              }}</small></span
            >
            <span v-if="!node.directory" class="vfs-size"
              >{{ $n(node.sizeBytes) }} {{ $t("vfs.bytes") }}</span
            >
          </button>
        </div>
        <div
          v-if="nextPageToken"
          ref="sentinel"
          class="vfs-sentinel"
          role="status"
        >
          <span v-if="loading">{{ $t("common.loading") }}</span>
          <span class="sr-only">{{ nodes.length }}/{{ total }}</span>
        </div>
      </div>
      <aside v-if="selected" class="vfs-inspector">
        <h2>{{ selected.name }}</h2>
        <p>{{ $t(`vfs.kind.${selected.kind}`) }}</p>
        <p>{{ $t(`vfs.selectionReason.${selected.selectionReason}`) }}</p>
        <p>
          {{
            $t("vfs.version", {
              version: selected.version,
              revision: selected.revision,
            })
          }}
        </p>
        <button
          v-if="selected.nextActions.includes('DOWNLOAD')"
          class="button"
          :disabled="actionBusy"
          @click="download(selected)"
        >
          {{ $t("vfs.download") }}
        </button>
        <button
          v-if="
            !supportReadOnly &&
            uploadTarget?.kind !== 'PROJECT' &&
            selected.parentPath === uploadTarget?.path &&
            selected.nextActions.includes('BIND')
          "
          class="button"
          type="button"
          :disabled="actionBusy"
          @click="revokeFolderAccess"
        >
          {{ russian ? "Убрать доступ из папки" : "Remove folder access" }}
        </button>
        <button
          v-if="selected.directory"
          class="button"
          @click="open(selected)"
        >
          <Folder :size="18" />{{ $t("common.open") }}
        </button>
        <button
          v-if="
            embeddedLocation &&
            selected.resourceKind === 'ARTIFACT' &&
            selected.lifecycleState === 'ACTIVE' &&
            selected.projectRef === projectRef
          "
          class="button button--secondary"
          type="button"
          @click="emit('openArtifact', selected.entityRef)"
        >
          {{ $t("vfs.entity") }}
        </button>
        <RouterLink
          v-else-if="!embeddedLocation && entityRoute"
          class="button button--secondary"
          :to="entityLocation ?? entityRoute"
          ><ExternalLink :size="18" />{{ $t("vfs.entity") }}</RouterLink
        >
        <dl>
          <dt>{{ $t("vfs.path") }}</dt>
          <dd>{{ selected.path }}</dd>
          <template v-if="selected.digest"
            ><dt>{{ $t("vfs.digest") }}</dt>
            <dd>{{ selected.digest }}</dd></template
          ><template v-if="selected.modifiedAt"
            ><dt>{{ $t("vfs.modified") }}</dt>
            <dd>
              {{ new Date(selected.modifiedAt).toLocaleString(locale) }}
            </dd></template
          >
        </dl>
      </aside>
    </div>
    <VfsFolderUploadDialog
      v-if="uploadingTo"
      :target="uploadingTo.target"
      :folder-name="uploadingTo.name"
      @close="closeFolderUpload"
      @uploaded="load()"
    />
  </section>
</template>

<style scoped>
.vfs-browser {
  container: vfs / inline-size;
  display: grid;
  min-width: 0;
  padding: 0;
}
.vfs-browser__notice {
  margin: 0;
  padding: 16px 14px;
  color: var(--muted);
}
.vfs-upload-action {
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.vfs-filter,
.vfs-kind-filter fieldset {
  display: grid;
  gap: 6px;
}
.vfs-kind-filter fieldset {
  grid-template-columns: repeat(auto-fit, minmax(min(150px, 100%), 1fr));
  overflow-wrap: anywhere;
}
.vfs-kind-filter label {
  display: flex;
  align-items: center;
  gap: 6px;
}
.vfs-bulk {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.vfs-confirmation {
  padding: 16px;
  border: 1px solid var(--border);
  border-radius: 8px;
}
.vfs-confirmation li {
  overflow-wrap: anywhere;
}
.vfs-entry {
  display: flex;
  align-items: center;
  gap: 8px;
}
.vfs-entry > input {
  flex: 0 0 auto;
  margin-left: 8px;
}
.vfs-entry__selection-placeholder {
  width: 16px;
  height: 16px;
  flex: 0 0 16px;
  margin-left: 8px;
}
.vfs-entry > .vfs-row {
  min-width: 0;
  flex: 1;
}
.vfs-toolbar {
  position: relative;
  z-index: 2;
  display: grid;
  grid-template-columns:
    36px minmax(160px, 1fr) 36px minmax(220px, 360px)
    160px auto;
  gap: 8px;
  align-items: center;
  min-height: 58px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--border);
}
.vfs-toolbar nav {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  overflow-x: auto;
  scroll-padding-inline: 8px;
  padding-block: 3px;
}
.vfs-breadcrumb-separator {
  flex: none;
  color: var(--muted);
}
.vfs-toolbar nav button {
  display: block;
  flex: none;
  max-width: min(16rem, 100%);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.vfs-search {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
  padding: 0 9px;
  border: 1px solid var(--border-strong);
  border-radius: 6px;
}
.vfs-search input {
  min-width: 0;
  width: 100%;
  min-height: var(--control-height);
  padding: 0;
  border: 0;
  outline: 0;
}
.vfs-filter select {
  width: 100%;
  min-height: var(--control-height);
}
.vfs-kind-filter {
  position: relative;
}
.vfs-kind-filter summary {
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  white-space: nowrap;
  cursor: pointer;
}
.vfs-kind-filter fieldset {
  position: absolute;
  z-index: 5;
  right: 0;
  width: min(440px, 100cqi - 28px);
  min-width: 0;
  margin: 5px 0 0;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  box-shadow: var(--shadow-lg);
}
.vfs-content {
  display: grid;
  min-width: 0;
  gap: 24px;
  padding: 0 14px 14px;
}
.vfs-content--selected {
  grid-template-columns: minmax(0, 1fr) minmax(220px, 320px);
}
.vfs-list {
  min-width: 0;
  max-height: 600px;
  overflow: auto;
}
.vfs-row {
  display: grid;
  width: 100%;
  grid-template-columns: 20px minmax(0, 1fr) auto;
  align-items: center;
  gap: 12px;
  min-height: 56px;
  padding: 8px 12px;
  text-align: left;
  border: 0;
  border-bottom: 1px solid var(--border);
  background: transparent;
  color: inherit;
}
.vfs-row:hover,
.vfs-row--selected {
  background: var(--accent-soft);
}
.vfs-row span {
  min-width: 0;
  overflow-wrap: anywhere;
}
.vfs-row strong,
.vfs-row small {
  display: block;
}
.vfs-row small {
  color: var(--muted);
  margin-top: 2px;
}
.vfs-inspector {
  min-width: 0;
  overflow-wrap: anywhere;
  padding-left: 16px;
  border-left: 1px solid var(--border);
}
.vfs-inspector h2 {
  font-size: 18px;
}
.vfs-inspector dl {
  display: grid;
  gap: 8px;
}
.vfs-inspector dd {
  margin: 0 0 8px;
}
.vfs-inspector dt {
  color: var(--muted);
}
@container vfs (width < 900px) {
  .vfs-toolbar {
    grid-template-columns: 44px minmax(0, 1fr) 44px;
  }
  .vfs-search,
  .vfs-filter,
  .vfs-kind-filter {
    grid-column: 1 / -1;
  }
  .vfs-content--selected {
    grid-template-columns: minmax(0, 1fr);
  }
  .vfs-size {
    display: none;
  }
  .vfs-row {
    grid-template-columns: 20px minmax(0, 1fr);
  }
}
</style>
