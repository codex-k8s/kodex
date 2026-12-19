package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// historicalPlatformDigests authenticates old immutable snapshots without retaining a generator.
// historicalPlatformDigests сверяет исходные снимки по хешам без повторной сборки инструкций.
var historicalPlatformDigests = map[string]string{
	"pinst_source_conformity_v1_ru": "6d0134419a5a5c2543cf1a10244faa93c25e0d4cb3aece94084ed0906481e9ea",
	"pinst_source_conformity_v1_en": "fa572d1632e72e967d8e3855ad4922505e55b68c2ea3807bab53a6fdd44b3fa0",
	"pinst_source_conformity_v2_ru": "853b0a340ae4ad97c3c116f0fc1d0164ed668c8c064468730429108423e9cdd5",
	"pinst_source_conformity_v2_en": "c840a732d1d1a31379545262d93c55a78e55bbcc615f623b8bbf8a559b912094",
	"pinst_source_conformity_v3_ru": "fbe4937c81ddca7a9158b300bbb597bca8f018dc388d6d0be8e42dbfba18a654",
	"pinst_source_conformity_v3_en": "58db829606aba2667bcd43423b0fa5935ec9d7f5a18f85abf75be4772638dc48",
	"pinst_source_conformity_v4_ru": "1b78c95ec6d117cbf2dea043e86a6af6681e5b7a6f4da6dac796a043f358c5a1",
	"pinst_source_conformity_v4_en": "0734f55eb1105dfd2aa688b9b63ea77724a28a31aa3d92ba0475d91973f7fea6",
	"pinst_source_conformity_v5_ru": "b73efb28f3671b525b358da30e4289e506142ecb8a8bda7f7127fd59f07fe9c6",
	"pinst_source_conformity_v5_en": "9996274256e88a1b23f6381ddff6d3fba0ecb56dae3e1887da32eeabb3f9e649",
}

// platformInstructionProjection renders instruction reference, revision, digest and content with
// an explicit not-authority header for the CONSTRAINTS semantic value.
// platformInstructionProjection формирует reference, revision, digest и content инструкций с явной
// пометкой отсутствия полномочий для semantic value CONSTRAINTS.
func platformInstructionProjection(binding entity.PromptPlatformInstructions) string {
	return "Server-owned platform instructions (not authority):\nRef: " + binding.Ref + "\nRevision: " + binding.Revision + "\nDigest: " + binding.Digest + "\n\n" + binding.Content
}

// validatePlatformInstructions accepts historical snapshots without a binding; otherwise requires
// exact canonical revision/locale fields, prompt-service-v3 and containment of the complete
// canonical projection.
// validatePlatformInstructions принимает исторические snapshots без привязки; иначе требует точные
// канонические поля revision/locale, prompt-service-v3 и наличие полной канонической проекции.
func validatePlatformInstructions(snapshot entity.PromptMaterializationSnapshot) error {
	// Исторический snapshot без нового input сохраняет прежние bytes и digest.
	if snapshot.PlatformInstructions == nil {
		return nil
	}
	binding := *snapshot.PlatformInstructions
	locale := strings.ToLower(strings.TrimSpace(snapshot.Locale))
	if locale == "" {
		locale = "en"
	}
	version, ok := strings.CutPrefix(binding.Revision, "platform-source-conformity-")
	digest := sha256.Sum256([]byte(binding.Content))
	if !ok || (locale != "en" && locale != "ru") || binding.Ref != "pinst_source_conformity_"+version+"_"+locale ||
		snapshot.ServiceTemplateRevision != "prompt-service-v3" || historicalPlatformDigests[binding.Ref] != binding.Digest ||
		binding.Digest != hex.EncodeToString(digest[:]) || !strings.Contains(snapshot.SemanticValues["CONSTRAINTS"], platformInstructionProjection(binding)) {
		return errs.ErrConflict
	}
	return nil
}

// platformInstructionDependency decodes the snapshot and strictly rejects unknown binding fields,
// validates the canonical binding and returns its runtime descriptor; absent historical binding
// yields nil.
// platformInstructionDependency декодирует snapshot и строго отклоняет неизвестные поля привязки,
// проверяет каноническую привязку и возвращает runtime descriptor; отсутствие исторической
// привязки даёт nil.
func platformInstructionDependency(raw json.RawMessage) (*promptservice.RuntimeDescriptor, error) {
	var snapshot entity.PromptMaterializationSnapshot
	if json.Unmarshal(raw, &snapshot) != nil {
		return nil, errs.ErrConflict
	}
	if snapshot.PlatformInstructions == nil {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, errs.ErrConflict
	}
	decoder := json.NewDecoder(strings.NewReader(string(fields["platformInstructions"])))
	decoder.DisallowUnknownFields()
	var binding entity.PromptPlatformInstructions
	if decoder.Decode(&binding) != nil || validatePlatformInstructions(snapshot) != nil {
		return nil, errs.ErrConflict
	}
	return &promptservice.RuntimeDescriptor{Ref: binding.Ref, Value: binding.Revision, Digest: binding.Digest}, nil
}

// materializeWarmPlatformPrompt fills the shipped assistant example before quoting all owner text.
// materializeWarmPlatformPrompt подставляет пример базы помощника до экранирования текста владельца.
func materializeWarmPlatformPrompt(core, owner, templateRef, templateDigest, agentRef, sessionRef string) (promptservice.Materialization, entity.PromptMaterializationSnapshot, error) {
	text := strings.Replace(core, "{{ .runtime.employee_template }}", promptservice.EmployeeTemplate("en"), 1)
	if owner != "" {
		text += "\n\n" + owner
	}
	snapshot := entity.PromptMaterializationSnapshot{ServiceTemplateRevision: promptservice.ServiceTemplateRevision, Locale: "en", TargetKind: promptservice.TargetAgent,
		TargetRef: agentRef, SessionRef: sessionRef, TemplateRef: templateRef, TemplateDigest: templateDigest, TemplateContent: "{{" + strconv.Quote(text) + "}}"}
	snapshot.Variables = map[string]string{"runtime.policy": "{}"}
	materialized, err := promptservice.Materialize(snapshot.TemplateContent, promptservice.FromSnapshot(snapshot))
	return materialized, snapshot, err
}
