package value

import (
	"encoding/hex"
	"strings"
	"time"
)

// WorkflowDeliveryAttempt binds one worker lease to an immutable destination and request body.
// WorkflowDeliveryAttempt связывает аренду исполнителя с неизменяемым получателем и телом запроса.
type WorkflowDeliveryAttempt struct {
	Ref, ID, ConnectionRef, BodySHA256, Instance string
	Attempt, ConnectionVersion                   int64
	LeaseRef, Fence                              string
	Generation                                   int64
	ExpiresAt                                    time.Time
}

// Valid checks the echoed tuple shape. Only the repository can compare it with a live lease.
// Valid проверяет формат возвращённого набора. Только репозиторий сверяет его с действующей арендой.
func (a WorkflowDeliveryAttempt) Valid() bool {
	if a.Attempt < 1 || a.Generation < 1 || a.ConnectionVersion < 1 || a.ExpiresAt.IsZero() || len(a.BodySHA256) != 64 {
		return false
	}
	for _, s := range []string{a.Ref, a.ID, a.ConnectionRef, a.Instance, a.LeaseRef, a.Fence} {
		if s == "" || len(s) > 253 || strings.TrimSpace(s) != s || strings.ContainsAny(s, "\x00\r\n") {
			return false
		}
	}
	_, err := hex.DecodeString(a.BodySHA256)
	return err == nil && strings.ToLower(a.BodySHA256) == a.BodySHA256
}

// WorkflowDeliveryResult contains the closed transport outcome without receiver data or mutable retry instructions.
// WorkflowDeliveryResult содержит закрытый исход передачи без данных получателя и команд повтора.
type WorkflowDeliveryResult struct {
	Key, Outcome, Code            string
	HTTPStatus, RetryAfterSeconds int32
}

// Valid accepts only status combinations produced by the single-send HTTPS adapter.
// Valid допускает только сочетания статусов, возвращаемые однократной передачей по HTTPS.
func (r WorkflowDeliveryResult) Valid() bool {
	n := r.HTTPStatus
	if len(r.Key) < 8 || len(r.Key) > 128 || strings.ContainsAny(r.Key, "\x00\r\n") || r.RetryAfterSeconds < 0 || r.RetryAfterSeconds != 0 && n != 429 && n != 503 {
		return false
	}
	if r.Outcome == "DELIVERED" {
		return n >= 200 && n < 300 && r.Code == ""
	}
	if r.Code != "WORKFLOW_DELIVERY_"+r.Outcome {
		return false
	}
	switch r.Outcome {
	case "UNKNOWN":
		return n == 0 || n == 408 || n >= 100 && n < 200 || n >= 500 && n <= 999
	case "RATE_LIMITED":
		return n == 429
	case "NOT_SENT":
		return n == 0
	case "REJECTED":
		return n >= 300 && n < 500 && n != 408 && n != 429
	}
	return false
}
