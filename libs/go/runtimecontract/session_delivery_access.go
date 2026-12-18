package runtimecontract

import (
	"regexp"
	"strings"
	"unicode"
)

// SessionDeliveryAccessRequest carries only native IDs resolved from a bound model request.
// SessionDeliveryAccessRequest передаёт только native ID из привязанного запроса модели.
type SessionDeliveryAccessRequest struct {
	Purpose   string   `json:"purpose"`
	NativeIDs []string `json:"native_ids"`
}

// sessionDeliveryNativeID matches the stable hash-based ID produced by the work-message owner.
// sessionDeliveryNativeID проверяет формат устойчивого ID, создаваемого владельцем сообщения.
var sessionDeliveryNativeID = regexp.MustCompile(`^msg_[a-f0-9]{64}$`)

// ValidSessionDeliveryNativeID validates the stable work-message ID shape before owner lookup.
// ValidSessionDeliveryNativeID проверяет формат устойчивого ID до запроса к владельцу.
func ValidSessionDeliveryNativeID(value string) bool {
	return sessionDeliveryNativeID.MatchString(value)
}

// Valid bounds and deduplicates one authorization request before any RPC or object access.
// Valid проверяет предел и отсутствие дублей до RPC или доступа к файлу.
func (request SessionDeliveryAccessRequest) Valid() bool {
	if (request.Purpose != "MODEL" && request.Purpose != "RESUME") || len(request.NativeIDs) < 1 || len(request.NativeIDs) > 64 {
		return false
	}
	seen := make(map[string]struct{}, len(request.NativeIDs))
	for _, id := range request.NativeIDs {
		if !ValidSessionDeliveryNativeID(id) {
			return false
		}
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

// Valid verifies the format of a private grant before resolving it against the current owner state.
// Valid проверяет формат закрытого разрешения до сверки с текущим состоянием владельца.
func (binding SessionDeliveryArtifactBinding) Valid() bool {
	return deliveryReference(binding.DeliveryRef, "dlv_") && deliveryReference(binding.ClaimToken, "dlc_") &&
		ValidSessionDeliveryNativeID(binding.NativeID) && binding.Attachment.Valid()
}

// Valid accepts one canonical document descriptor, leaving grant and aggregate checks to the caller.
// Valid принимает каноническое описание документа. Права и общий объём проверяет вызывающая сторона.
func (file SessionDeliveryAttachment) Valid() bool {
	media, ok := NormalizeDocumentMediaType(file.Name, file.MediaType)
	return ok && media == file.MediaType && !strings.ContainsFunc(file.Name, unicode.IsControl) &&
		deliveryReference(file.Ref, "art_") && file.Revision > 0 && sha256Pattern.MatchString(file.SHA256) &&
		file.SizeBytes > 0 && file.SizeBytes <= MaximumSessionDeliveryAttachmentBytes
}

// deliveryReference checks the owner's fixed 18-byte identifiers encoded without padding.
// deliveryReference проверяет выпущенный владельцем 18-байтный идентификатор без заполнения.
func deliveryReference(value, prefix string) bool {
	return len(value) == len(prefix)+24 && strings.HasPrefix(value, prefix) && opaqueReferencePattern.MatchString(value)
}
