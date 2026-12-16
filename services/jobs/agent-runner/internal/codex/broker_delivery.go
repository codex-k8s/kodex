package codex

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// SessionDeliveryOwner models only the controller callback operations of the current execution.
// SessionDeliveryOwner описывает только callback-операции контроллера текущего исполнения.
type SessionDeliveryOwner interface {
	ClaimSessionDelivery(context.Context, model.Input) (runtimecontract.SessionDeliveryIntent, bool, error)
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
	var total int64
	seen := make(map[string]bool, len(intent.Attachments))
	for _, artifact := range intent.Attachments {
		if len(artifact.Ref) < 8 || len(artifact.Ref) > 128 || !strings.HasPrefix(artifact.Ref, "art_") || seen[artifact.Ref] ||
			artifact.SizeBytes < 1 || artifact.SizeBytes > runtimecontract.MaximumSessionDeliveryAttachmentBytes-total || int64(len(artifact.Content)) != artifact.SizeBytes {
			return false
		}
		total += artifact.SizeBytes
		seen[artifact.Ref] = true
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
			if !validBrokerDelivery(input, intent) ||
				connection.SetWriteDeadline(time.Now().Add(brokerFrameWriteTimeout)) != nil ||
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
			ack, cancelAck := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			if owner.ConfirmSessionDelivery(ack, input, receipt) != nil && ack.Err() == nil {
				_ = owner.ConfirmSessionDelivery(ack, input, receipt)
			}
			cancelAck()
		}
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
	input, err := nativeWorkMessageInput(ctx, client.ImageInput, intent)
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

// nativeWorkMessageInput materializes the exact owner input for admission and native readback.
// nativeWorkMessageInput формирует точный вход владельца для приёма и сверки состояния.
func nativeWorkMessageInput(ctx context.Context, vision bool, intent runtimecontract.SessionDeliveryIntent) (native.Input, error) {
	mode := native.DeliverySteer
	if intent.NativeMode == "QUEUE" {
		mode = native.DeliveryQueue
	}
	files, err := sealedBrokerAttachments(ctx, vision, intent.Attachments)
	if err != nil {
		return native.Input{}, err
	}
	return native.Input{ID: intent.NativeID, Text: intent.Text, Files: files, Delivery: mode, WorkDelivery: true}, nil
}

// sealedBrokerAttachments accepts only exact bytes already authorized under the recipient claim.
// sealedBrokerAttachments принимает точные байты, допущенные по claim адресата.
func sealedBrokerAttachments(ctx context.Context, vision bool, artifacts []runtimecontract.SessionDeliveryAttachment) ([]native.Attachment, error) {
	if len(artifacts) > runtimecontract.MaximumSessionDeliveryAttachments {
		return nil, native.ErrUnsupportedAttachment
	}
	var files []native.Attachment
	var total int64
	for _, artifact := range artifacts {
		if artifact.SizeBytes < 1 || artifact.SizeBytes > runtimecontract.MaximumSessionDeliveryAttachmentBytes-total {
			return nil, native.ErrUnsupportedAttachment
		}
		total += artifact.SizeBytes
		actual := sha256.Sum256(artifact.Content)
		if hex.EncodeToString(actual[:]) != artifact.SHA256 ||
			int64(len(artifact.Content)) != artifact.SizeBytes || !runtimecontract.ValidDocumentContent(artifact.Name, artifact.MediaType, artifact.Content) {
			return nil, native.ErrUnsupportedAttachment
		}
		file, err := materializeDocument(ctx, artifact.Name, artifact.MediaType, artifact.Content, vision)
		if err != nil {
			return nil, err
		}
		files = append(files, file...)
	}
	return files, nil
}

// runBrokerDeliverySession serializes native commands until initial settlement. The two cleanup
// operations join in-flight mutations and read pending receipts after the settled native runner.
// runBrokerDeliverySession исполняет команды по порядку, затем ждёт последнюю мутацию и сверяет квитанции.
func runBrokerDeliverySession(ctx context.Context, client *native.Client, sessionID string,
	commands <-chan runtimecontract.SessionDeliveryIntent, deliver func(runtimecontract.SessionDeliveryReceipt) error, fileAccess *modelFileAccess) (join, reconcile func()) {
	stop := make(chan struct{})
	done := make(chan struct{})
	admitted := make(map[string]runtimecontract.SessionDeliveryIntent)
	go func() {
		defer close(done)
		paused := false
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
