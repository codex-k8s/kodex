package command

const (
	// ConfigurePersonalTelegramDestination is the dedicated active-user command for a checked personal bot and chat.
	// ConfigurePersonalTelegramDestination — отдельная команда активного пользователя для проверки своего бота и чата.
	ConfigurePersonalTelegramDestination Kind = "CONFIGURE_PERSONAL_TELEGRAM_DESTINATION"
	// RevokePersonalTelegramDestination closes future use of the verified actor's current private destination.
	// RevokePersonalTelegramDestination прекращает дальнейшее использование собственного адреса проверенного пользователя.
	RevokePersonalTelegramDestination Kind = "REVOKE_PERSONAL_TELEGRAM_DESTINATION"
)
