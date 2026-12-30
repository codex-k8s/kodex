package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// ErrTurnInterrupted marks a settled native interruption rather than transport failure or success.
// ErrTurnInterrupted обозначает подтверждённое завершение прерванного выполнения, а не сетевой сбой.
var ErrTurnInterrupted = errors.New("OpenCode execution was interrupted")

// V2Session selects a server-owned session ID and an allowlisted model. OpenCode never derives
// platform ownership or credential selection from these native fields.
// V2Session передаёт серверный ID сессии и разрешённую модель без назначения прав или credentials.
type V2Session struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Model struct {
		ProviderID string `json:"providerID"`
		ID         string `json:"id"`
	} `json:"model"`
}

// CheckV2Readiness matches both server version and OS process identity before opening native state.
// CheckV2Readiness сверяет версию сервера и PID запущенного процесса до доступа к native state.
func (client *Client) CheckV2Readiness(ctx context.Context, pid int) error {
	if pid <= 1 {
		return ErrProtocol
	}
	var info struct {
		Version string `json:"version"`
		PID     int    `json:"pid"`
	}
	if err := client.call(ctx, http.MethodGet, "/api/info", nil, &info); err != nil {
		return err
	}
	if info.Version != NativeV2Version || info.PID != pid {
		return ErrProtocol
	}
	return nil
}

// OpenV2Session creates or reads the server-selected native session without generating a new ID
// after an uncertain response. Model mismatch requires reconciliation by its owner.
// OpenV2Session создаёт или читает сессию по серверному ID. Расхождение модели требует сверки владельца.
func (client *Client) OpenV2Session(ctx context.Context, session V2Session) error {
	if !nativeSessionPattern.MatchString(session.ID) || strings.TrimSpace(session.Title) == "" || len(session.Title) > 512 ||
		!runtimecontract.ValidModelProviderModelID(session.Model.ProviderID) || !runtimecontract.ValidModelProviderModelID(session.Model.ID) {
		return ErrProtocol
	}
	var result struct {
		Data V2Session `json:"data"`
	}
	if err := client.call(ctx, http.MethodPost, "/api/session", session, &result); err != nil {
		return err
	}
	if result.Data.ID != session.ID || result.Data.Model != session.Model {
		return ErrProtocol
	}
	return nil
}

// ReadV2Session checks the restored binding without enabling a cold start on missing state.
// ReadV2Session проверяет восстановленную привязку без права создать пустую сессию.
func (client *Client) ReadV2Session(ctx context.Context, expected V2Session, location string) error {
	matches, err := client.matchV2Session(ctx, expected, location)
	if err != nil {
		return err
	}
	if !matches {
		return ErrCheckpoint
	}
	return nil
}

// BindV2TurnModel applies only the current revision's model to a settled, restored session.
// The server is private to this lease. Never replay a model write or send a prompt on uncertain readback.
// BindV2TurnModel применяет модель текущей ревизии к восстановленной сессии без ожидающей работы.
// Сервер принадлежит одной аренде. Не повторяем запись и не отправляем запрос при неопределённом итоге.
func (client *Client) BindV2TurnModel(ctx context.Context, expected V2Session, location string) error {
	matches, err := client.matchV2Session(ctx, expected, location)
	if err != nil || matches {
		return err
	}
	if err := client.WaitIdle(ctx, expected.ID); err != nil {
		return err
	}
	pending, err := client.ReadV2PendingWorkIDs(ctx, expected.ID)
	if err != nil {
		return err
	}
	if len(pending) != 0 {
		return ErrCheckpoint
	}
	if err := client.noContent(ctx, http.MethodPost, "/api/session/"+expected.ID+"/model", map[string]any{"model": expected.Model}); err != nil {
		return err
	}
	return client.ReadV2Session(ctx, expected, location)
}

// matchV2Session distinguishes a valid model difference from missing or foreign checkpoint state.
// matchV2Session отличает смену модели от отсутствующего или чужого состояния сессии.
func (client *Client) matchV2Session(ctx context.Context, expected V2Session, location string) (bool, error) {
	if !nativeSessionPattern.MatchString(expected.ID) || location == "" ||
		!runtimecontract.ValidModelProviderModelID(expected.Model.ProviderID) || !runtimecontract.ValidModelProviderModelID(expected.Model.ID) {
		return false, ErrProtocol
	}
	var result struct {
		Data struct {
			V2Session
			Location struct{ Directory string } `json:"location"`
		} `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, "/api/session/"+expected.ID, nil, &result); err != nil {
		return false, err
	}
	if result.Data.ID != expected.ID || result.Data.Location.Directory != location ||
		!runtimecontract.ValidModelProviderModelID(result.Data.Model.ProviderID) || !runtimecontract.ValidModelProviderModelID(result.Data.Model.ID) {
		return false, ErrCheckpoint
	}
	return result.Data.Model == expected.Model, nil
}

// readV2Usage reads the settled cumulative counters of one authorized native session.
// readV2Usage читает накопленные счётчики одной авторизованной native-сессии.
func (client *Client) readV2Usage(ctx context.Context, sessionID string) (nativeTokens, error) {
	if !nativeSessionPattern.MatchString(sessionID) {
		return nativeTokens{}, ErrProtocol
	}
	var result struct {
		Data struct {
			ID     string        `json:"id"`
			Tokens *nativeTokens `json:"tokens"`
		} `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, "/api/session/"+sessionID, nil, &result); err != nil {
		return nativeTokens{}, err
	}
	if result.Data.ID != sessionID || result.Data.Tokens == nil {
		return nativeTokens{}, ErrProtocol
	}
	return *result.Data.Tokens, nil
}

// ExecuteV2Turn checks the managed plugin, admits immutable input in its live location, and
// reads the terminal outcome. Usage represents the observed delta for this session's lease.
// ExecuteV2Turn проверяет plugin, принимает ввод в локации и читает итог. Usage показывает измеренный прирост.
func (client *Client) ExecuteV2Turn(ctx context.Context, sessionID, location string, input Input, startDelivery func() (join, reconcile func())) (TurnResult, error) {
	return client.executeV2Turn(ctx, sessionID, location, input, true, startDelivery)
}

// ResumeV2Turn runs an already observed pending intent without attempting a new admission.
// ResumeV2Turn возобновляет наблюдаемую pending-запись без новой операции приёма.
func (client *Client) ResumeV2Turn(ctx context.Context, sessionID, location string, input Input, startDelivery func() (join, reconcile func())) (TurnResult, error) {
	return client.executeV2Turn(ctx, sessionID, location, input, false, startDelivery)
}

// executeV2Turn joins and measures one native execution with optional new input admission.
// executeV2Turn ждёт одно native-исполнение и измеряет его с необязательным приёмом новой записи.
func (client *Client) executeV2Turn(ctx context.Context, sessionID, location string, input Input, admit bool, startDelivery func() (join, reconcile func())) (TurnResult, error) {
	if err := client.CheckV2Plugin(ctx, location); err != nil {
		return TurnResult{}, err
	}
	before, usageErr := client.readV2Usage(ctx, sessionID)
	if admit {
		if err := client.Admit(ctx, sessionID, input); err != nil && !errors.Is(err, ErrUnavailable) {
			return TurnResult{}, err
		}
	}
	result := TurnResult{}
	final, err := client.finishV2Turn(ctx, sessionID, input, startDelivery)
	result.FinalText = final
	if after, readErr := client.readV2Usage(ctx, sessionID); usageErr == nil && readErr == nil {
		delta := nativeTokens{Input: after.Input - before.Input, Output: after.Output - before.Output, Reasoning: after.Reasoning - before.Reasoning}
		delta.Cache.Read = after.Cache.Read - before.Cache.Read
		delta.Cache.Write = after.Cache.Write - before.Cache.Write
		if usage, deltaErr := delta.usage(); deltaErr == nil {
			result.Usage = usage
		}
	}
	return result, err
}

// v2Message captures the fields used for delivery, successful stop and bounded output.
// It discards file contents and reasoning. The private terminal error body only supplies a closed error classification.
// v2Message исключает файлы и рассуждения. Закрытое тело ошибки используется только для классификации.
type v2Message struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Finish  string `json:"finish"`
	Outcome string `json:"outcome"`
	Time    struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Error *struct {
		Status   int `json:"status"`
		Response *struct {
			Body string `json:"body"`
		} `json:"response"`
	} `json:"error"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// ReadV2Final reads the session terminal and the assistant reply after the caller has confirmed
// the exact input was delivered and WaitIdle returned. No SSE or successful admission is treated as a final.
// ReadV2Final читает итог после подтверждённой доставки и WaitIdle. Успешный приём и SSE не считаются итогом.
func (client *Client) ReadV2Final(ctx context.Context, sessionID, messageID string) (string, error) {
	if !nativeSessionPattern.MatchString(sessionID) || !nativeMessagePattern.MatchString(messageID) {
		return "", ErrProtocol
	}
	path := "/api/session/" + sessionID + "/message"
	var input struct{ Data v2Message }
	if err := client.call(ctx, http.MethodGet, path+"/"+messageID, nil, &input); err != nil {
		return "", err
	}
	if input.Data.ID != messageID || input.Data.Type != "user" || input.Data.Time.Created <= 0 {
		return "", ErrProtocol
	}
	// The idle boundary records the outcome independently of any partial assistant output. Use a
	// type-filtered pair of lookups so large attachments and compaction do not obscure the final.
	// Idle хранит исход независимо от частичного ответа. Фильтры не дают вложениям скрыть последний итог.
	idle, err := client.latestV2Message(ctx, path, "idle")
	if err != nil {
		return "", err
	}
	if idle.Time.Created < input.Data.Time.Created {
		return "", ErrProtocol
	}
	if idle.Error != nil && (idle.Error.Status == http.StatusUnauthorized || idle.Error.Status == http.StatusForbidden) {
		return "", ErrAuthentication
	}
	switch idle.Outcome {
	case "succeeded":
	case "interrupted":
		return "", ErrTurnInterrupted
	default:
		if idle.Outcome == "failed" && idle.Error != nil && idle.Error.Response != nil && isProviderQuotaFailure(idle.Error.Response.Body) {
			return "", ErrQuotaExceeded
		}
		return "", ErrUnavailable
	}
	final, err := client.latestV2Message(ctx, path, "assistant")
	if err != nil {
		return "", err
	}
	if final.Error != nil || final.Finish != "stop" || final.Time.Created < input.Data.Time.Created ||
		final.Time.Completed < final.Time.Created || final.Time.Completed > idle.Time.Created {
		return "", ErrProtocol
	}
	return replyText(final)
}

// replyText limits the combined visible text without exposing tool payloads or reasoning.
// replyText ограничивает общий размер видимого ответа, исключая результаты инструментов и рассуждения.
func replyText(final v2Message) (string, error) {
	var text strings.Builder
	for _, part := range final.Content {
		if part.Type != "text" {
			continue
		}
		if len(part.Text) > runtimecontract.MaximumRuntimeMessageBytes-text.Len() {
			return "", ErrProtocol
		}
		text.WriteString(part.Text)
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", ErrProtocol
	}
	return text.String(), nil
}

// isProviderQuotaFailure recognizes the OpenAI wire error in a bounded JSON document, including a failed SSE request with HTTP 200.
// isProviderQuotaFailure распознаёт код OpenAI в ограниченном JSON, включая отказ внутри потока SSE с HTTP 200.
func isProviderQuotaFailure(body string) bool {
	if len(body) == 0 || len(body) > 64<<10 {
		return false
	}
	var failure struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return decodeNativeJSON([]byte(body), &failure) == nil && failure.Error.Type == "insufficient_quota"
}

// latestV2Message retrieves exactly one newest bounded native record of the requested kind.
// latestV2Message читает одну ограниченную последнюю запись запрошенного типа.
func (client *Client) latestV2Message(ctx context.Context, path, kind string) (v2Message, error) {
	var result struct {
		Data []v2Message `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, path+"?limit=1&type="+kind, nil, &result); err != nil {
		return v2Message{}, err
	}
	if len(result.Data) != 1 || result.Data[0].Type != kind || !nativeMessagePattern.MatchString(result.Data[0].ID) {
		return v2Message{}, ErrProtocol
	}
	return result.Data[0], nil
}

// finishV2Turn wakes one admitted input and reads the exact delivery and idle outcomes.
// finishV2Turn будит принятый ввод и сверяет точную доставку и завершение.
func (client *Client) finishV2Turn(ctx context.Context, sessionID string, input Input, startDelivery func() (join, reconcile func())) (string, error) {
	state, err := client.ResumePending(ctx, sessionID, input)
	if err != nil {
		return "", err
	}
	if state != DeliveryPending && state != DeliveryDelivered {
		return "", ErrUnavailable
	}
	var join, reconcile func()
	if startDelivery != nil {
		join, reconcile = startDelivery()
	}
	err = client.WaitIdle(ctx, sessionID)
	if join != nil {
		join()
	}
	if err != nil {
		return "", err
	}
	// A concurrently accepted interrupt can restart the session after the first idle observation.
	// Одновременно принятый interrupt может возобновить сессию после первого наблюдения покоя.
	if join != nil {
		if err := client.WaitIdle(ctx, sessionID); err != nil {
			return "", err
		}
	}
	if reconcile != nil {
		reconcile()
	}
	state, err = client.ReadDelivery(ctx, sessionID, input)
	if err != nil {
		return "", err
	}
	if state != DeliveryDelivered {
		return "", ErrProtocol
	}
	return client.ReadV2Final(ctx, sessionID, input.ID)
}

// ExportV2Transcript reads the settled projection for display or transfer. Pending inbox items,
// execution claims and workspace bytes require a separate durable store.
// ExportV2Transcript читает завершённую проекцию. Inbox, execution claims и workspace требуют своего хранения.
func (client *Client) ExportV2Transcript(ctx context.Context, sessionID string) (json.RawMessage, error) {
	if !nativeSessionPattern.MatchString(sessionID) {
		return nil, ErrProtocol
	}
	var result struct {
		Data json.RawMessage `json:"data"`
	}
	if err := client.call(ctx, http.MethodGet, "/api/experimental/session/"+sessionID+"/export", nil, &result); err != nil {
		return nil, err
	}
	var scope struct {
		Info     struct{ ID string } `json:"info"`
		Messages []json.RawMessage   `json:"messages"`
	}
	if decodeNativeJSON(result.Data, &scope) != nil || scope.Info.ID != sessionID || scope.Messages == nil {
		return nil, ErrCheckpoint
	}
	return result.Data, nil
}
