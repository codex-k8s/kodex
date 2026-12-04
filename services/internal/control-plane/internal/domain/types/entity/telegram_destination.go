package entity

// PersonalTelegramDestination is the checked user's project-local destination. It contains enough
// information to edit the chat and follow verification; credential locators and bytes stay private.
// PersonalTelegramDestination — адрес текущего пользователя в проекте. Содержит поля для
// изменения чата и проверки готовности; ссылки и содержимое токена остаются закрытыми.
type PersonalTelegramDestination struct {
	ProjectRef, ConnectionRef, ChatID, State string
	BotID, Version                           int64
	CredentialConfigured                     bool
}
