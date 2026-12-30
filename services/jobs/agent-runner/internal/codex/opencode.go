package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/security"
)

const (
	// openCodeExecutable is an immutable image-owned binary, never a prompt-selected command.
	// openCodeExecutable — immutable image-owned binary, не команда из prompt.
	openCodeExecutable = "/usr/local/bin/opencode"
	// openCodeAPIKeyEnvironment confines the model key to the provider process environment.
	// openCodeAPIKeyEnvironment ограничивает ключ модели окружением provider process.
	openCodeAPIKeyEnvironment = "KODEX_MODEL_PROVIDER_API_KEY"
)

// errOpenCodeProvider is the safe adapter failure without provider text, paths or credentials.
// errOpenCodeProvider — безопасный отказ адаптера без текста провайдера, paths или credentials.
var errOpenCodeProvider = errors.New("OpenCode provider execution is unavailable")

// OpenCodeConfiguration builds only the managed-MCP profile; credentials remain environment references.
// It validates provider/model metadata and the exact local bridge, not execution authority or readiness.
// OpenCodeConfiguration создаёт только managed-MCP profile; credentials остаются environment references.
// Проверяет metadata и exact local bridge, не execution authority или readiness.
func OpenCodeConfiguration(input model.Input, bridgeURL string) ([]byte, error) {
	if input.Provider != "opencode" || input.ModelProvider == nil || input.ModelProvider.Validate() != nil ||
		(len(input.EnvironmentTools) != 0 && !input.EnvironmentPolicy.ManagedWorkspace) ||
		input.ModelProvider.ValidateRuntimePreferences(input.Model, input.ConfigOverlay, input.EffectiveReasoningEffort, input.ReasoningMode) != nil {
		return nil, ErrRuntimeProfile
	}
	selected, found := input.ModelProvider.Model(input.Model)
	endpoint, err := url.Parse(bridgeURL)
	if !found || err != nil || endpoint.Scheme != "http" || endpoint.Hostname() != "127.0.0.1" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || endpoint.RawPath != "" ||
		(endpoint.Path != "" && endpoint.Path != "/" && endpoint.Path != "/mcp") {
		return nil, ErrRuntimeProfile
	}
	port, err := strconv.Atoi(endpoint.Port())
	if err != nil || port < 1024 || port > 65535 || endpoint.Host != "127.0.0.1:"+strconv.Itoa(port) {
		return nil, ErrRuntimeProfile
	}
	provider := input.ModelProvider
	effectiveCache, err := provider.ResolveRuntimeModelCache(input.Model, input.ConfigOverlay)
	if err != nil {
		return nil, err
	}
	contextPolicy, err := selected.ResolveRuntimeContext(input.ConfigOverlay)
	if err != nil {
		return nil, err
	}
	modelRef := provider.ProviderID + "/" + input.Model
	permissions := []map[string]string{
		{"action": "*", "resource": "*", "effect": "deny"},
		{"action": "kodex_*", "resource": "*", "effect": "allow"},
	}
	policies := []map[string]string{
		{"action": "provider.use", "resource": "*", "effect": "deny"},
		{"action": "provider.use", "resource": provider.ProviderID, "effect": "allow"},
		{"action": "tool.use", "resource": "*", "effect": "deny"},
		{"action": "tool.use", "resource": "kodex_*:*", "effect": "allow"},
		{"action": "experimental.server.pair", "resource": "*", "effect": "deny"},
	}
	serverTimeout := int(runtimecontract.ShorterTimeout(runtimecontract.MaximumSynchronousMCPToolTimeoutSeconds*time.Second, input.EnvironmentPolicy.Resources.ToolSeconds) / time.Millisecond)
	mcpServers := map[string]any{
		"kodex": map[string]any{"type": "remote", "url": bridgeURL, "oauth": false, "protocol": "legacy", "codemode": false,
			"timeout": map[string]int{"execution": serverTimeout}, "headers": map[string]string{"Authorization": "Bearer {env:KODEX_MCP_PROXY_TOKEN}"}},
	}
	modelSettings := map[string]any{}
	if input.EffectiveReasoningEffort != "" {
		modelSettings["reasoningEffort"] = input.EffectiveReasoningEffort
	}
	budget, err := provider.ResolveRuntimeThinkingBudget(input.Model, input.ConfigOverlay)
	if err != nil {
		return nil, err
	}
	if budget != nil {
		modelSettings["thinking"] = map[string]any{"type": "enabled", "budgetTokens": *budget}
	}
	if effectiveCache.Mechanism == "ANTHROPIC_EPHEMERAL" {
		modelSettings["cacheControl"] = map[string]string{"type": "ephemeral"}
	}
	modelConfig := map[string]any{"name": input.Model, "settings": modelSettings, "limit": map[string]int{"context": contextPolicy.WindowTokens, "output": selected.MaximumOutputTokens}}
	if selected.ImageInput {
		modelConfig["capabilities"] = map[string]any{"input": []string{"text", "image"}}
	}
	providerSettings := map[string]any{"baseURL": provider.ProxyBaseURL(), "apiKey": "{env:" + openCodeAPIKeyEnvironment + "}"}
	if !input.EnvironmentPolicy.Resources.ValidTimeouts() {
		return nil, ErrRuntimeProfile
	}
	// Сроки SDK ограничивают получение заголовков и отдельных пакетов.
	// Таймеры содержательных дельт работают на уровне транспорта.
	requestSeconds, _, _ := modelRequestLimits(input.EnvironmentPolicy.Resources)
	providerSettings["headerTimeout"] = requestSeconds * 1000
	providerSettings["chunkTimeout"] = requestSeconds * 1000
	configuration := map[string]any{
		"$schema": "https://opencode.ai/config.json", "model": modelRef,
		"update": "disable", "share": "disabled", "snapshots": false, "automations": false, "default_agent": "build",
		"agents":     map[string]any{"title": map[string]any{"model": modelRef}, "compaction": map[string]any{"model": modelRef}},
		"compaction": map[string]bool{"auto": contextPolicy.AutoCompaction, "background": false},
		"providers": map[string]any{provider.ProviderID: map[string]any{
			"package": provider.AdapterPackage(), "name": "Kodex managed model gateway",
			"settings": providerSettings,
			"models":   map[string]any{input.Model: modelConfig},
		}},
		"mcp": map[string]any{"servers": mcpServers},
	}
	if input.ContextSnapshot != nil && input.ContextSnapshot.ValidateFor(input, time.Now()) != nil {
		return nil, ErrRuntimeProfile
	}
	if input.ContextSnapshot != nil && len(input.ContextSnapshot.Skills) > 0 {
		policies = append(policies, map[string]string{"action": "skill.use", "resource": "*", "effect": "deny"})
		for index := range input.ContextSnapshot.Skills {
			id := nativeSkillID(index)
			policies = append(policies, map[string]string{"action": "skill.use", "resource": id, "effect": "allow"})
			permissions = append(permissions, map[string]string{"action": "skill", "resource": id, "effect": "allow"})
		}
		policies = append(policies, map[string]string{"action": "tool.use", "resource": "skill:*", "effect": "allow"})
		permissions = append(permissions, map[string]string{"action": "read_skill_file", "resource": "*", "effect": "allow"})
		policies = append(policies, map[string]string{"action": "tool.use", "resource": "read_skill_file:*", "effect": "allow"})
	}
	if names := runtimecontract.RuntimeWorkspaceToolNames(input); len(names) > 0 {
		for _, name := range names {
			action := "workspace_" + name
			permissions = append(permissions, map[string]string{"action": action, "resource": "*", "effect": "allow"})
			policies = append(policies, map[string]string{"action": "tool.use", "resource": action + ":*", "effect": "allow"})
		}
		endpoint.Path = "/workspace/mcp"
		mcpServers["workspace"] = map[string]any{"type": "remote", "url": endpoint.String(), "oauth": false, "protocol": "legacy", "codemode": false,
			"timeout": map[string]int{"execution": serverTimeout}, "headers": map[string]string{"Authorization": "Bearer {env:KODEX_MCP_PROXY_TOKEN}"}}
	}
	configuration["permissions"], configuration["policies"] = permissions, policies
	raw, err := json.Marshal(configuration)
	if err != nil {
		return nil, ErrRuntimeProfile
	}
	return raw, nil
}

// mayBindRestoredTurnModel restricts model changes to ordinary turns after checkpoint verification.
// Control Plane has already authorized the route and pinned the checkpoint in this lease.
// mayBindRestoredTurnModel допускает смену модели только у обычного хода после проверки контрольной точки.
// Control Plane уже проверил маршрут и закрепил контрольную точку за этой арендой.
func mayBindRestoredTurnModel(input model.Input) bool {
	return input.NativeSession != nil && input.Mode == runtimecontract.RunnerModeTurn &&
		input.AssistantScope == runtimecontract.AssistantScopeNone && input.AssistantProfileRef == "" &&
		!input.WorkMessagePump && input.RootInitiatorRef != "" && input.ProjectRef != "" && input.TurnRef != ""
}

// executeOpenCodeTurn invokes the actual native API loop with a fresh current system materialization.
// It restores only an owner-selected export and publishes state only after positive native writer join.
// executeOpenCodeTurn вызывает настоящий native API loop со свежей current system materialization.
// Восстанавливает лишь owner-selected export и публикует state только после positive native writer join.
func executeOpenCodeTurn(ctx context.Context, input model.Input, prompt []byte, bridgeURL, mcpToken string, auth []byte, activity func(runtimecontract.RuntimeActivity) error, commands <-chan runtimecontract.SessionDeliveryIntent,
	receipt func(runtimecontract.SessionDeliveryReceipt) error, fileAccess *modelFileAccess) (result Result, resultErr error) {
	if ValidateRuntimeProfile(input) != nil || activity == nil || (len(prompt) == 0) != input.WorkMessagePump || len(prompt) > 1<<20 {
		return Result{}, ErrRuntimeProfile
	}
	config, err := OpenCodeConfiguration(input, bridgeURL)
	if err != nil {
		return Result{}, err
	}
	snapshot, err := input.RequiredContextSnapshot(time.Now())
	if err != nil || verifyProviderContext(input, snapshot) != nil || runtimecontract.ValidateManagedMCPReadiness(input, time.Now()) != nil {
		return Result{}, ErrRuntimeProfile
	}
	ctx, cancel := snapshot.BoundExecutionContext(ctx)
	defer cancel()
	key, err := runtimecontract.DecodeGatewayProviderAuthentication(auth, input.ModelProvider.DefinitionKey())
	if err != nil {
		return Result{}, ErrProviderAuthentication
	}
	defer clear(key)
	if security.VerifyProtectedRegular(openCodeExecutable, true) != nil {
		return Result{}, errOpenCodeProvider
	}
	generation, err := prepareNativeGeneration(input)
	if err != nil {
		return Result{}, atProviderStage(providerStageHomePrepare, err)
	}
	// Keep credentials and configuration in a fresh private HOME. A durable lease stores SQLite separately.
	// Credentials и настройки остаются во временном HOME. Постоянная аренда хранит SQLite отдельно.
	home, err := os.MkdirTemp("/tmp", "kodex-opencode-")
	if err != nil {
		return Result{}, errOpenCodeProvider
	}
	preparing := true
	defer cleanupOpenCodePreparation(home, &preparing)
	for _, directory := range []string{"config", "cache", "data", "state"} {
		if os.Mkdir(filepath.Join(home, directory), 0o700) != nil {
			return Result{}, errOpenCodeProvider
		}
	}
	systemText, err := currentSystemText(input)
	if err != nil {
		return Result{}, err
	}
	currentInstructions, err := native.InstallCurrentInstructions(home, systemText)
	if err != nil {
		return Result{}, err
	}
	skills, err := approvedSkillsCatalog(runtimecontract.RuntimeContextRoot, snapshot.Skills)
	if err != nil {
		return Result{}, err
	}
	currentSkills, err := native.InstallCurrentSkills(home, skills)
	if err != nil {
		return Result{}, err
	}
	memoryText, err := approvedMemoryContext(snapshot.Memories)
	if err != nil {
		return Result{}, err
	}
	currentMemory, err := native.InstallCurrentMemory(home, memoryText)
	if err != nil {
		return Result{}, err
	}
	facts, err := currentRuntimeFacts(input)
	if err != nil {
		return Result{}, err
	}
	if _, err := native.InstallCurrentRuntime(home, facts); err != nil {
		return Result{}, err
	}
	plugin, err := native.InstallV2Plugin(home)
	if err != nil {
		return Result{}, err
	}
	var nativeConfig map[string]any
	if json.Unmarshal(config, &nativeConfig) != nil {
		return Result{}, ErrRuntimeProfile
	}
	nativeConfig["plugins"] = []string{plugin}
	config, err = json.Marshal(nativeConfig)
	if err != nil {
		return Result{}, ErrRuntimeProfile
	}
	environment, err := openCodeEnvironment(home, config, string(key), mcpToken)
	if err != nil {
		return Result{}, err
	}
	api := input.ModelProvider.API
	if api == "" {
		api = runtimecontract.ModelAPIChatCompletions
	}
	routeKind := input.ModelProvider.RouteKind
	if routeKind == "" {
		routeKind = "DIRECT"
	}
	effectiveCache, err := input.ModelProvider.ResolveRuntimeModelCache(input.Model, input.ConfigOverlay)
	if err != nil {
		return Result{}, err
	}
	namespace := ""
	if effectiveCache.Mechanism == "VLLM_CACHE_SALT" || effectiveCache.Mechanism == "OPENAI_PROMPT_CACHE_KEY" {
		namespaceKey, keyErr := runtimecontract.DecodeModelCacheNamespaceKey(auth, input.ModelProvider.DefinitionKey())
		if keyErr == nil {
			namespace, keyErr = runtimecontract.ModelCacheNamespace(namespaceKey, input, effectiveCache.Requested.ReuseScope)
		}
		clear(namespaceKey)
		if keyErr != nil {
			if effectiveCache.Requested.Required || effectiveCache.Requested.NoReuse || effectiveCache.Requested.NoStore {
				return Result{}, runtimecontract.ErrInferenceCachePolicy
			}
			effectiveCache.Mechanism = "NONE"
			effectiveCache.NoReuse = false
		}
	}
	mechanism := effectiveCache.Mechanism
	if effectiveCache.Requested != nil && effectiveCache.Requested.Optimization == "PROVIDER_DEFAULT" && !effectiveCache.Requested.NoReuse && !effectiveCache.Requested.NoStore {
		mechanism = "PROVIDER_DEFAULT"
	}
	transport, err := json.Marshal(map[string]any{"provider_id": input.ModelProvider.ProviderID, "base_url": input.ModelProvider.ProxyBaseURL(),
		"api": api, "route_kind": routeKind, "model_id": input.Model, "inference_cache": map[string]any{"mechanism": mechanism, "no_reuse": effectiveCache.NoReuse, "namespace": namespace}})
	if err != nil {
		return Result{}, ErrRuntimeProfile
	}
	environment = append(environment, "KODEX_MODEL_TRANSPORT="+string(transport))
	environment = append(environment, "KODEX_NATIVE_REVISION="+input.RuntimeRevisionDigest, "KODEX_NATIVE_CURRENT_INSTRUCTIONS="+currentInstructions,
		"KODEX_NATIVE_CURRENT_MEMORY="+currentMemory, "KODEX_NATIVE_CURRENT_SKILLS="+currentSkills)
	measurementURL, _ := url.Parse(bridgeURL)
	measurementURL.Path = "/model-measurements"
	environment = append(environment, "KODEX_MODEL_MEASUREMENT_URL="+measurementURL.String())
	requestSeconds, firstSeconds, idleSeconds := modelRequestLimits(input.EnvironmentPolicy.Resources)
	environment = append(environment,
		"KODEX_MODEL_REQUEST_SECONDS="+strconv.FormatInt(requestSeconds, 10),
		"KODEX_MODEL_FIRST_DELTA_SECONDS="+strconv.FormatInt(firstSeconds, 10),
		"KODEX_MODEL_IDLE_SECONDS="+strconv.FormatInt(idleSeconds, 10))
	if deadline, ok := ctx.Deadline(); ok {
		environment = append(environment, "KODEX_MODEL_TURN_DEADLINE_MS="+strconv.FormatInt(deadline.UnixMilli(), 10))
	}
	accessURL := *measurementURL
	accessURL.Path = "/v1/executions/" + input.LeaseRef + "/delivery-access"
	environment = append(environment, "KODEX_MODEL_FILE_ACCESS_URL="+accessURL.String())
	nativeData := filepath.Join(home, "data")
	if input.WorkspaceStorage != nil {
		nativeData, err = prepareNativeLiveData(input, generation)
		if err != nil {
			return Result{}, atProviderStage(providerStageHomePrepare, err)
		}
	}
	if input.NativeSession != nil {
		if activity(runtimecontract.RuntimeActivity{Progress: nativeSessionRecovering}) != nil {
			return Result{}, atProviderStage(providerStageContext, errOpenCodeProvider)
		}
		source := filepath.Join(input.WorkspaceRoot, filepath.FromSlash(input.NativeSession.RelativePath))
		preparing = false
		if err := native.RestoreV2StateCheckpoint(nativeData, source, input.NativeSession.SessionID, input.NativeSession.SHA256); err != nil {
			return Result{}, atProviderStage(providerStageArchiveRestore, err)
		}
	}
	location, err := nativeWorkLocation(input)
	if err != nil {
		return Result{}, atProviderStage(providerStageHomePrepare, err)
	}
	preparing = false
	server, err := native.StartV2(ctx, home, location, nativeData, environment)
	if err != nil {
		// Unconfirmed startup cleanup retains its HOME rather than erasing a possible live writer.
		// Неподтверждённый startup cleanup сохраняет HOME, не удаляя возможного live writer.
		if server != nil {
			_ = server.Stop()
		}
		return Result{}, atProviderStage(providerStageProcessStart, err)
	}
	sessionID := ""
	defer func() {
		if resultErr != nil && sessionID != "" {
			// Native abort lets upstream close interrupted tool parts before the mandatory process join.
			// Native abort позволяет upstream закрыть interrupted tool parts до обязательного process join.
			abortContext, cancelAbort := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_ = server.Client.InterruptAndWait(abortContext, sessionID)
			cancelAbort()
		}
		if sessionID == "" {
			if server.Stop() != nil {
				resultErr = errors.Join(resultErr, atProviderStage(providerStageProcessStop, native.ErrWriterActive))
			}
			return
		}
		checkpointContext, stop := nativeCheckpointContext(ctx, input)
		defer stop()
		proof, captureErr := captureNativeCheckpoint(checkpointContext, input, server, sessionID, generation, string(key), mcpToken, namespace)
		if captureErr != nil {
			stage := providerStageArchiveCapture
			if errors.Is(captureErr, native.ErrWriterActive) {
				stage = providerStageProcessStop
			}
			resultErr = errors.Join(resultErr, atProviderStage(stage, captureErr))
			if server.Stop() != nil {
				resultErr = errors.Join(resultErr, atProviderStage(providerStageProcessStop, native.ErrWriterActive))
			}
			return
		}
		resultErr = errors.Join(resultErr, finishCapturedWorkspace(input, &result, proof, nativeData, home, native.RemoveManagedHome))
	}()
	candidate := sha256.Sum256([]byte(input.OrganizationRef + "\x00" + input.SessionRef))
	boundSessionID := "ses_" + hex.EncodeToString(candidate[:16])
	if input.NativeSession != nil && input.NativeSession.SessionID != boundSessionID {
		return Result{}, atProviderStage(providerStageThreadBind, runtimecontract.ErrNativeSession)
	}
	boundSession := native.V2Session{ID: boundSessionID, Title: "Kodex managed session"}
	boundSession.Model.ProviderID, boundSession.Model.ID = input.ModelProvider.ProviderID, input.Model
	if input.NativeSession != nil {
		bind := server.Client.ReadV2Session
		if mayBindRestoredTurnModel(input) {
			bind = server.Client.BindV2TurnModel
		}
		if err := bind(ctx, boundSession, location); err != nil {
			return Result{}, atProviderStage(providerStageThreadBind, err)
		}
	} else if err := server.Client.OpenV2Session(ctx, boundSession); err != nil {
		return Result{}, atProviderStage(providerStageThreadBind, err)
	}
	sessionID = boundSessionID
	observation := runtimecontract.BindProviderProcessObservation(input, runtimecontract.OpenCodeVersion)
	if activity(runtimecontract.RuntimeActivity{ProviderProcess: &observation}) != nil {
		return Result{}, errOpenCodeProvider
	}
	sum := sha256.Sum256([]byte(input.SessionRef + "\x00" + input.TurnRef + "\x00" + strconv.FormatInt(generation, 10)))
	identity := hex.EncodeToString(sum[:16])
	redact := func(text string) string {
		for _, secret := range []string{string(key), mcpToken, namespace} {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "[REDACTED]")
			}
		}
		return text
	}
	// Delivery callbacks are serialized and joined before inspecting the settled turn.
	// Доставка вызывает обработчик последовательно и завершается до чтения ответов.
	delivered := make(map[string]bool)
	recordDelivery := func(value runtimecontract.SessionDeliveryReceipt) error {
		err := receipt(value)
		if err == nil && value.State == "DELIVERED" && native.ValidInputIdentity(value.NativeID) && len(delivered) < 256 {
			delivered[value.NativeID] = true
		}
		return err
	}
	publishReply := func(reply native.SettledReply) error {
		message := runtimecontract.RuntimeAgentMessage{ItemID: "opencode-reply-" + reply.ID, Phase: runtimecontract.RuntimeMessageCommentary, Revision: 1, Text: redact(reply.Text)}
		return activity(runtimecontract.RuntimeActivity{Message: &message})
	}
	var turn native.TurnResult
	if input.WorkMessagePump {
		var nativeID string
		turn, nativeID, err = executeWorkMessagePump(ctx, server.Client, sessionID, location, accessURL.String(), mcpToken, commands, recordDelivery, fileAccess, publishReply)
		identity = strings.TrimPrefix(nativeID, "msg_")
	} else {
		// A continuation may wake every restored pending input. The dedicated owner pump validates
		// that entire inbox and keeps a fresh prompt from implicitly overriding a saved pause.
		// Продолжение может разбудить весь inbox. Только специальный путь сверяет его и сохраняет паузу.
		if input.NativeSession != nil {
			pending, pendingErr := server.Client.ReadV2PendingWorkIDs(ctx, sessionID)
			if pendingErr != nil || len(pending) > 0 {
				return Result{}, errWorkMessagePumpUnavailable
			}
		}
		if verifyWorkspaceInputs(ctx, input, bridgeURL, mcpToken) != nil {
			return Result{Outcome: "FAILED", FailureCode: "RUNTIME_ARTIFACT_INVALID", FinalMessage: "i18n:RUNTIME_ARTIFACT_INVALID"}, nil
		}
		turn, err = server.Client.ExecuteV2Turn(ctx, sessionID, location, native.Input{
			ID: "msg_" + identity, Text: string(prompt), Delivery: native.DeliverySteer,
		}, func() (func(), func()) {
			return runBrokerDeliverySession(ctx, server.Client, sessionID, commands, recordDelivery, fileAccess, publishReply)
		})
	}
	result.Usage = turn.Usage
	result.UsageCompleteness = runtimecontract.UsageUnknown
	if turn.Usage.TotalTokens > 0 {
		result.UsageCompleteness = runtimecontract.UsagePartial
	}
	if err != nil {
		if fileAccess.rejected() {
			result.Outcome, result.FailureCode = "FAILED", runtimecontract.RuntimeDeliveryAccessDeniedCode
			result.FinalMessage = "i18n:" + result.FailureCode
			return result, nil
		}
		if errors.Is(err, native.ErrAuthentication) {
			return result, atProviderStage(providerStageTerminalWait, ErrProviderAuthentication)
		}
		if errors.Is(err, native.ErrQuotaExceeded) {
			result.Outcome, result.FailureCode = "FAILED", "usage_limit_exceeded"
			return result, nil
		}
		return result, atProviderStage(providerStageTerminalWait, err)
	}
	result.Outcome, result.FinalMessage = "SUCCEEDED", redact(turn.FinalText)
	delete(delivered, "msg_"+identity)
	if len(delivered) > 0 {
		for _, reply := range server.Client.EarlierReplies(ctx, sessionID, "msg_"+identity, turn.FinalText, delivered) {
			if publishReply(reply) != nil {
				return result, errOpenCodeProvider
			}
		}
	}
	message := runtimecontract.RuntimeAgentMessage{ItemID: "opencode-final-" + identity, Phase: runtimecontract.RuntimeMessageFinal, Revision: 1, Text: result.FinalMessage}
	if activity(runtimecontract.RuntimeActivity{Message: &message}) != nil {
		return result, errOpenCodeProvider
	}
	return result, nil
}

// finishCapturedWorkspace preserves the verified writer join across a subsequent private HOME cleanup failure.
// The durable live directory must be removed before sealing. Neither cleanup operation can grant a capture.
// finishCapturedWorkspace сохраняет подтверждение остановки записи при последующем сбое очистки временного HOME.
// До подтверждения удаляется постоянная рабочая копия базы. Очистка сама по себе не подтверждает снимок.
func finishCapturedWorkspace(input model.Input, result *Result, proof *nativeCaptureProof, nativeData, home string, remove func(string) error) error {
	if proof == nil || !proof.sealed || !proof.bound(input) {
		return atProviderStage(providerStageArchiveCapture, native.ErrCheckpoint)
	}
	checkpoint := proof.Checkpoint
	result.NativeSession, result.nativeCapture = &checkpoint, proof
	if input.WorkspaceStorage != nil && remove(nativeData) != nil {
		_ = remove(home)
		return atProviderStage(providerStageArchiveCapture, native.ErrCheckpoint)
	}
	result.workspaceJoin = newWorkspaceJoinProof(input)
	if remove(home) != nil {
		return atProviderStage(providerStageHomePrepare, native.ErrCheckpoint)
	}
	return nil
}

// cleanupOpenCodePreparation removes current text only before any native process may have started.
// Restore/start uncertainty transfers cleanup back to the existing positive writer-join lifecycle.
// cleanupOpenCodePreparation удаляет current text только до возможного старта native process.
// Неопределённый restore/start сохраняет прежний cleanup lifecycle с положительным writer join.
func cleanupOpenCodePreparation(home string, preparing *bool) {
	if *preparing {
		_ = native.RemoveManagedHome(home)
	}
}

// finishOpenCodeProcess seals storage provenance only after the owned leader and pipe readers have joined and its process group is absent.
// It reaps only adopted children of this exact group, retains uncertain provider state and never derives authority from a model result.
// finishOpenCodeProcess создаёт storage provenance лишь после Wait leader/readers и подтверждённого отсутствия его process group.
// Reap ограничен adopted children этой группы; неизвестное состояние сохраняется, ответ модели не является authority.
func finishOpenCodeProcess(input model.Input, result Result, command *exec.Cmd, waitErr error) (Result, bool) {
	result.workspaceJoin = nil
	if command == nil || command.Process == nil || command.ProcessState == nil || command.SysProcAttr == nil ||
		!command.SysProcAttr.Setpgid || command.SysProcAttr.Pgid != 0 || errors.Is(waitErr, exec.ErrWaitDelay) {
		return result, false
	}
	deadline := time.Now().Add(terminationGrace)
	for {
		if errors.Is(syscall.Kill(-command.Process.Pid, 0), syscall.ESRCH) {
			result.workspaceJoin = newWorkspaceJoinProof(input)
			return result, true
		}
		if !time.Now().Before(deadline) {
			return result, false
		}
		for {
			var status syscall.WaitStatus
			pid, err := syscall.Wait4(-command.Process.Pid, &status, syscall.WNOHANG, nil)
			if err != nil || pid <= 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// openCodeEnvironment creates an explicit provider-only environment, excluding arbitrary role secrets.
// The managed MCP uses HTTP, so no credential-bearing shell/MCP child process is created.
// openCodeEnvironment создаёт explicit provider-only environment без произвольных role secrets.
// Managed MCP использует HTTP: credential-bearing shell/MCP child process не создаётся.
func openCodeEnvironment(home string, config []byte, key, mcpToken string) ([]string, error) {
	transport, err := runtimeTransportEnvironment()
	if err != nil {
		return nil, errOpenCodeProvider
	}
	values := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"),
		"OPENCODE_CONFIG_CONTENT=" + string(config), "OPENCODE_DISABLE_PROJECT_CONFIG=true",
		"OPENCODE_DISABLE_MODELS_FETCH=true", "OPENCODE_DISABLE_CLAUDE_CODE=true", "OPENCODE_DISABLE_FILEWATCHER=true",
		"OPENCODE_DISABLE_TERMINAL_TITLE=true", openCodeAPIKeyEnvironment + "=" + key, "KODEX_MCP_PROXY_TOKEN=" + mcpToken}
	for _, name := range runtimeTransportEnvironmentNames {
		values = append(values, name+"="+transport[name])
	}
	return values, nil
}

// allowedOpenCodeTool preserves the primary MCP-only profile and admits only the exact opted-in
// workspace catalog. Native shell/edit tools and unexpected local MCP names remain denied.
// allowedOpenCodeTool сохраняет primary MCP-only profile и допускает лишь exact opted-in
// workspace catalog. Native shell/edit tools и неожиданные local MCP names закрыты.
func allowedOpenCodeTool(input model.Input, name string) bool {
	if strings.HasPrefix(name, "kodex_") {
		return true
	}
	for _, tool := range runtimecontract.RuntimeWorkspaceToolNames(input) {
		if name == "workspace_"+tool {
			return true
		}
	}
	return false
}

// currentSystemText preserves the position of PURPOSE but keeps the actual task in its user role.
// Stage objectives and continuation pins differing from the task remain intact.
// currentSystemText сохраняет позицию PURPOSE, оставляя само задание в пользовательской роли.
// Цели этапов и привязки продолжений, отличные от задания, остаются без изменений.
func currentSystemText(input model.Input) (string, error) {
	if input.PromptServiceTemplateRevision == "" {
		return input.Instructions, nil
	}
	envelope, err := runtimecontract.DecodePromptService(input)
	if err != nil {
		return "", err
	}
	_, projected := model.FirstMessage(input, envelope)
	kept := envelope.Sections[:0]
	for _, section := range envelope.Sections {
		if projected && section.Source == "USER_TEMPLATE" && section.UserKind == "" {
			continue
		}
		if input.Task != "" && section.Content == input.Task &&
			(section.Source == "PLATFORM" && section.Slot == "PURPOSE" || section.UserKind == "AUTOMATION_TASK") {
			continue
		}
		kept = append(kept, section)
	}
	envelope.Sections = kept
	encoded, err := json.Marshal(envelope)
	return string(encoded), err
}

// modelRequestLimits resolves per-attempt ceilings without extending the outer turn deadline.
// modelRequestLimits выбирает ограничения одной попытки без продления общего срока хода.
func modelRequestLimits(resources runtimecontract.RuntimeResourcePolicy) (request, first, idle int64) {
	request, first, idle = 900, 180, 120
	if resources.ModelRequestSeconds != nil {
		request = *resources.ModelRequestSeconds
	}
	if resources.ModelFirstDeltaSeconds != nil {
		first = *resources.ModelFirstDeltaSeconds
	}
	if resources.ModelIdleSeconds != nil {
		idle = *resources.ModelIdleSeconds
	}
	return request, min(first, request), min(idle, request)
}
