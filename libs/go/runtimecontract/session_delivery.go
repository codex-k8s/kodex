package runtimecontract

// SessionDeliveryCancelOutcomeUnknown identifies an already claimed delivery whose native
// history cannot establish the outcome of cancellation under the current writer.
// SessionDeliveryCancelOutcomeUnknown обозначает доставку, для которой история текущего
// исполнителя не подтверждает исход отмены после выдачи предыдущему исполнителю.
const SessionDeliveryCancelOutcomeUnknown = "CANCEL_OUTCOME_UNKNOWN"

// RuntimeDeliveryAccessDeniedCode identifies a turn stopped at the owner guard before forwarding
// any protected message content to the configured model.
// RuntimeDeliveryAccessDeniedCode обозначает остановку на проверке владельца до отправки
// защищённого содержимого выбранной модели.
const RuntimeDeliveryAccessDeniedCode = "RUNTIME_DELIVERY_ACCESS_DENIED"

// SessionDeliveryIntent is the owner-claimed immutable input for one recipient session. The
// claim token is scoped to the current execution lease and never exposed to the browser.
// SessionDeliveryIntent — проверенный неизменяемый вход одной сессии. Claim token связан
// с текущей арендой исполнения и не передаётся в браузер.
type SessionDeliveryIntent struct {
	Ref          string                      `json:"ref"`
	SessionRef   string                      `json:"session_ref"`
	NativeID     string                      `json:"native_id"`
	Mode         string                      `json:"mode"`
	NativeMode   string                      `json:"native_mode"`
	Text         string                      `json:"text,omitempty"`
	Revision     int64                       `json:"revision"`
	ClaimToken   string                      `json:"claim_token"`
	ReadbackOnly bool                        `json:"readback_only,omitempty"`
	Attachments  []SessionDeliveryAttachment `json:"attachments,omitempty"`
}

// SessionDeliveryAttachment carries a verified, bounded document revision into the private owner
// callback. SHA256 is the raw hexadecimal digest of Content; source locations stay private.
// SessionDeliveryAttachment передаёт ограниченную проверенную ревизию документа по закрытому
// callback владельца. SHA256 содержит hex-дайджест Content, адрес источника остаётся закрытым.
type SessionDeliveryAttachment struct {
	Ref       string `json:"ref"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Content   []byte `json:"content"`
}

// SessionDeliveryReceipt records a native observation for the same recipient intent and lease
// claim. A transport success without the observation is not a delivery receipt.
// SessionDeliveryReceipt фиксирует нативное наблюдение для той же доставки и аренды.
// Успех транспорта сам по себе доставку не подтверждает.
type SessionDeliveryReceipt struct {
	Ref        string `json:"ref"`
	ClaimToken string `json:"claim_token"`
	NativeID   string `json:"native_id"`
	State      string `json:"state"`
	Reason     string `json:"reason,omitempty"`
}
