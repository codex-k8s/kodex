package objectstorage

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaximumRangeBytes limits one immutable slice to an existing stream frame budget.
// MaximumRangeBytes ограничивает immutable slice существующим stream frame budget.
const MaximumRangeBytes int64 = 32768

// RangeRead pins the complete owner-authorized object and the separate exact slice digest.
// It never supplies artifact visibility or native execution authority; the owner must establish both.
// RangeRead закрепляет полный owner-authorized object и отдельный exact slice digest.
// Artifact visibility либо native execution authority не выдаёт; owner проверяет их отдельно.
type RangeRead struct {
	Object         Receipt
	Offset, Length int64
	Digest         string
}

// Validate rejects ambiguous, overflowing or unversioned ranges before storage IO.
// Only one positive closed range is accepted; an empty EOF is an owner ledger fact, not a GET.
// Validate отклоняет ambiguous, overflowing либо unversioned ranges до storage IO.
// Принимается один positive closed range; empty EOF принадлежит owner ledger, не GET.
func (input RangeRead) Validate() error {
	return input.validateBound(MaximumRangeBytes)
}

// MaximumPartBytes bounds one independently verified binary transfer.
// MaximumPartBytes ограничивает один независимо проверяемый двоичный фрагмент.
const MaximumPartBytes int64 = 512 << 10

// ValidatePart keeps all object and digest requirements and uses the separate binary transfer limit.
// ValidatePart сохраняет требования к объекту и дайджесту с отдельным лимитом двоичного фрагмента.
func (input RangeRead) ValidatePart() error {
	return input.validateBound(MaximumPartBytes)
}

// validateBound rejects invalid immutable pins and overflow before any request allocation.
// validateBound отклоняет неверные привязки и переполнение до выделения памяти под запрос.
func (input RangeRead) validateBound(maximum int64) error {
	if !ValidKey(input.Object.Key) || !ValidDigest(input.Object.Digest) || !ValidDigest(input.Digest) ||
		input.Object.SizeBytes < 1 || input.Offset < 0 || input.Length < 1 || input.Length > maximum ||
		input.Length > input.Object.SizeBytes || input.Offset > input.Object.SizeBytes-input.Length ||
		input.Object.VersionID == "" || input.Object.VersionID == "null" || len(input.Object.VersionID) > 1024 || !utf8.ValidString(input.Object.VersionID) ||
		input.Object.ETag == "" || len(input.Object.ETag) > 1024 || !utf8.ValidString(input.Object.ETag) ||
		strings.ContainsAny(input.Object.ETag, "\"\\") {
		return ErrInvalid
	}
	for _, value := range []string{input.Object.VersionID, input.Object.ETag} {
		for _, char := range value {
			if unicode.IsControl(char) || unicode.IsSpace(char) {
				return ErrInvalid
			}
		}
	}
	return nil
}

// RangeReader is an optional capability of the existing versioned store, not a new transport.
// It returns at most32KiB owned bytes only after exact source metadata and slice hash validation;
// implementations close and join their response body before returning, including error paths.
// RangeReader — optional capability существующего versioned store, не новый transport.
// Возвращает до32KiB owned bytes после сверки exact source metadata и slice hash;
// implementation закрывает response body до возврата, включая error paths.
type RangeReader interface {
	// ReadRange returns owned verified slice bytes, never a transferable object locator or grant.
	// ReadRange возвращает owned verified slice bytes, не transferable object locator либо grant.
	ReadRange(context.Context, RangeRead) ([]byte, error)
}

// PartReader supports independent checksums on pinned binary transfers without changing RangeReader limits.
// PartReader поддерживает отдельные контрольные суммы двоичных фрагментов без изменения ограничений RangeReader.
type PartReader interface {
	// ReadVerifiedPart checks a single immutable slice and returns no bytes when its digest or version differs.
	// ReadVerifiedPart сверяет один неизменяемый фрагмент и не возвращает байты при расхождении дайджеста или версии.
	ReadVerifiedPart(context.Context, RangeRead) ([]byte, error)
}
