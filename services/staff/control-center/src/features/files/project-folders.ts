import { computed, ref, watch } from "vue";
import { useI18n } from "vue-i18n";
import { asProblem, type AppProblem } from "@/shared/api/problem";
import { useProblemMessage } from "@/shared/ui/problem-message";
import { loadVfsPage } from "./vfs";
import { projectDirectory, validDirectoryName } from "./vfs-location";
import { createDirectory } from "./api";

export function useProjectFolders(
  props: { projectRef: string; folder?: string },
  active: () => boolean,
) {
  const { t } = useI18n();
  const problemMessage = useProblemMessage();
  const version = ref(0);
  const folders = ref<{ name: string; path: string }[]>([]);
  const writable = ref(false);
  const failure = ref<AppProblem>();
  const creating = ref(false);
  const name = ref("");
  const error = ref("");
  const busy = ref(false);
  const enabled = computed(() => active() && !!props.folder);
  let loading = false;
  let preserve = false;
  const refresh = (background = false) => {
    if (background && (loading || !enabled.value || !folders.value.length))
      return;
    preserve = background;
    version.value++;
  };
  watch(
    [enabled, () => props.folder, () => props.projectRef, version],
    async ([visible, path, project], previous, clean) => {
      const background =
        preserve &&
        previous[0] === visible &&
        previous[1] === path &&
        previous[2] === project;
      preserve = false;
      loading = false;
      const controller = new AbortController();
      clean(() => controller.abort());
      if (!background) {
        folders.value = [];
        failure.value = undefined;
        writable.value = false;
        creating.value = false;
      }
      if (!visible || !path) return;
      loading = true;
      const entries: typeof folders.value = [];
      const tokens = new Set<string>();
      let pageToken: string | undefined;
      try {
        do {
          const result = await loadVfsPage({
            projectRef: props.projectRef,
            path,
            kinds: ["DIRECTORY"],
            query: "",
            pageSize: 100,
            pageToken,
            signal: controller.signal,
          });
          if (controller.signal.aborted) return;
          if (!pageToken)
            writable.value = result.uploadTarget?.kind === "PROJECT";
          for (const item of result.items) {
            if (
              item.projectRef !== props.projectRef ||
              !item.directory ||
              item.path !== path + "/dir:" + item.name ||
              !projectDirectory(props.projectRef, item.path)
            )
              throw new Error("Unexpected project directory");
            entries.push({ path: item.path, name: item.name });
          }
          pageToken = result.nextPageToken;
          if (pageToken && tokens.has(pageToken))
            throw new Error("Repeated directory cursor");
          if (pageToken) tokens.add(pageToken);
        } while (pageToken);
        folders.value = entries;
        failure.value = undefined;
      } catch (e) {
        if (!controller.signal.aborted) {
          folders.value = [];
          writable.value = false;
          failure.value = asProblem(e);
        }
      } finally {
        if (!controller.signal.aborted) loading = false;
      }
    },
    { immediate: true },
  );
  function open() {
    name.value = "";
    error.value = "";
    creating.value = true;
  }
  async function submit() {
    const path = props.folder;
    if (!path || !writable.value || busy.value) return;
    const label = name.value.trim();
    if (!validDirectoryName(label)) {
      error.value = t("files.directoryInvalid");
      return;
    }
    if (!projectDirectory(props.projectRef, path + "/dir:" + label)) {
      error.value = t("files.directoryTooLong");
      return;
    }
    busy.value = true;
    try {
      await createDirectory(props.projectRef, path, label);
      if (props.folder === path) {
        creating.value = false;
        refresh();
      }
    } catch (e) {
      const problem = asProblem(e);
      error.value =
        problem.status === 409
          ? t("files.directoryConflict")
          : problemMessage(problem.code);
    } finally {
      busy.value = false;
    }
  }
  return {
    folders,
    writable,
    failure,
    refresh,
    creating,
    name,
    error,
    busy,
    open,
    submit,
  };
}
