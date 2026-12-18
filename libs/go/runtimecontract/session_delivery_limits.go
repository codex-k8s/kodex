package runtimecontract

// MaximumSessionDeliveryWireBytes bounds one private callback and broker frame including JSON
// escaping and base64 expansion of the separately bounded inbox text and binary files.
// MaximumSessionDeliveryWireBytes ограничивает закрытый пакет после экранирования JSON и base64.
const MaximumSessionDeliveryWireBytes = 12 << 20

// MaximumSessionDeliveryAttachments bounds the number of files on a single inbox delivery.
// MaximumSessionDeliveryAttachments ограничивает число файлов одной досылки в активную сессию.
const MaximumSessionDeliveryAttachments = 8

// MaximumSessionDeliveryAttachmentBytes reserves space for text and metadata inside the wire
// limit after base64 encoding all files in one delivery.
// MaximumSessionDeliveryAttachmentBytes оставляет место для текста и метаданных в пределах
// размера транспортного пакета после кодирования всех вложений одной досылки в base64.
const MaximumSessionDeliveryAttachmentBytes = MaximumNativeAttachmentBytes
