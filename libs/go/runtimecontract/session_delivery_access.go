package runtimecontract

import "regexp"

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
