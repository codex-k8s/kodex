import {
  computed,
  onMounted,
  onScopeDispose,
  onUnmounted,
  ref,
  watch,
} from "vue";
import { useI18n } from "vue-i18n";
import type { RunNotificationChannel } from "@/shared/api/generated/openapi/types.gen";
import { readSubscription } from "./api";
import { readMattermostSubscription } from "./mattermost-api";

// Каналы привязаны к текущему проекту и владельцу. При смене контекста
// прежние ответы не могут повлиять на следующий ход.
export function useRunNotificationChannels(
  owner: () => string | undefined,
  projectRef: () => string | undefined,
) {
  const { t } = useI18n();
  const notificationSubscription =
    ref<Awaited<ReturnType<typeof readSubscription>>>();
  const mattermostChannels = ref<
    Partial<Record<"PROJECT" | "PERSONAL", RunNotificationChannel>>
  >({});
  const personalNotifications = ref(false);
  const notificationStatus = ref<"LOADING" | "READY" | "UNAVAILABLE">(
    "LOADING",
  );
  let notificationRequest: AbortController | undefined;

  async function refreshNotificationChannel(): Promise<void> {
    notificationRequest?.abort();
    const ref = projectRef();
    if (!owner() || !ref) return;
    const controller = new AbortController();
    notificationRequest = controller;
    void Promise.allSettled([
      readMattermostSubscription(ref, controller.signal, "PROJECT"),
      readMattermostSubscription(ref, controller.signal, "PERSONAL"),
    ]).then(([shared, personal]) => {
      if (controller.signal.aborted) return;
      mattermostChannels.value = {
        PROJECT:
          shared.status === "fulfilled" ? shared.value.channel : undefined,
        PERSONAL:
          personal.status === "fulfilled" ? personal.value.channel : undefined,
      };
    });
    try {
      const result = await readSubscription(ref, controller.signal);
      if (controller.signal.aborted) return;
      notificationSubscription.value = result;
      notificationStatus.value = "READY";
      if (result.personalLaunchSelectionSupported) {
        personalNotifications.value = false;
      } else {
        void readSubscription(ref, controller.signal, "PERSONAL")
          .then(({ subscription }) => {
            if (!controller.signal.aborted)
              personalNotifications.value = subscription?.state === "ACTIVE";
          })
          .catch(() => {
            if (!controller.signal.aborted) personalNotifications.value = false;
          });
      }
    } catch {
      if (controller.signal.aborted) return;
      notificationStatus.value = "UNAVAILABLE";
    }
  }

  watch(
    [owner, projectRef],
    () => {
      notificationSubscription.value = undefined;
      mattermostChannels.value = {};
      personalNotifications.value = false;
      notificationStatus.value = "LOADING";
      void refreshNotificationChannel();
    },
    { immediate: true, flush: "sync" },
  );
  function onNotificationFocus(): void {
    void refreshNotificationChannel();
  }

  onMounted(() => window.addEventListener("focus", onNotificationFocus));
  onUnmounted(() => window.removeEventListener("focus", onNotificationFocus));
  onScopeDispose(() => notificationRequest?.abort());

  const explicitPersonalSelection = computed(
    () =>
      notificationSubscription.value?.personalLaunchSelectionSupported ===
        true || Object.values(mattermostChannels.value).some(Boolean),
  );
  const notificationChannels = computed(() => {
    const subscription = notificationSubscription.value;
    if (
      !subscription?.launchChannels &&
      !Object.values(mattermostChannels.value).some(Boolean)
    )
      return undefined;
    const channels = (subscription?.launchChannels ?? []).map((channel) => ({
      ref: channel.ref,
      label:
        channel.displayName ??
        t(
          subscription?.personalLaunchChannel
            ? "runs.newRun.projectTelegramChannel"
            : "runs.newRun.telegramChannel",
        ),
    }));
    const personal = subscription?.personalLaunchChannel;
    if (personal)
      channels.push({
        ref: personal.ref,
        label: personal.displayName ?? t("runs.newRun.personalTelegramChannel"),
      });
    for (const audience of ["PROJECT", "PERSONAL"] as const) {
      const channel = mattermostChannels.value[audience];
      if (channel)
        channels.push({
          ref: channel.ref,
          label: t(
            audience === "PERSONAL"
              ? "telegramNotifications.mattermost.personalChannel"
              : "telegramNotifications.mattermost.projectChannel",
          ),
        });
    }
    return channels;
  });
  const notificationBase = computed(() =>
    t(
      personalNotifications.value
        ? "runs.newRun.controlCenterAndPersonal"
        : "runs.newRun.controlCenterChannel",
    ),
  );
  const notificationBaseOnly = computed(() =>
    personalNotifications.value
      ? notificationBase.value
      : t("runs.controlCenterOnly"),
  );
  return {
    notificationSubscription,
    mattermostChannels,
    notificationStatus,
    notificationChannels,
    explicitPersonalSelection,
    notificationBase,
    notificationBaseOnly,
    refreshNotificationChannel,
  };
}
