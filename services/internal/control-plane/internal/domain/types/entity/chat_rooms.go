package entity

// ChatRoomMember represents a user or employee currently visible to this reader.
// ChatRoomMember описывает видимого читателю участника или сотрудника.
type ChatRoomMember struct {
	Ref  string
	Name string
}

// ChatRoom represents the current audience and concurrency version.
// ChatRoom описывает состав беседы и версию для записи.
type ChatRoom struct {
	Ref                 string
	ProjectRef          string
	Title               string
	Version             int32
	CanManage           bool
	Users               []ChatRoomMember
	Agents              []ChatRoomMember
	LaunchableAgentRefs []string
}

// ChatRoomPage represents one page and optional project invitees.
// ChatRoomPage описывает страницу бесед и доступных участников проекта.
type ChatRoomPage struct {
	Items      []ChatRoom
	NextCursor string
	Users      []ChatRoomMember
}

// ChatRoomMessage represents a human entry or a linked agent response.
// ChatRoomMessage описывает сообщение человека либо связанный ответ сотрудника.
type ChatRoomMessage struct {
	Ref                  string
	AuthorRef            string
	AuthorName           string
	FromAgent            bool
	Text                 string
	OccurredAt           string
	ReplyRef             string
	Mentions             []string
	Artifacts            []string
	ArtifactRevisionRefs map[string]string
	State                string
}

// ChatRoomHistory represents a newest-first window for a verified participant.
// ChatRoomHistory описывает страницу от новых к старым для подтверждённого участника.
type ChatRoomHistory struct {
	Room       ChatRoom
	Items      []ChatRoomMessage
	NextCursor string
}

// ChatRoomReceipt represents the idempotent message reference.
// ChatRoomReceipt описывает ссылку на сообщение с защитой от дублей.
type ChatRoomReceipt struct {
	Ref string
}

// SupportView represents the current support state without credentials.
// SupportView описывает состояние просмотра без данных аутентификации.
type SupportView struct {
	Ref         string
	SubjectRef  string
	SubjectName string
	ExpiresAt   string
	State       string
	CanStart    bool
}
