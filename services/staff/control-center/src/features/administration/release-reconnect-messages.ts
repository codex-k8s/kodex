export const reconnectMessages = {
  ru: {
    paused:
      "Восстанавливаем связь. Данные скрыты до повторной проверки доступа.",
    retained:
      "При быстром восстановлении связи и прежнем отчёте ручной ввод вернётся автоматически.",
    cleared: "Когда появится новый отчёт, выберите файлы заново.",
  },
  en: {
    paused: "Reconnecting. Data is hidden until access is checked again.",
    retained:
      "Your manual entries will return automatically if the connection recovers soon and the report is unchanged.",
    cleared: "Select the files again when a new report appears.",
  },
} as const;
