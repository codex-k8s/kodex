package command

// RetryRunNode requests a fresh attempt of one failed continuation under the original root.
// RetryRunNode запрашивает новую попытку одного неудачного продолжения исходного запуска.
const RetryRunNode Kind = "RETRY_RUN_NODE"

// RunNodeRetryInput identifies the failed node and records the explicit check for prior effects.
// RunNodeRetryInput указывает неудачный узел и фиксирует явную проверку прежних действий.
type RunNodeRetryInput struct {
	RunRef, NodeRef string
	EffectsReviewed bool
}
