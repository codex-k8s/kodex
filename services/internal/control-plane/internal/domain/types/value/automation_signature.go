package value

// AutomationSignature binds a delivery to exact bytes, an origin and a short acceptance window.
// AutomationSignature связывает доставку с точными байтами, адресом и коротким сроком приёма.
type AutomationSignature struct {
	DeliveryID, Origin string
	TimestampSeconds   int64
	Signature          []byte
}

// AutomationReceipt identifies a durable event independently of subsequent branch progress.
// AutomationReceipt называет сохранённое событие независимо от последующего выполнения веток.
type AutomationReceipt struct {
	Ref       string
	Duplicate bool
}
