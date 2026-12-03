package platform

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

const (
	// brandingLogoBytes bounds the encoded input and stored PNG before either crosses the read boundary.
	// brandingLogoBytes ограничивает размер файла на входе и сохранённого PNG перед его выдачей.
	brandingLogoBytes = 256 << 10
	// brandingLogoDimension bounds decoded memory and prevents storing images beyond sidebar resolution needs.
	// brandingLogoDimension ограничивает память декодирования и разрешение логотипа для шапки.
	brandingLogoDimension = 256
	// brandingNameRunes is the maximum display name length in Unicode code points.
	// brandingNameRunes задаёт максимальную длину названия в кодовых точках Unicode.
	brandingNameRunes = 80
)

// queryBrandingGet reads only formatting fields for the server-resolved organization.
// queryBrandingGet читает только поля оформления организации, выбранной сервером.
//
//go:embed sql/branding_get.sql
var queryBrandingGet string

// queryBrandingUpdate publishes replacement fields only at the expected version.
// queryBrandingUpdate публикует новые значения только при совпадении ожидаемой версии.
//
//go:embed sql/branding_update.sql
var queryBrandingUpdate string

// GetBranding reads current branding for an active organization member and derives the edit hint from effective access.
// GetBranding читает оформление для активного участника организации и проверяет действующие права для подсказки редактирования.
func (repository *Repository) GetBranding(ctx context.Context, principal value.Principal) (entity.Branding, error) {
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return entity.Branding{}, err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return entity.Branding{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var branding entity.Branding
	if err := tx.QueryRow(ctx, queryBrandingGet, current.organizationID).Scan(&branding.DisplayName, &branding.LogoPNG, &branding.Version); err != nil {
		return entity.Branding{}, errs.ErrUnavailable
	}
	if current.authorityProjectID == "" {
		err := repository.requireAccess(ctx, tx, current, "organization.manage", organizationTarget(current.organizationRef))
		if err != nil && !errors.Is(err, errs.ErrNotFound) {
			return entity.Branding{}, err
		}
		branding.CanEdit = err == nil
	}
	return branding, nil
}

// updateBranding validates and replaces presentation fields at the exact version. Execute commits the audit and receipt with the returned version.
// updateBranding проверяет и заменяет оформление в указанной версии. Execute фиксирует аудит и квитанцию вместе с возвращаемой версией.
func (repository *Repository) updateBranding(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.BrandingInput)
	if !ok || input.Mutation.ExpectedVersion == nil {
		return commandOutcome{}, errs.ErrInvalid
	}
	name := strings.TrimSpace(payload.DisplayName)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > brandingNameRunes || strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) {
		return commandOutcome{}, errs.ErrInvalid
	}
	logo, err := normalizeBrandingLogo(payload.LogoImage)
	if err != nil {
		return commandOutcome{}, err
	}
	var version int64
	err = tx.QueryRow(ctx, queryBrandingUpdate, current.organizationID, name, logo, *input.Mutation.ExpectedVersion).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	return commandOutcome{
		result:       command.Result{BrandingVersion: version},
		resourceKind: "ORGANIZATION", resourceRef: current.organizationRef,
		summary: "Installation branding updated",
	}, nil
}

// normalizeBrandingLogo accepts bounded PNG and JPEG, then re-encodes pixels as PNG without original metadata or trailing input.
// normalizeBrandingLogo принимает ограниченные PNG и JPEG и кодирует пиксели в новый PNG без исходных метаданных или дописанных данных.
func normalizeBrandingLogo(raw []byte) ([]byte, error) {
	if len(raw) == 0 {
		return []byte{}, nil
	}
	if len(raw) > brandingLogoBytes {
		return nil, errs.ErrInvalid
	}
	header, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") ||
		header.Width < 1 || header.Width > brandingLogoDimension || header.Height < 1 || header.Height > brandingLogoDimension {
		return nil, errs.ErrInvalid
	}
	pixels, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errs.ErrInvalid
	}
	// Сохраняем 8 бит на канал и ограничиваем размер результата независимо от формата файла.
	canonical := image.NewNRGBA(pixels.Bounds())
	draw.Draw(canonical, canonical.Bounds(), pixels, pixels.Bounds().Min, draw.Src)
	var result bytes.Buffer
	if err := png.Encode(&result, canonical); err != nil || result.Len() > brandingLogoBytes {
		return nil, errs.ErrInvalid
	}
	return result.Bytes(), nil
}
