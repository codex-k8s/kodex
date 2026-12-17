// Это справочная граница выдачи проекции в базовой версии.
// Точный срок отдельного запуска приходит в событии POD_STARTUP.
export const coldStartupAuthorizationSeconds = 30;
export const podStartupMessages = {
  ru: {
    podStartupSeconds: "Верхняя граница запуска Pod",
    podStartupHelp: `При холодном запуске в базовой версии от выдачи допуска до готовности Pod есть не более ${String(coldStartupAuthorizationSeconds)} с. Настройка окружения или срок хода могут сократить это время. Продление аренды не сдвигает срок запуска.`,
    coldStartupStages:
      "Время уходит на ожидание и подготовку тома, загрузку образа при запуске и подготовку рабочей области. Очередь и предварительная загрузка образа до выдачи допуска в этот срок не входят.",
  },
  en: {
    podStartupSeconds: "Pod startup upper limit",
    podStartupHelp: `For a cold start, the base version allows at most ${String(coldStartupAuthorizationSeconds)} s from authorization until the Pod is ready. The environment setting or turn deadline can shorten this window. Renewing the lease does not extend it.`,
    coldStartupStages:
      "The window includes waiting for the volume, preparing it, pulling the image at startup and initializing the workspace. Queueing and image prefetch before authorization do not count.",
  },
};
