package entity

import "time"

// MattermostSubscription exposes only the safe authoritatively derived notification settings.
// MattermostSubscription возвращает только безопасные настройки уведомлений, разрешённые владельцем.
type MattermostSubscription struct {
	Ref, ProjectRef, ConnectionRef, State string
	Version                               int64
	EventTypes                            []string
	Personal, Enabled                     bool
	UpdatedAt                             time.Time
}

// MattermostNotificationObservation records the current authenticated bot and an exact target resolved by the worker.
// MattermostNotificationObservation фиксирует проверенного бота и точное назначение, разрешённое исполнителем.
type MattermostNotificationObservation struct {
	BotUserID, TeamID, ChannelID, ProjectChannelID string
}

// MattermostNotificationReceipt carries the precise provider coordinates of a created message.
// MattermostNotificationReceipt хранит точные координаты созданного сообщения поставщика.
type MattermostNotificationReceipt struct {
	MattermostNotificationObservation
	PostID string
}
