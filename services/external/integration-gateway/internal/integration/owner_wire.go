package integration

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// OwnerWireKnown rejects unknown protobuf fields recursively for owner messages, including nested pins, timestamps and Struct values; it does not validate authority or semantic state.
// OwnerWireKnown рекурсивно отклоняет неизвестные поля protobuf в сообщениях владельца, включая вложенные версии, даты и значения Struct. Полномочия и смысл данных проверяет вызывающая сторона.
func OwnerWireKnown(message proto.Message) bool {
	if message == nil || !message.ProtoReflect().IsValid() {
		return false
	}
	return ownerMessageKnown(message.ProtoReflect())
}

// ownerMessageKnown walks only populated message fields; bounded owner transport sizes constrain the input and no application fields are silently normalized.
// ownerMessageKnown обходит только заполненные поля сообщений без изменения значений. Размер ограничен транспортом владельца.
func ownerMessageKnown(message protoreflect.Message) bool {
	if len(message.GetUnknown()) != 0 {
		return false
	}
	valid := true
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		switch {
		case field.IsMap():
			if field.MapValue().Kind() == protoreflect.MessageKind {
				value.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool {
					valid = ownerMessageKnown(v.Message())
					return valid
				})
			}
		case field.IsList():
			if field.Kind() == protoreflect.MessageKind {
				for i := 0; i < value.List().Len(); i++ {
					if !ownerMessageKnown(value.List().Get(i).Message()) {
						valid = false
						break
					}
				}
			}
		case field.Kind() == protoreflect.MessageKind:
			valid = ownerMessageKnown(value.Message())
		}
		return valid
	})
	return valid
}
