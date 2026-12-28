import { computed } from "vue";
import { usePlatformStore } from "@/features/platform/store";

// При общей навигации по структуре нет фильтра по одному проекту.
export function useArtifactCatalogRevision(project: () => string | undefined) {
  const platform = usePlatformStore();
  return computed(() => {
    const projectRef = project();
    const snapshot = platform.realtimeSnapshot("ARTIFACT", projectRef);
    return [
      snapshot?.scopeKey ?? "",
      snapshot?.artifactGeneration ?? "",
      // После отзыва за пределами первой страницы меняется только счётчик.
      snapshot?.total ?? "",
      snapshot?.nextPageToken ?? "",
      ...Object.values(platform.artifacts)
        .filter((artifact) => !projectRef || artifact.projectRef === projectRef)
        .sort((left, right) => left.ref.localeCompare(right.ref))
        .map((artifact) => `${artifact.ref}:${String(artifact.version)}`),
    ].join("|");
  });
}
