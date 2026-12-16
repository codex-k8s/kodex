import { useI18n } from "vue-i18n";

type Session = { sessionRef: string; title: string };

// Порядок активности меняется после каждого сообщения. Номер сессии
// определяется одинаково в дереве, таблице, истории и списке адресатов.
export function sessionNumber(session: Session, sessions: readonly Session[]) {
  const matches = sessions.filter(({ title }) => title === session.title);
  if (matches.length < 2) return undefined;
  matches.sort((a, b) => a.sessionRef.localeCompare(b.sessionRef));
  const index = matches.findIndex(
    ({ sessionRef }) => sessionRef === session.sessionRef,
  );
  return index < 0 ? undefined : index + 1;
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
