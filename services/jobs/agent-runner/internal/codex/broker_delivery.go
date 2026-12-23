package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/managedworkspace"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// SessionDeliveryOwner joins the bound controller callbacks with the current workspace writer.
// SessionDeliveryOwner связывает вызовы контроллера с записью в рабочую область текущего исполнения.
type SessionDeliveryOwner interface {
	ClaimSessionDelivery(context.Context, model.Input) (runtimecontract.SessionDeliveryIntent, bool, error)
	PrepareSessionDelivery(context.Context, runtimecontract.SessionDeliveryIntent) (string, error)
	ConfirmSessionDelivery(context.Context, model.Input, runtimecontract.SessionDeliveryReceipt) error
}

// brokerCommand carries one immutable intent to the already authenticated peer of an active run.
// brokerCommand передаёт неизменяемое намерение уже аутентифицированному peer текущего запуска.
type brokerCommand struct {
	Version  int                                   `json:"version"`
	Delivery runtimecontract.SessionDeliveryIntent `json:"delivery"`
}

// brokerDeliveryReceipt confirms a bound provider observation, independently of terminal execution.
// brokerDeliveryReceipt подтверждает наблюдение исполнителя отдельно от завершения работы.
const brokerDeliveryReceipt = "SESSION_DELIVERY_RECEIPT"

// validBrokerDelivery checks scope and frame bounds before provider code accepts a command.
// validBrokerDelivery проверяет сессию и пределы пакета до обработки provider.
func validBrokerDelivery(input model.Input, intent runtimecontract.SessionDeliveryIntent) bool {
	// Продолжение принимает только owner frames, проверяемые перед wake и каждым запросом
	// модели. Право на инструменты для работы с файлами берётся отдельно из Capabilities.
	attachmentInput := slices.Contains(input.Capabilities, runtimecontract.ArtifactCapability) || input.WorkMessagePump
	if input.SessionRef == "" || intent.SessionRef != input.SessionRef || intent.Revision < 1 ||
		len(intent.Ref) < 8 || len(intent.Ref) > 128 || len(intent.ClaimToken) < 8 || len(intent.ClaimToken) > 256 ||
		len(intent.Text) > 64<<10 || !utf8.ValidString(intent.Text) || strings.ContainsRune(intent.Text, 0) ||
		len(intent.Attachments) > runtimecontract.MaximumSessionDeliveryAttachments || len(intent.Attachments) > 0 && !attachmentInput {
		return false
	}
	if len(intent.Attachments) > 0 {
		if _, err := managedworkspace.DeliveryManifest(intent); err != nil {
			return false
		}
	}
	switch intent.Mode {
	case "STOP":
		return len(intent.Attachments) == 0 && intent.Text == "" && intent.NativeMode == "STEER" && native.ValidInputIdentity(intent.NativeID)
	case "CANCEL_PENDING":
		return intent.Text == "" && len(intent.Attachments) == 0 &&
			(intent.NativeMode == "STEER" || intent.NativeMode == "QUEUE") && runtimecontract.ValidSessionDeliveryNativeID(intent.NativeID)
	case "STEER", "QUEUE", "INTERRUPT":
		modeMatches := intent.Mode == intent.NativeMode || intent.Mode == "INTERRUPT" && intent.NativeMode == "STEER"
		return modeMatches && native.ValidInputIdentity(intent.NativeID) && (strings.TrimSpace(intent.Text) != "" || len(intent.Attachments) != 0)
	default:
		return false
	}
}

// validBrokerDeliveryReceipt permits only bounded observations and the local uncertainty sentinel.
// validBrokerDeliveryReceipt принимает ограниченные наблюдения и внутреннее обозначение неопределённости.
func validBrokerDeliveryReceipt(receipt runtimecontract.SessionDeliveryReceipt) bool {
	if len(receipt.Ref) < 8 || len(receipt.Ref) > 128 || len(receipt.ClaimToken) < 8 || len(receipt.ClaimToken) > 256 ||
		!native.ValidInputIdentity(receipt.NativeID) {
		return false
	}
	switch receipt.State {
	case "", "ADMITTED", "DELIVERED", "CANCELLED", "STOPPED":
		return receipt.Reason == ""
	case "FAILED":
		return receipt.Reason == "NATIVE_PAYLOAD_CONFLICT" || receipt.Reason == "ATTACHMENT_UNAVAILABLE" ||
			receipt.Reason == "ATTACHMENT_ACCESS_DENIED" || receipt.Reason == runtimecontract.SessionDeliveryCancelOutcomeUnknown
	default:
		return false
	}
}

// bindBrokerCommands accepts only closed delivery frames after the initial scope-bound UDS input.
// EOF or a malformed frame cancels execution; cleanup closes the socket and joins the scanner.
// bindBrokerCommands принимает кадры доставки после подписанного UDS входа. EOF и неверный кадр отменяют выполнение.
func bindBrokerCommands(ctx context.Context, connection net.Conn, scanner *bufio.Scanner, input model.Input) (context.Context, <-chan runtimecontract.SessionDeliveryIntent, func()) {
	ctx, cancel := context.WithCancel(ctx)
	commands := make(chan runtimecontract.SessionDeliveryIntent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(commands)
		defer cancel()
		for scanner.Scan() {
			var frame brokerCommand
			if len(scanner.Bytes()) > runtimecontract.MaximumSessionDeliveryWireBytes || rejectDuplicateJSONKeys(scanner.Bytes()) != nil ||
				strictDecode(scanner.Bytes(), &frame) != nil || frame.Version != providerBrokerVersion ||
				!validBrokerDelivery(input, frame.Delivery) {
				return
			}
			select {
			case commands <- frame.Delivery:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ctx, commands, func() { cancel(); _ = connection.Close(); <-done }
}

// relayBrokerDeliveries forwards one in-flight claim at a time. HTTP or IPC uncertainty leaves the
// owner record pending for later reconciliation. It never turns an interrupted write into failure.
// relayBrokerDeliveries передаёт по одной записи. Сбой HTTP или IPC оставляет intent для сверки владельцем.
func relayBrokerDeliveries(ctx context.Context, owner SessionDeliveryOwner, input model.Input, connection net.Conn,
	ready <-chan struct{}, receipts <-chan runtimecontract.SessionDeliveryReceipt) {
	select {
	case <-ctx.Done():
		return
	case <-ready:
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	var inflight *runtimecontract.SessionDeliveryIntent
	admitted := make(map[string]runtimecontract.SessionDeliveryIntent)
	encoder := json.NewEncoder(connection)
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(750 * time.Millisecond)
			if inflight != nil {
				continue
			}
			poll, cancelPoll := context.WithTimeout(ctx, 3*time.Second)
			intent, found, err := owner.ClaimSessionDelivery(poll, input)
			cancelPoll()
			if err != nil || !found {
				continue
			}
			if len(intent.Attachments) > 0 {
				reason := "ATTACHMENT_UNAVAILABLE"
				if validBrokerDelivery(input, intent) {
					prepare, cancelPrepare := context.WithTimeout(ctx, filetransfer.TotalTimeout)
					reason, err = owner.PrepareSessionDelivery(prepare, intent)
					cancelPrepare()
					if err != nil {
						continue
					}
				}
				if reason != "" {
					confirmBrokerDelivery(ctx, owner, input, runtimecontract.SessionDeliveryReceipt{
						Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID, State: "FAILED", Reason: reason,
					})
					continue
				}
			} else if !validBrokerDelivery(input, intent) {
				return
			}
			if connection.SetWriteDeadline(time.Now().Add(brokerFrameWriteTimeout)) != nil ||
				encoder.Encode(brokerCommand{Version: providerBrokerVersion, Delivery: intent}) != nil {
				return
			}
			if intent.Mode == "CANCEL_PENDING" {
				delete(admitted, intent.Ref)
			}
			inflight = &intent
		case receipt := <-receipts:
			intent, found := admitted[receipt.Ref]
			if inflight != nil && receiptMatchesDelivery(receipt, *inflight) {
				intent, found = *inflight, true
				inflight = nil
			}
			if !found || !receiptMatchesDelivery(receipt, intent) {
				return
			}
			switch receipt.State {
			case "":
				continue
			case "ADMITTED":
				if len(admitted) < 256 {
					admitted[receipt.Ref] = intent
				}
			default:
				delete(admitted, receipt.Ref)
			}
			confirmBrokerDelivery(ctx, owner, input, receipt)
		}
	}
}

// confirmBrokerDelivery retries one exact claim with a bounded context independent of shutdown.
// confirmBrokerDelivery повторяет ту же квитанцию один раз с отдельным ограниченным контекстом.
func confirmBrokerDelivery(ctx context.Context, owner SessionDeliveryOwner, input model.Input, receipt runtimecontract.SessionDeliveryReceipt) {
	ack, cancelAck := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancelAck()
	if owner.ConfirmSessionDelivery(ack, input, receipt) != nil && ack.Err() == nil {
		_ = owner.ConfirmSessionDelivery(ack, input, receipt)
	}
}

// receiptMatchesDelivery binds the operation class and original identities before acknowledging the owner.
// receiptMatchesDelivery проверяет действие и исходные идентификаторы до ответа владельцу.
func receiptMatchesDelivery(receipt runtimecontract.SessionDeliveryReceipt, intent runtimecontract.SessionDeliveryIntent) bool {
	return receipt.Ref == intent.Ref && receipt.ClaimToken == intent.ClaimToken && receipt.NativeID == intent.NativeID &&
		(receipt.State == "" || (receipt.State == "STOPPED") == (intent.Mode == "STOP"))
}

// runNativeBrokerDelivery observes or mutates only the native ID of the current session.
// runNativeBrokerDelivery проверяет или меняет native ID только текущей сессии.
func runNativeBrokerDelivery(ctx context.Context, client *native.Client, sessionID string,
	intent runtimecontract.SessionDeliveryIntent) runtimecontract.SessionDeliveryReceipt {
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID}
	if intent.Mode == "STOP" {
		if !intent.ReadbackOnly && client.InterruptAndWait(ctx, sessionID) == nil {
			receipt.State = "STOPPED"
		}
		return receipt
	}
	if intent.Mode == "CANCEL_PENDING" {
		state, err := client.CancelOwnedPending(ctx, sessionID, intent.NativeID, !intent.ReadbackOnly)
		switch {
		case errors.Is(err, native.ErrRetriedPayload) || err == nil && state == native.DeliveryAbsent:
			receipt.State, receipt.Reason = "FAILED", runtimecontract.SessionDeliveryCancelOutcomeUnknown
		case err == nil && (state == native.DeliveryCancelled || state == native.DeliveryDelivered):
			receipt.State = string(state)
		}
		return receipt
	}
	input, err := nativeWorkMessageInput(intent)
	if err != nil {
		receipt.State, receipt.Reason = "FAILED", "ATTACHMENT_UNAVAILABLE"
		return receipt
	}
	state, err := client.ReadDelivery(ctx, sessionID, input)
	if errors.Is(err, native.ErrRetriedPayload) {
		receipt.State, receipt.Reason = "FAILED", "NATIVE_PAYLOAD_CONFLICT"
		return receipt
	}
	if err != nil {
		return receipt
	}
	if !intent.ReadbackOnly && state == native.DeliveryAbsent {
		if intent.Mode == "INTERRUPT" && client.InterruptAndWait(ctx, sessionID) != nil {
			return receipt
		}
		if err := client.Admit(ctx, sessionID, input); err != nil {
			return receipt
		}
		state, err = client.ResumePending(ctx, sessionID, input)
	} else if !intent.ReadbackOnly && state == native.DeliveryPending {
		state, err = client.ResumePending(ctx, sessionID, input)
	}
	if err != nil {
		return receipt
	}
	switch state {
	case native.DeliveryDelivered:
		receipt.State = "DELIVERED"
	case native.DeliveryPending:
		receipt.State = "ADMITTED"
	case native.DeliveryCancelled:
		receipt.State = "CANCELLED"
	}
	return receipt
}

// nativeWorkMessageInput binds admission and readback to a stable manifest. The model marker
// remains mandatory even though the provider receives no file parts or extracted document data.
// nativeWorkMessageInput связывает приём и сверку с устойчивым манифестом. Маркер проверки
// модели обязателен и без передачи провайдеру файлов или извлечённых данных.
func nativeWorkMessageInput(intent runtimecontract.SessionDeliveryIntent) (native.Input, error) {
	mode := native.DeliverySteer
	if intent.NativeMode == "QUEUE" {
		mode = native.DeliveryQueue
	}
	input := native.Input{ID: intent.NativeID, Text: intent.Text, Delivery: mode, WorkDelivery: true}
	if len(intent.Attachments) > 0 {
		files, err := managedworkspace.DeliveryManifest(intent)
		if err != nil {
			return native.Input{}, native.ErrUnsupportedAttachment
		}
		manifest, err := json.Marshal(files)
		if err != nil {
			return native.Input{}, native.ErrUnsupportedAttachment
		}
		input.Text += "\n\n" + string(manifest)
		input.WorkManifest = true
	}
	return input, nil
}

// runBrokerDeliverySession serializes native commands until initial settlement. The two cleanup
// operations join in-flight mutations and read pending receipts after the settled native runner.
// runBrokerDeliverySession исполняет команды по порядку, затем ждёт последнюю мутацию и сверяет квитанции.
func runBrokerDeliverySession(ctx context.Context, client *native.Client, sessionID string,
	commands <-chan runtimecontract.SessionDeliveryIntent, deliver func(runtimecontract.SessionDeliveryReceipt) error, fileAccess *modelFileAccess, publish func(native.SettledReply) error) (join, reconcile func()) {
	stop := make(chan struct{})
	done := make(chan struct{})
	admitted := make(map[string]runtimecontract.SessionDeliveryIntent)
	go func() {
		defer close(done)
		paused := false
		waiting := map[string]bool{}
		observed := map[string]bool{}
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			default:
			}
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-tick.C:
				if paused || len(waiting) == 0 {
					continue
				}
				probe, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
				replies := client.StepReplies(probe, sessionID, waiting)
				cancel()
				for _, reply := range replies {
					if ctx.Err() != nil || publish(reply) != nil {
						return
					}
					delete(waiting, reply.InputID)
				}
			case intent, ok := <-commands:
				if !ok {
					return
				}
				if intent.Mode == "CANCEL_PENDING" {
					delete(admitted, intent.Ref)
				}
				receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, ClaimToken: intent.ClaimToken, NativeID: intent.NativeID}
				if !paused || intent.ReadbackOnly || intent.Mode == "CANCEL_PENDING" || intent.Mode == "STOP" {
					commandContext, cancel := context.WithTimeout(ctx, 10*time.Second)
					receipt = fileAccess.confirm(runNativeBrokerDelivery(commandContext, client, sessionID, intent), intent)
					cancel()
				}
				paused = paused || receipt.State == "STOPPED"
				if receipt.State == "ADMITTED" && len(admitted) < 256 {
					admitted[receipt.Ref] = intent
				} else if receipt.State != "" && receipt.State != "ADMITTED" {
					delete(admitted, receipt.Ref)
				}
				if deliver(receipt) != nil {
					return
				}
				if intent.Mode == "STEER" && receipt.State == "DELIVERED" && !observed[receipt.NativeID] && len(observed) < 256 {
					observed[receipt.NativeID], waiting[receipt.NativeID] = true, true
				}
			}
		}
	}()
	return func() { close(stop); <-done }, func() {
		readContext, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		for _, intent := range admitted {
			if readContext.Err() != nil {
				return
			}
			if intent.Mode == "CANCEL_PENDING" || intent.Mode == "STOP" {
				continue
			}
			intent.ReadbackOnly = true
			receipt := fileAccess.confirm(runNativeBrokerDelivery(readContext, client, sessionID, intent), intent)
			if (receipt.State == "DELIVERED" || receipt.State == "FAILED") && deliver(receipt) != nil {
				return
			}
		}
	}
}
