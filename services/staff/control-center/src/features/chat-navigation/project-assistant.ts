import { onScopeDispose, ref, watch } from "vue";
import { useChatTreePage } from "./catalog";
import { readProjectAssistant } from "@/features/assistant/api";
import { loadProject } from "@/features/projects/api";
import type { usePlatformStore } from "@/features/platform/store";
import type { Project } from "@/shared/api/generated/openapi/types.gen";
import { asProblem } from "@/shared/api/problem";
import { invalidSearchResult } from "@/shared/api/search-result";

// Создание профиля порождает AGENT_CHANGED без изменения версии проекта.
// Даже если первая страница сотрудников не изменилась, старая карточка
// больше не подтверждает отсутствие профиля. Права меняются независимо.
export function useAssistantCardRevision(
  platform: ReturnType<typeof usePlatformStore>,
  initialSnapshot: () => boolean = () => false,
) {
  const revision = ref(0);
  let pending = false;
  // В первом PLATFORM_READY объединяем части одного начального снимка.
  // Обрыв до READY не должен отменять уже полученное обновление.
  watch(
    initialSnapshot,
    (collecting) => {
      if (!collecting && pending) {
        pending = false;
        revision.value++;
      }
    },
    { flush: "sync" },
  );
  const unsubscribe = platform.$onAction(({ name, args }) => {
    if (
      name === "reloadPlatformState" ||
      name === "applyRealtimeAvailability" ||
      ((name === "reloadPlatformKind" || name === "applyPlatformSnapshot") &&
        ["PROJECT", "AGENT", "MEMBERSHIP", "PLATFORM_MEMBERSHIP"].includes(
          args[0],
        ))
    ) {
      if (name === "applyPlatformSnapshot" && !args[3] && initialSnapshot()) {
        pending = true;
        return;
      }
      if (name === "applyRealtimeAvailability") pending = false;
      revision.value++;
    }
  });
  onScopeDispose(unsubscribe);
  return revision;
}

type Card = Pick<Project, "ref" | "lifecycle" | "nextActions">;
export interface AssistantCheck {
  revision: number;
  card?: Card;
}

// Только положительная подсказка владельца доказывает отсутствие назначения.
// Без project.manage её не будет и для проекта без профиля.
function assistantAbsent(card?: Card) {
  return (
    card?.lifecycle === "ACTIVE" &&
    Array.isArray(card.nextActions) &&
    card.nextActions.includes("CREATE_PROJECT_ASSISTANT")
  );
}

export async function readChatAssistant(
  projectRef: string,
  card: Card | undefined,
  signal: AbortSignal,
) {
  const project = card ?? (await loadProject(projectRef, signal));
  signal.throwIfAborted();
  if (project.ref !== projectRef || project.lifecycle !== "ACTIVE")
    throw invalidSearchResult();
  if (assistantAbsent(project)) return { items: [] };
  try {
    const profile = await readProjectAssistant(projectRef, signal);
    return { items: profile.state === "ACTIVE" ? [profile] : [] };
  } catch (error) {
    const issue = asProblem(error);
    if (issue.kind === "not-found" && issue.code === "NOT_FOUND")
      return { items: [] };
    throw error;
  }
}

export function useChatAssistantPage(
  scope: () => string,
  projectRef: () => string,
  check: () => AssistantCheck,
) {
  return useChatTreePage(
    () => {
      const current = scope();
      if (!current) return "";
      const { revision, card } = check();
      return JSON.stringify([current, revision, assistantAbsent(card)]);
    },
    (_cursor, signal) => readChatAssistant(projectRef(), check().card, signal),
    (profile) => profile.ref,
  );
}
