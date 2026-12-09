package platform

import _ "embed"

var (
	// workMessageRows reads the actor-visible work's ordered immutable inputs.
	// workMessageRows читает упорядоченные входы доступной работы.
	//go:embed sql/work_message_rows.sql
	workMessageRows string

	// workMessageReplay resolves the actor's exact idempotency key and request digest.
	// workMessageReplay разрешает ключ субъекта и дайджест входа.
	//go:embed sql/work_message_replay.sql
	workMessageReplay string

	// workMessageInsert saves the immutable input within a canonical work.
	// workMessageInsert сохраняет неизменяемый вход канонической работы.
	//go:embed sql/work_message_insert.sql
	workMessageInsert string

	// workMessageSessionTarget resolves the selected session in its authorized physical run.
	// workMessageSessionTarget разрешает выбранную сессию точного запуска.
	//go:embed sql/work_message_session_target.sql
	workMessageSessionTarget string

	// workMessageAddRecipient freezes the recipient identity and stable native input ID.
	// workMessageAddRecipient закрепляет адресата и устойчивый native ID.
	//go:embed sql/work_message_add_recipient.sql
	workMessageAddRecipient string

	// workMessagePauseSession persists a user's session-level stop preference.
	// workMessagePauseSession сохраняет остановку на уровне сессии.
	//go:embed sql/work_message_pause_session.sql
	workMessagePauseSession string

	// workMessageUnpauseSession clears a stop preference after a new explicit send.
	// workMessageUnpauseSession отменяет остановку при явной новой отправке.
	//go:embed sql/work_message_unpause_session.sql
	workMessageUnpauseSession string

	// workMessageLock serializes a user mutation under the exact work and author.
	// workMessageLock блокирует изменение для точной работы и автора.
	//go:embed sql/work_message_lock.sql
	workMessageLock string

	// workMessageCancelRecipients closes unsent rows and requests exact native cancellation for claimed rows.
	// workMessageCancelRecipients закрывает невыданные доставки и запрашивает отмену выданных.
	//go:embed sql/work_message_cancel_recipients.sql
	workMessageCancelRecipients string

	// workMessageCancelCommit stores the replay pins of an accepted cancellation.
	// workMessageCancelCommit закрепляет повтор принятой отмены.
	//go:embed sql/work_message_cancel_commit.sql
	workMessageCancelCommit string

	// workMessageLeaseSession resolves the only session belonging to a live execution lease.
	// workMessageLeaseSession разрешает единственную сессию действующей аренды.
	//go:embed sql/work_message_lease_session.sql
	workMessageLeaseSession string

	// workMessageClaimRecipient binds the next eligible delivery to the active lease generation.
	// workMessageClaimRecipient связывает сообщение с действующим поколением аренды.
	//go:embed sql/work_message_claim_recipient.sql
	workMessageClaimRecipient string

	// workMessageReceiptLock locks the parent and checks exact recipient and lease claim pins.
	// workMessageReceiptLock блокирует сообщение и сверяет адресата с арендами.
	//go:embed sql/work_message_receipt_lock.sql
	workMessageReceiptLock string

	// workMessageReceiptApply applies an observed transition at its previously read state.
	// workMessageReceiptApply применяет наблюдение к прочитанному состоянию доставки.
	//go:embed sql/work_message_receipt_apply.sql
	workMessageReceiptApply string

	// workMessageAdvanceVersion advances the version after a delivery state changed.
	// workMessageAdvanceVersion повышает версию после изменения состояния доставки.
	//go:embed sql/work_message_advance_version.sql
	workMessageAdvanceVersion string
)
