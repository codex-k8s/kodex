package entity

// ChatTextReview pins the exact line range of one immutable assistant reply in a private chat.
// Markdown is returned only by the authorized detail query.
// ChatTextReview закрепляет диапазон строк одного неизменного ответа сотрудника личного чата.
// Markdown возвращается только адресным запросом с проверкой доступа.
type ChatTextReview struct {
	RequestTurnRef   string `json:"requestTurnRef"`
	SourceTurnRef    string `json:"sourceTurnRef"`
	SourceMessageRef string `json:"sourceMessageRef"`
	Revision         int64  `json:"revision"`
	FirstLine        int32  `json:"firstLine"`
	LastLine         int32  `json:"lastLine"`
	SHA256           string `json:"sha256"`
	Markdown         string `json:"markdown,omitempty"`
}
