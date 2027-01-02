package value

import (
	"encoding/json"
	"regexp"
)

// AutomationPartLimit bounds a single binary response; file size is checked separately.
// AutomationPartLimit ограничивает один двоичный ответ. Размер файла проверяется отдельно.
const AutomationPartLimit = 512 << 10

// automationFileRef limits opaque path segments and rules out any query or directory separators.
// automationFileRef ограничивает непрозрачные сегменты пути и исключает параметры и разделители каталогов.
var automationFileRef = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")

// AutomationFileRequest carries untrusted receiver selectors. Resolution and authorization belong to the owner.
// AutomationFileRequest содержит недоверенные указатели получателя. Владелец определяет ресурс и проверяет доступ.
type AutomationFileRequest struct {
	Signature           AutomationSignature
	DeliveryID, FileRef string
	Offset              int64
	Limit               int32
}

// Valid bounds the range and prevents a signed delivery from addressing a different receiver.
// Valid ограничивает диапазон и исключает подстановку другой доставки в подписанный запрос.
func (v AutomationFileRequest) Valid() bool {
	return v.DeliveryID == v.Signature.DeliveryID && automationFileRef.MatchString(v.DeliveryID) && automationFileRef.MatchString(v.FileRef) &&
		len(v.Signature.Signature) == 32 && v.Signature.TimestampSeconds > 0 && v.Offset >= 0 && v.Limit > 0 && v.Limit <= AutomationPartLimit
}

// SignedTarget reconstructs the only accepted path and canonical request bytes after structural validation.
// SignedTarget восстанавливает единственный допустимый путь и канонические байты после проверки структуры.
func (v AutomationFileRequest) SignedTarget() (string, []byte) {
	raw, _ := json.Marshal(struct {
		Offset int64 `json:"offset"`
		Limit  int32 `json:"limit"`
	}{v.Offset, v.Limit})
	return "/api/v1/hooks/files/" + v.DeliveryID + "/" + v.FileRef, raw
}

// AutomationFilePart contains verified bytes plus metadata of their complete immutable source.
// AutomationFilePart содержит проверенные байты и метаданные их полного неизменяемого источника.
type AutomationFilePart struct {
	Content           []byte
	Size              int64
	SHA256, MediaType string
}
