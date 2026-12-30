package value

// RunNodeRetry exposes a versioned decision without provider data or the contents of the turn.
// RunNodeRetry передаёт решение с версией без данных провайдера и содержимого хода.
type RunNodeRetry struct {
	RunRef, NodeRef                             string
	NodeVersion                                 int64
	FailurePhase, EffectState, RetryDisposition string
	Allowed                                     bool
}
