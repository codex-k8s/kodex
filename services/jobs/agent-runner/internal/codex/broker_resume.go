package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// errWorkMessagePumpUnavailable retains an uncertain or closed pump as a safe terminal failure.
// errWorkMessagePumpUnavailable сохраняет неизвестное или закрытое возобновление как безопасный отказ.
var errWorkMessagePumpUnavailable = errors.New("owner work message delivery is unavailable")

// executeWorkMessagePump consumes a new lease's first claim without fabricating a chat prompt.
// The existing native inbox is authoritatively validated as one wake can promote several items.
// executeWorkMessagePump берёт первую запись новой аренды без вымышленного prompt и сверяет весь inbox.
func executeWorkMessagePump(ctx context.Context, client *native.Client, sessionID, location, accessURL, localToken string,
	commands <-chan runtimecontract.SessionDeliveryIntent, deliver func(runtimecontract.SessionDeliveryReceipt) error,
	fileAccess *modelFileAccess, publish func(native.SettledReply) error) (native.TurnResult, string, error) {
	claim, done := context.WithTimeout(ctx, filetransfer.TotalTimeout+6*time.Second)
	defer done()
	intent, err := nextWorkMessageWake(claim, client, sessionID, commands, deliver, fileAccess)
	if err != nil {
		return native.TurnResult{}, "", err
	}
	input, err := nativeWorkMessageInput(intent)
	if err != nil {
		return native.TurnResult{}, "", err
	}
	current, err := client.ReadDelivery(ctx, sessionID, input)
	if err != nil {
		return native.TurnResult{}, "", err
	}
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID}
	if current == native.DeliveryDelivered {
		// The receipt can recover a lost response. No replacement model request is allowed.
		// Квитанция восстанавливает потерянный ответ без повторного запроса модели.
		receipt.State = "DELIVERED"
		_ = deliver(fileAccess.confirm(receipt, intent))
		return native.TurnResult{}, input.ID, errWorkMessagePumpUnavailable
	}
	if intent.ReadbackOnly && current != native.DeliveryPending {
		return native.TurnResult{}, input.ID, errWorkMessagePumpUnavailable
	}
	ids, err := client.ReadV2PendingWorkIDs(ctx, sessionID)
	if err != nil {
		return native.TurnResult{}, input.ID, err
	}
	listed := slices.Contains(ids, input.ID)
	if listed != (current == native.DeliveryPending) {
		return native.TurnResult{}, input.ID, errWorkMessagePumpUnavailable
	}
	if !listed {
		ids = append(ids, input.ID)
	}
	if err := authorizeWorkMessageWake(ctx, accessURL, localToken, ids); err != nil {
		return native.TurnResult{}, input.ID, err
	}
	startDelivery := func() (func(), func()) {
		receipt.State = "ADMITTED"
		_ = deliver(receipt)
		join, reconcile := runBrokerDeliverySession(ctx, client, sessionID, commands, deliver, fileAccess, publish)
		return join, func() {
			reconcile()
			intent.ReadbackOnly = true
			current := fileAccess.confirm(runNativeBrokerDelivery(ctx, client, sessionID, intent), intent)
			if current.State == "DELIVERED" || current.State == "FAILED" {
				_ = deliver(current)
			}
		}
	}
	execute := client.ExecuteV2Turn
	if current == native.DeliveryPending {
		execute = client.ResumeV2Turn
	}
	turn, err := execute(ctx, sessionID, location, input, startDelivery)
	return turn, input.ID, err
}

// nextWorkMessageWake settles queued controls before selecting the next executable input.
// nextWorkMessageWake исполняет команды управления очередью до выбора следующего сообщения.
func nextWorkMessageWake(ctx context.Context, client *native.Client, sessionID string,
	commands <-chan runtimecontract.SessionDeliveryIntent, deliver func(runtimecontract.SessionDeliveryReceipt) error,
	fileAccess *modelFileAccess) (runtimecontract.SessionDeliveryIntent, error) {
	for {
		select {
		case <-ctx.Done():
			return runtimecontract.SessionDeliveryIntent{}, errWorkMessagePumpUnavailable
		case intent, ok := <-commands:
			if !ok {
				return runtimecontract.SessionDeliveryIntent{}, errWorkMessagePumpUnavailable
			}
			switch intent.Mode {
			case "STEER", "QUEUE", "INTERRUPT":
				return intent, nil
			case "CANCEL_PENDING", "STOP":
				receipt := fileAccess.confirm(runNativeBrokerDelivery(ctx, client, sessionID, intent), intent)
				if deliver(receipt) != nil || intent.Mode == "STOP" {
					return runtimecontract.SessionDeliveryIntent{}, errWorkMessagePumpUnavailable
				}
			}
		}
	}
}

// authorizeWorkMessageWake checks exact pending identities through the same private owner channel.
// authorizeWorkMessageWake проверяет точные ID ожидающей очереди через закрытый канал владельца.
func authorizeWorkMessageWake(ctx context.Context, accessURL, localToken string, nativeIDs []string) error {
	check := runtimecontract.SessionDeliveryAccessRequest{Purpose: "RESUME", NativeIDs: nativeIDs}
	if !check.Valid() {
		return errWorkMessagePumpUnavailable
	}
	raw, err := json.Marshal(check)
	if err != nil {
		return errWorkMessagePumpUnavailable
	}
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(deadline, http.MethodPost, accessURL, bytes.NewReader(raw))
	if err != nil {
		return errWorkMessagePumpUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+localToken)
	request.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return errWorkMessagePumpUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return errWorkMessagePumpUnavailable
	}
	return nil
}
