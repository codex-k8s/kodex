package runtimecontract

// MaximumSessionDeliveryWireBytes bounds an escaped message and metadata in private callbacks.
// MaximumSessionDeliveryWireBytes ограничивает текст с экранированием и метаданные в закрытом канале.
const MaximumSessionDeliveryWireBytes = 1 << 20

// MaximumSessionDeliveryAttachments bounds the number of files on a single inbox delivery.
// MaximumSessionDeliveryAttachments ограничивает число файлов одной досылки в активную сессию.
const MaximumSessionDeliveryAttachments = 8

// MaximumSessionDeliveryAttachmentBytes applies the initial workspace budget to streamed follow-ups.
// MaximumSessionDeliveryAttachmentBytes задаёт общий предел набора для потоковой досылки как в первом задании.
const MaximumSessionDeliveryAttachmentBytes = MaximumInputArtifactBytes
