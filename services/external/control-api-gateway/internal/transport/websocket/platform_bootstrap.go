package websockettransport

import (
	"encoding/json"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// prepareBootstrapCatalogs reads only the fixed opening group of one socket's initial snapshot. Each catalog retains its owner checks. Read the common overview last, then verify the owner cursor before releasing anything. On a concurrent change, discard the group and use the ordinary independent reads exactly once. A nil page denotes a denied catalog.
// prepareBootstrapCatalogs собирает только начальную группу одного сокета. У каждого каталога остаются проверки владельца. Общий обзор читается последним, до выдачи сверяется курсор владельца. При одновременном изменении группа отбрасывается и один раз выполняются обычные независимые чтения. Страница nil означает отказ в доступе.
func (multiplexer *sessionMultiplexer) prepareBootstrapCatalogs() (map[string]map[string]any, error) {
	ctx := multiplexer.ctx
	// A queued wake may precede the owner's subscription readback. Establish a fresh
	// fence without consuming it or advancing the position advertised to the socket.
	// Сигнал мог поступить до сверки подписки. Получаем свежую позицию у владельца
	// без снятия сигнала из очереди и продвижения объявленной клиенту позиции.
	fence := multiplexer.platformCursor
	if len(multiplexer.platformSignals) != 0 {
		cursor, err := multiplexer.readPlatformCursor(ctx, fence)
		if err != nil {
			return nil, err
		}
		fence = cursor.GetCurrentSequence()
	}
	pages := make(map[string]map[string]any)
	var recipients []string
	hasPage := false
	for _, kind := range platformBootstrapKinds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		started := time.Now()
		page, err := multiplexer.server.projectPlatformCatalog(ctx, kind, multiplexer.projectRef, multiplexer.localize, platformSnapshotPageSize)
		if status.Code(err) == codes.PermissionDenied {
			page = nil
		} else if err != nil {
			observePlatformSnapshotReadFailure(ctx, started, runSnapshotParentBudget(ctx, started), kind, err, 1, platformSnapshotPageSize)
			return nil, err
		} else {
			// Limit retained data before adding the overview. The complete envelope is measured separately.
			// Ограничиваем объём удерживаемых данных до добавления обзора. Полный конверт измеряется отдельно.
			encoded, err := json.Marshal(page)
			if err != nil {
				return nil, errPlatformSnapshotInvalid
			}
			if len(encoded) > maximumFrameBytes {
				// Only the authorized, typed envelope can fail the frame size check.
				// Превышение размера кадра проверяем только на разрешённом типизированном конверте.
				return nil, nil
			}
			hasPage = true
			if needsPlatformOverview(kind, page) {
				recipients = append(recipients, kind)
			}
		}
		pages[kind] = page
		// Owner hid the selected project. Verify the cursor before sending only the permitted project list.
		// Владелец данных скрыл выбранный проект. Сверяем курсор и отправляем только доступный перечень проектов.
		if kind == "PROJECT" && multiplexer.projectRef != "" && page != nil && page["selectedProject"] == nil {
			break
		}
		if kind == "ARTIFACT" {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !hasPage {
		return pages, nil
	}
	if len(recipients) != 0 {
		started := time.Now()
		kind := recipients[0]
		overview, err := multiplexer.server.projectPlatformOverview(ctx, kind, multiplexer.projectRef, multiplexer.localize)
		if err != nil && status.Code(err) != codes.PermissionDenied {
			observePlatformSnapshotReadFailure(ctx, started, runSnapshotParentBudget(ctx, started), kind, err, 1, platformSnapshotPageSize)
			return nil, err
		}
		for _, recipient := range recipients {
			if err != nil {
				pages[recipient] = nil
			} else {
				pages[recipient]["overview"] = overview
			}
		}
	}
	cursor, err := multiplexer.readPlatformCursor(ctx, fence)
	if err != nil {
		return nil, err
	}
	if cursor.GetCurrentSequence() != fence {
		return nil, nil
	}
	return pages, nil
}
