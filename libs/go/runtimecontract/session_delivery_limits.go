package runtimecontract

// MaximumSessionDeliveryWireBytes bounds one private callback and broker frame including JSON
// escaping and base64 expansion of the separately bounded inbox text and UTF-8 files.
// MaximumSessionDeliveryWireBytes ограничивает закрытый пакет после экранирования JSON и base64.
const MaximumSessionDeliveryWireBytes = 512 << 10
