package entity

import "time"

// WorkMessage is one durable user input with frozen recipients under a stable work identity.
// WorkMessage — одно сохранённое сообщение с фиксированными адресатами логической работы.
type WorkMessage struct {
	Ref, RootRunRef, AuthorName, Text, Mode, AttachmentSetRef string
	Sequence, Version                                         int64
	CreatedAt                                                 time.Time
	Recipients                                                []WorkMessageRecipient
	Mine                                                      bool
}

// WorkMessageAttachmentPreflight reports the exact per-recipient attachment eligibility. The
// common reason covers validation shared by all recipients, including unsupported content.
// WorkMessageAttachmentPreflight сообщает доступность вложений для каждого получателя. Общая
// причина относится ко всем получателям, например к неподдерживаемому содержимому.
type WorkMessageAttachmentPreflight struct {
	Reason     string
	Recipients []WorkMessageRecipient
}

// WorkMessageRecipient identifies the actual session and its readback-backed delivery state.
// WorkMessageRecipient описывает точную сессию и подтверждённое состояние доставки.
type WorkMessageRecipient struct {
	SessionRef, Title, State, Reason string
}
