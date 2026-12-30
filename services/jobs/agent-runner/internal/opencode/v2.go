package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

const (
	// MaximumAttachmentBytes caps the aggregate binary payload so both prompt and readback
	// fit the runner's HTTP budget after base64 encoding.
	// MaximumAttachmentBytes ограничивает общий объём вложений с учётом base64 при отправке и чтении.
	MaximumAttachmentBytes = 8 << 20

	// v2IntentKey binds a native inbox or transcript record to the immutable platform payload.
	// v2IntentKey связывает native inbox или сообщение с неизменяемой нагрузкой платформы.
	v2IntentKey = "kodexIntent"

	// NativeV2Version is the exact upstream release qualified by the versioned session wire tests.
	// NativeV2Version закрепляет релиз upstream, проверенный тестами протокола сессии.
	NativeV2Version = runtimecontract.OpenCodeVersion
)

var (
	// ErrRetriedPayload indicates that a native ID already belongs to a different immutable delivery.
	// ErrRetriedPayload означает, что native ID уже принадлежит другой неизменяемой доставке.
	ErrRetriedPayload = errors.New("OpenCode message ID belongs to another delivery payload")

	// ErrUnsupportedAttachment rejects unsupported content before it enters the model's inbox.
	// ErrUnsupportedAttachment отклоняет неподдерживаемый тип до записи в inbox модели.
	ErrUnsupportedAttachment = errors.New("OpenCode attachment format is unsupported")
)

// DeliveryMode determines where the native runner may promote the message from its durable inbox.
// DeliveryMode определяет, на какой границе runner может принять сообщение из durable inbox.
type DeliveryMode string

const (
	// DeliverySteer admits input at the next safe model boundary.
	// DeliverySteer допускает ввод на ближайшей безопасной границе вызова модели.
	DeliverySteer DeliveryMode = "steer"

	// DeliveryQueue waits for the current agent work to finish.
	// DeliveryQueue ждёт окончания текущей работы агента.
	DeliveryQueue DeliveryMode = "queue"
)

// DeliveryState distinguishes native admission, transcript delivery and a proven absence after cancellation.
// DeliveryState различает приём в native inbox, доставку в историю и подтверждённое отсутствие после отмены.
type DeliveryState string

const (
	// DeliveryAbsent means the owner found neither a queued item nor an exact transcript message.
	// DeliveryAbsent означает, что в inbox и истории нет записи с точным ID.
	DeliveryAbsent DeliveryState = "ABSENT"

	// DeliveryPending means the exact message exists only in the native pending inbox.
	// DeliveryPending означает, что точное сообщение находится во входящей очереди.
	DeliveryPending DeliveryState = "PENDING"

	// DeliveryDelivered means OpenCode promoted the exact input into its transcript.
	// DeliveryDelivered означает, что OpenCode доставил точный ввод в историю сессии.
	DeliveryDelivered DeliveryState = "DELIVERED"

	// DeliveryCancelled follows verified removal or absence under the same writer custody.
	// DeliveryCancelled означает подтверждённое удаление или отсутствие у того же исполнителя.
	DeliveryCancelled DeliveryState = "CANCELLED"
)

// Attachment carries a strictly bound file supplied inline to OpenCode. Only the constructor
// accepts bytes, so caller-selected URLs and local file paths do not cross this boundary.
// Attachment передаёт OpenCode проверенные байты. Произвольные URL и локальные пути не принимаются.
type Attachment struct {
	name string
	mime string
	data []byte
}

// ValidInputIdentity checks the exact bounded identifier accepted by V2 without treating it as authority.
// ValidInputIdentity проверяет ограниченный идентификатор V2 без назначения полномочий.
func ValidInputIdentity(id string) bool { return nativeMessagePattern.MatchString(id) }

// NewAttachment validates the caller-selected name and confirms that the bytes match the tool's open
// formats. The caller checks permission, immutable object digest, and the model's media capability.
// NewAttachment проверяет имя и формат байтов. Вызывающий проверяет права, digest и возможности модели.
func NewAttachment(name, mime string, data []byte) (Attachment, error) {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsAny(name, "/\\\x00\r\n") ||
		len(data) == 0 || len(data) > MaximumAttachmentBytes {
		return Attachment{}, ErrUnsupportedAttachment
	}
	detected := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
		if detected != mime {
			return Attachment{}, ErrUnsupportedAttachment
		}
	default:
		if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) || !strings.HasPrefix(detected, "text/") {
			return Attachment{}, ErrUnsupportedAttachment
		}
		mime = "text/plain"
	}
	return Attachment{name: name, mime: mime, data: append([]byte(nil), data...)}, nil
}

// Input contains one immutable native delivery. An owner that retains pending inputs in a durable
// outbox may safely reuse the same ID and wire payload for transport reconciliation.
// Input хранит неизменяемую native-доставку. Владелец durable outbox повторно использует точный ID и байты.
type Input struct {
	ID       string
	Text     string
	Files    []Attachment
	Delivery DeliveryMode
	Resume   bool
	// WorkDelivery binds an owner-claimed user message to its record at model transport.
	// WorkDelivery связывает принятое платформой сообщение с записью владельца на границе модели.
	WorkDelivery bool
	// WorkManifest marks a runner-generated delivery manifest suffix. Free-form user text
	// cannot declare its own attachment paths to the current runtime projection.
	// WorkManifest отмечает добавленный исполнителем манифест. Обычный текст сообщения
	// не может объявить свои пути вложений для сводки текущего хода.
	WorkManifest bool
}

// nativeFile is the exact URI-based prompt input accepted by the pinned v2 API.
// nativeFile представляет URI-вложение, которое принимает закреплённый v2 API.
type nativeFile struct {
	Name string `json:"name"`
	URI  string `json:"uri"`
}

// nativePrompt carries the bounded v2 wire payload plus an opaque commitment retained by OpenCode.
// nativePrompt содержит ограниченную нагрузку v2 и digest, сохраняемый OpenCode.
type nativePrompt struct {
	ID       string            `json:"id"`
	Text     string            `json:"text"`
	Files    []nativeFile      `json:"files,omitempty"`
	Delivery DeliveryMode      `json:"delivery"`
	Resume   bool              `json:"resume"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// encodeNativePrompt canonicalizes the immutable intent before admission. Resume is a scheduling
// choice and OpenCode ignores changes to delivery on a duplicate, so both calls keep one commitment.
// encodeNativePrompt канонизирует намерение до приёма. Resume влияет лишь на планирование и не меняет digest.
func encodeNativePrompt(input Input) (nativePrompt, error) {
	if !nativeMessagePattern.MatchString(input.ID) || len(input.Text) > 1<<20 || !utf8.ValidString(input.Text) ||
		strings.ContainsRune(input.Text, 0) || len(input.Files) > 32 ||
		(input.Delivery != DeliverySteer && input.Delivery != DeliveryQueue) ||
		(strings.TrimSpace(input.Text) == "" && len(input.Files) == 0) {
		return nativePrompt{}, ErrProtocol
	}
	prompt := nativePrompt{ID: input.ID, Text: input.Text, Delivery: input.Delivery}
	total := 0
	for _, attachment := range input.Files {
		total += len(attachment.data)
		if attachment.name == "" || total > MaximumAttachmentBytes {
			return nativePrompt{}, ErrUnsupportedAttachment
		}
		prompt.Files = append(prompt.Files, nativeFile{
			Name: attachment.name, URI: "data:" + attachment.mime + ";base64," + base64.StdEncoding.EncodeToString(attachment.data),
		})
	}
	encoded, err := json.Marshal(prompt)
	if err != nil {
		return nativePrompt{}, ErrProtocol
	}
	digest := sha256.Sum256(encoded)
	prompt.Metadata = map[string]string{v2IntentKey: hex.EncodeToString(digest[:])}
	if input.WorkDelivery {
		if !runtimecontract.ValidSessionDeliveryNativeID(input.ID) {
			return nativePrompt{}, ErrProtocol
		}
		prompt.Metadata["kodexWorkDelivery"] = "1"
		if input.WorkManifest {
			index := strings.LastIndex(input.Text, "\n\n")
			if index < 0 || !json.Valid([]byte(input.Text[index+2:])) {
				return nativePrompt{}, ErrProtocol
			}
			digest := sha256.Sum256([]byte(input.Text[index+2:]))
			prompt.Metadata["kodexWorkManifest"] = hex.EncodeToString(digest[:])
		}
	}
	prompt.Resume = input.Resume
	return prompt, nil
}

// inboxItem omits raw prompt bytes and reads only the stored metadata and scoped identity.
// inboxItem читает только metadata и ID в проверенной области, без сохранения байтов сообщения.
type inboxItem struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
	Type      string `json:"type"`
	Payload   struct {
		Metadata map[string]json.RawMessage `json:"metadata"`
	} `json:"payload"`
}

// verifyNativeIntent closes a reused native ID that no longer corresponds to this delivery revision.
// verifyNativeIntent отклоняет повторно использованный native ID при расхождении редакции.
func verifyNativeIntent(metadata map[string]json.RawMessage, expected string) error {
	var actual string
	if json.Unmarshal(metadata[v2IntentKey], &actual) != nil || actual != expected {
		return ErrRetriedPayload
	}
	return nil
}

// Admit records a new prompt before execution. A successful response proves admission, while transcript
// readback or a scoped inbox.delivered event independently proves delivery.
// Admit сохраняет сообщение перед выполнением. Доставку подтверждает история или событие inbox.delivered.
func (client *Client) Admit(ctx context.Context, sessionID string, input Input) error {
	if input.Resume {
		return ErrProtocol
	}
	return client.submitNativePrompt(ctx, sessionID, input)
}

// ResumePending wakes the exact admitted revision. The owner calls it after successful admission
// readback and within the same session coordination window as interrupt, pause and replacement.
// ResumePending возобновляет точную принятую редакцию под той же блокировкой владельца, что Stop и замена.
func (client *Client) ResumePending(ctx context.Context, sessionID string, input Input) (DeliveryState, error) {
	state, err := client.ReadDelivery(ctx, sessionID, input)
	if err != nil || state != DeliveryPending {
		return state, err
	}
	input.Resume = true
	if err := client.submitNativePrompt(ctx, sessionID, input); err != nil {
		return "", err
	}
	return DeliveryPending, nil
}

// submitNativePrompt posts one stable intent, then compares the upstream receipt to the exact payload.
// submitNativePrompt отправляет одно стабильное намерение и сверяет квитанцию с точной нагрузкой.
func (client *Client) submitNativePrompt(ctx context.Context, sessionID string, input Input) error {
	if !nativeSessionPattern.MatchString(sessionID) {
		return ErrProtocol
	}
	prompt, err := encodeNativePrompt(input)
	if err != nil {
		return err
	}
	var result struct {
		Data inboxItem `json:"data"`
	}
	if err := client.call(ctx, http.MethodPost, "/api/session/"+sessionID+"/prompt", prompt, &result); err != nil {
		return err
	}
	if result.Data.ID != input.ID || result.Data.SessionID != sessionID || result.Data.Type != "user" {
		return ErrProtocol
	}
	return verifyNativeIntent(result.Data.Payload.Metadata, prompt.Metadata[v2IntentKey])
}

// InterruptAndWait requests a stop for one native session and waits for process-local cleanup.
// The owner must serialize concurrent admissions until it has applied the requested pause or replacement.
// InterruptAndWait прерывает одну сессию и ждёт завершения очистки. Владелец сериализует параллельный ввод.
func (client *Client) InterruptAndWait(ctx context.Context, sessionID string) error {
	if !nativeSessionPattern.MatchString(sessionID) {
		return ErrProtocol
	}
	var response struct {
		Interrupted *bool `json:"interrupted"`
	}
	if err := client.call(ctx, http.MethodPost, "/api/session/"+sessionID+"/interrupt?resume=false", nil, &response); err != nil {
		// During transport failure the operation may have reached OpenCode. Wait readback can
		// still establish that execution is settled, including when it finished naturally.
		// Сбой транспорта не исключает принятую остановку; wait подтверждает и штатное завершение.
		if !errors.Is(err, ErrUnavailable) {
			return err
		}
	} else if response.Interrupted == nil {
		return ErrProtocol
	}
	return client.WaitIdle(ctx, sessionID)
}

// WaitIdle confirms that the pinned server has joined this session's local execution.
// WaitIdle подтверждает завершение локального выполнения сессии в закреплённом сервере.
func (client *Client) WaitIdle(ctx context.Context, sessionID string) error {
	if !nativeSessionPattern.MatchString(sessionID) {
		return ErrProtocol
	}
	return client.noContent(ctx, http.MethodPost, "/api/experimental/session/"+sessionID+"/wait", nil)
}

// noContent rejects an unrelated success response when the native route promises HTTP 204.
// noContent отклоняет посторонний успешный ответ, если native-операция возвращает HTTP 204.
func (client *Client) noContent(ctx context.Context, method, path string, input any) error {
	response, err := client.request(ctx, method, path, input)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 512))
		return ErrProtocol
	}
	return nil
}

// ReadV2PendingWorkIDs reads the entire settled inbox before any operation can wake it.
// Unknown item kinds or native IDs have no work-message authorization and block automatic wake.
// ReadV2PendingWorkIDs читает весь ожидающий inbox до запуска. Неизвестный ввод блокирует автоматическое выполнение.
func (client *Client) ReadV2PendingWorkIDs(ctx context.Context, sessionID string) ([]string, error) {
	if !nativeSessionPattern.MatchString(sessionID) {
		return nil, ErrProtocol
	}
	var inbox struct {
		Data []inboxItem `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, "/api/session/"+sessionID+"/inbox", nil, &inbox); err != nil {
		return nil, err
	}
	if inbox.Data == nil || len(inbox.Data) > 64 {
		return nil, ErrProtocol
	}
	ids := make([]string, 0, len(inbox.Data))
	for _, item := range inbox.Data {
		if item.SessionID != sessionID || item.Type != "user" || !runtimecontract.ValidSessionDeliveryNativeID(item.ID) {
			return nil, ErrProtocol
		}
		ids = append(ids, item.ID)
	}
	if len(ids) != 0 && !(runtimecontract.SessionDeliveryAccessRequest{Purpose: "RESUME", NativeIDs: ids}).Valid() {
		return nil, ErrProtocol
	}
	return ids, nil
}

// ReadDelivery identifies the exact current revision. Checking the pending projection before the
// transcript avoids missing a request that crossed the delivery boundary between reads.
// ReadDelivery сверяет точную редакцию. Сначала inbox, затем история, чтобы учесть переход между чтениями.
func (client *Client) ReadDelivery(ctx context.Context, sessionID string, input Input) (DeliveryState, error) {
	prompt, err := encodeNativePrompt(input)
	if err != nil {
		return "", err
	}
	return client.readDelivery(ctx, sessionID, input.ID, func(metadata map[string]json.RawMessage) error {
		return verifyNativeIntent(metadata, prompt.Metadata[v2IntentKey])
	})
}

// readDelivery reads pending state first, then transcript, using the supplied identity check.
// readDelivery читает inbox перед историей сообщения и применяет проверку идентичности.
func (client *Client) readDelivery(ctx context.Context, sessionID, messageID string,
	verify func(map[string]json.RawMessage) error) (DeliveryState, error) {
	if !nativeSessionPattern.MatchString(sessionID) {
		return "", ErrProtocol
	}
	path := "/api/session/" + sessionID
	var inbox struct {
		Data []inboxItem `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, path+"/inbox", nil, &inbox); err != nil {
		return "", err
	}
	if inbox.Data == nil {
		return "", ErrProtocol
	}
	for _, item := range inbox.Data {
		if item.ID == messageID {
			if item.SessionID != sessionID || item.Type != "user" {
				return "", ErrProtocol
			}
			if err := verify(item.Payload.Metadata); err != nil {
				return "", err
			}
			return DeliveryPending, nil
		}
	}
	return client.readDelivered(ctx, path, messageID, verify)
}

// readDelivered consults the exact native transcript item. An owner uses the separate session
// readback to establish ownership before treating a missing message as absence.
// readDelivered читает точное сообщение. Отдельная проверка сессии подтверждает область владельца.
func (client *Client) readDelivered(ctx context.Context, path, messageID string,
	verify func(map[string]json.RawMessage) error) (DeliveryState, error) {
	var message struct {
		Data struct {
			ID       string                     `json:"id"`
			Type     string                     `json:"type"`
			Metadata map[string]json.RawMessage `json:"metadata"`
		} `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, path+"/message/"+messageID, nil, &message); err != nil {
		var failure *APIError
		if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
			return DeliveryAbsent, nil
		}
		return "", err
	}
	if message.Data.ID != messageID || message.Data.Type != "user" {
		return "", ErrProtocol
	}
	if err := verify(message.Data.Metadata); err != nil {
		return "", err
	}
	return DeliveryDelivered, nil
}

// CancelOwnedPending cancels a currently observed owner-assigned work input without its payload.
// It reads both projections after DELETE. Initial absence requires continuous writer custody
// and a confirmed native session, because a restored checkpoint may omit the prior inbox.
// CancelOwnedPending отменяет наблюдаемое сообщение владельца без исходного payload.
// После DELETE сверяет обе проекции. Начальное отсутствие требует непрерывного владения
// и подтверждённой сессии, поскольку checkpoint мог не содержать прежнюю очередь.
func (client *Client) CancelOwnedPending(ctx context.Context, sessionID, messageID string, continuousCustody bool) (DeliveryState, error) {
	if !runtimecontract.ValidSessionDeliveryNativeID(messageID) {
		return "", ErrProtocol
	}
	state, err := client.readDelivery(ctx, sessionID, messageID, verifyOwnedWorkIntent)
	if err != nil || state == DeliveryDelivered || (state == DeliveryAbsent && !continuousCustody) {
		return state, err
	}
	path := "/api/session/" + sessionID
	if state == DeliveryPending {
		if err := client.noContent(ctx, http.MethodDelete, path+"/inbox/"+messageID, nil); err != nil {
			return "", err
		}
		state, err = client.readDelivery(ctx, sessionID, messageID, verifyOwnedWorkIntent)
		if err != nil || state != DeliveryAbsent {
			return state, err
		}
	}
	var session struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, path, nil, &session); err != nil {
		return "", err
	}
	if session.Data.ID != sessionID {
		return "", ErrProtocol
	}
	return DeliveryCancelled, nil
}

// verifyOwnedWorkIntent requires the original application commitment without reopening payload bytes.
// The caller already proved ownership of the deterministic recipient ID within the same session.
// verifyOwnedWorkIntent проверяет исходный маркер платформы без чтения payload.
// Право на стабильный ID адресата в этой сессии подтверждено до вызова.
func verifyOwnedWorkIntent(metadata map[string]json.RawMessage) error {
	var commitment string
	if json.Unmarshal(metadata[v2IntentKey], &commitment) != nil || !runtimecontract.ValidSessionDeliveryNativeID("msg_"+commitment) {
		return ErrRetriedPayload
	}
	return nil
}
