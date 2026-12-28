package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// queryPrivateChatAllowed resolves chat ownership inside the same transaction as the permission check.
// queryPrivateChatAllowed проверяет принадлежность чата в одной транзакции с правами на ресурс.
//
//go:embed sql/private_chat_allowed.sql
var queryPrivateChatAllowed string

// requirePrivateChatAccess rejects a foreign personal dialog before role evaluation. Passing this check
// grants no permissions. The subject and resource IDs must come from the server's tenant snapshot.
// requirePrivateChatAccess скрывает чужой личный диалог до проверки ролей. Успех не выдаёт разрешений.
// Идентификаторы пользователя и ресурса поступают из серверного снимка организации.
func requirePrivateChatAccess(ctx context.Context, tx pgx.Tx, tenant, actor string, target resolvedAccessTarget) error {
	switch target.scope.ResourceKind {
	case "RUN", "SESSION", "ARTIFACT":
		if target.scope.Kind != "RESOURCE_INSTANCE" {
			return nil
		}
	default:
		return nil
	}
	if actor == "" || target.resourceID == "" {
		return errs.ErrNotFound
	}
	var allowed bool
	if err := tx.QueryRow(ctx, queryPrivateChatAllowed, tenant, actor, target.scope.ResourceKind, target.resourceID).Scan(&allowed); err != nil {
		return errs.ErrUnavailable
	}
	if !allowed {
		return errs.ErrNotFound
	}
	return nil
}

// queryPrivateFileOrigin excludes permissions obtained solely through a room attachment.
// queryPrivateFileOrigin исключает доступ, полученный только через вложение общей беседы.
//
//go:embed sql/private_file_origin.sql
var queryPrivateFileOrigin string

// originalFileAccess distinguishes an artifact's own audience from a room reader in the
// current transaction. Targets other than concrete files have no additional file restriction.
// originalFileAccess отличает исходную аудиторию файла от читателя беседы в текущей транзакции.
// Дополнительное ограничение применяется только к конкретному файлу.
func originalFileAccess(ctx context.Context, tx pgx.Tx, tenant, actor string, target resolvedAccessTarget) (bool, error) {
	if target.scope.ResourceKind != "ARTIFACT" || target.scope.Kind != "RESOURCE_INSTANCE" {
		return true, nil
	}
	if actor == "" || target.resourceID == "" {
		return false, errs.ErrNotFound
	}
	var original bool
	if err := tx.QueryRow(ctx, queryPrivateFileOrigin, tenant, actor, target.resourceID).Scan(&original); err != nil {
		return false, errs.ErrUnavailable
	}
	return original, nil
}

// roomFileRead limits access gained through a room to metadata and content reads.
// roomFileRead ограничивает полученный через беседу доступ чтением метаданных и содержимого.
func roomFileRead(permission string) bool {
	return permission == "artifact.view" || permission == "artifact.download"
}
