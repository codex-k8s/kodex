import { useI18n } from "vue-i18n";

import type { LogicalWorkSession } from "@/shared/api/generated/openapi/types.gen";

type Session = Pick<
  LogicalWorkSession,
  "sessionRef" | "title" | "titleOrdinal"
>;

// Адресаты старых сообщений содержат только имя и ссылку. Номер для них,
// как и для меню, берём из полного доступного состава текущей работы.
export function sessionNumber(session: Session, sessions: readonly Session[]) {
  const matches = sessions.filter(({ title }) => title === session.title);
  if (matches.length < 2) return undefined;
  const current = matches.find(
    ({ sessionRef }) => sessionRef === session.sessionRef,
  );
  if (!current) return undefined;
  if (current.titleOrdinal !== undefined) return current.titleOrdinal;
  if (sessions.some((item) => item.titleOrdinal !== undefined))
    return undefined;

  // При поэтапном обновлении прежняя страница ещё не сообщает хронологию.
  // Сохраняем различимые подписи прежней версии независимо от активности.
  matches.sort((a, b) => a.sessionRef.localeCompare(b.sessionRef));
  return matches.indexOf(current) + 1;
}

export function useChatSessionLabel() {
  const { t } = useI18n();
  return (session: Session, sessions: readonly Session[]): string => {
    const index = sessionNumber(session, sessions);
    return index === undefined
      ? session.title
      : t("runs.delivery.sessionLabel", {
          name: session.title,
          index,
        });
  };
}
