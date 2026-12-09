package entity

import "time"

// ModelInputSnapshot identifies an immutable diagnostic view on the controlled pre-fetch boundary.
// ModelInputSnapshot обозначает неизменяемое диагностическое представление на контролируемой границе отправки.
type ModelInputSnapshot struct {
	RequestRef, Phase, Kind, Status         string
	RuntimeRevisionRef, SessionRef, TurnRef string
	Provider, Model, SHA256                 string
	OccurredAt                              time.Time
	PartCount                               int32
	TotalBytes                              int64
}

// ModelInputRead returns either bounded manifest entries or one sanitized content part.
// ModelInputRead возвращает либо ограниченный список манифестов, либо одну санитаризованную часть.
type ModelInputRead struct {
	Items     []ModelInputSnapshot
	HasMore   bool
	Selected  *ModelInputSnapshot
	Part      []byte
	PartIndex int32
}
