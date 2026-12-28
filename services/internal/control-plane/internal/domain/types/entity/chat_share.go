package entity

// ChatAudienceMember describes an eligible recipient.
// ChatAudienceMember описывает доступного получателя.
type ChatAudienceMember struct {
	Ref  string
	Name string
}

// ChatShare describes the current author-controlled audience.
// ChatShare описывает текущую аудиторию автора.
type ChatShare struct {
	Version    int64
	Audience   string
	Recipients []string
	Members    []ChatAudienceMember
}

// SharedChat describes a shared conversation without execution controls.
// SharedChat описывает переписку без управления исполнением.
type SharedChat struct {
	SessionRef  string
	ProjectRef  string
	ProjectName string
	Title       string
	Author      string
	Agent       string
}

// SharedChatMessage describes only the visible text of one message.
// SharedChatMessage описывает только доступный текст сообщения.
type SharedChatMessage struct {
	Ref        string
	Actor      string
	FromUser   bool
	Text       string
	OccurredAt string
}

// SharedChatPage describes one ordered page with an optional cursor.
// SharedChatPage описывает страницу с курсором.
type SharedChatPage struct {
	CanOverview bool
	Items       []SharedChat
	NextCursor  string
}

// SharedChatHistory describes the current text window and its origin.
// SharedChatHistory описывает видимую часть диалога и её источник.
type SharedChatHistory struct {
	Chat       SharedChat
	Items      []SharedChatMessage
	NextCursor string
}
