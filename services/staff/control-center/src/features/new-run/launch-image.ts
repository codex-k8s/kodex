import { watch } from "vue";
import { usePlatformStore } from "@/features/platform/store";
import { useRealtimeStore } from "@/features/realtime/store";
import { useRuntimeStore } from "@/features/runtime/store";
import type { AppProblem } from "@/shared/api/problem";
import type {
  AgentRuntimeConfigurationView,
  RunAttachmentEligibility,
} from "@/shared/api/generated/openapi/types.gen";
import type { EnvironmentImagePin } from "@/features/runtime/environment-image-editor-link";

export function launchImageReason(problem?: AppProblem) {
  if (
    problem?.status !== 409 ||
    problem.kind !== "conflict" ||
    problem.retryable ||
    problem.integrationCredentialIssues.length
  )
    return;
  if (problem.code === "ROLE_IMAGE_BUILD_PENDING") return "pending";
  if (problem.code === "ROLE_IMAGE_REVIEW_REQUIRED") return "review";
}

// Подсказка проверяет тот же контракт окружения до права на файлы.
// Только сама команда запуска может подтвердить все условия.
export function launchImageHint(
  eligibility?: RunAttachmentEligibility,
  workflowRevision?: string,
) {
  if (!eligibility) return "unknown";
  if (eligibility.reason === "SESSION_UNAVAILABLE") return "session";
  if (eligibility.reason === "TARGET_UNAVAILABLE") return "target";
  if (
    eligibility.targetType === "WORKFLOW" &&
    (!workflowRevision || workflowRevision !== eligibility.workflowVersionRef)
  )
    return "revision";
  if (eligibility.reason === "AVAILABLE" && eligibility.eligible)
    return "checked";
  if (eligibility.reason === "AGENT_CAPABILITY_REQUIRED") return "files";
  if (eligibility.reason === "RUNTIME_NOT_READY") return "blocked";
  return "unknown";
}

export function projectAgentImage(
  view: AgentRuntimeConfigurationView,
  agentRef: string,
  projectRef: string,
  organizationRef: string,
): EnvironmentImagePin | undefined {
  const { configuration, environmentBinding, environment } = view;
  if (
    configuration.agentRef !== agentRef ||
    environmentBinding.agentRef !== agentRef ||
    environmentBinding.environmentRef !== environment.ref ||
    !environmentBinding.versionRef ||
    environmentBinding.versionRef !== environment.currentVersion.ref ||
    environment.scopeKind !== "PROJECT" ||
    environment.state !== "ACTIVE" ||
    environment.organizationRef !== organizationRef ||
    environment.projectRef !== projectRef
  )
    return;
  const { artifactRef, recipeRef, recipeGeneration } =
    environment.currentVersion.image;
  return { artifactRef, recipeRef, recipeGeneration };
}

// Одно чтение при каждом изменении доступного снимка или возврате
// во вкладку. Команда запуска и её ключ здесь недоступны.
export function useLaunchImageRefresh(
  waitingProject: () => string | undefined,
  targetRef: () => string,
  refresh: () => void,
) {
  const platform = usePlatformStore();
  const realtime = useRealtimeStore();
  const runtime = useRuntimeStore();
  watch(
    () => {
      const project = waitingProject();
      if (!project || realtime.platformState.state !== "live") return;
      return [
        project,
        platform.roleImageRealtimeRevision,
        ...Object.values(runtime.environments).filter(
          (value) => value.projectRef === project,
        ),
        platform.agents[targetRef()],
        platform.workflows[targetRef()],
        platform.realtimeSnapshot("ROLE_IMAGE_RECIPE", project),
        platform.realtimeSnapshot("RUNTIME_ENVIRONMENT", project),
        platform.realtimeSnapshot("AGENT", project),
        platform.realtimeSnapshot("WORKFLOW", project),
        platform.realtimeSnapshot("MEMBERSHIP", project),
      ];
    },
    (snapshots, _, onCleanup) => {
      if (!snapshots) return;
      const check = () => {
        if (typeof document !== "undefined" && document.hidden) return;
        if (waitingProject() && realtime.platformState.state === "live")
          refresh();
      };
      check();
      if (typeof window === "undefined") return;
      window.addEventListener("focus", check);
      onCleanup(() => window.removeEventListener("focus", check));
    },
  );
}
