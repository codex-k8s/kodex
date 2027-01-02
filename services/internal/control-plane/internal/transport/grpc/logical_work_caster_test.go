package grpc

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestLogicalWorkSessionTitleOrder keeps the owner's activity order and explicit
// ordinals independent when copying a logical work to the wire.
// TestLogicalWorkSessionTitleOrder сохраняет независимость порядка активности и явных
// номеров при переносе логической работы из проекции владельца в ответ.
func TestLogicalWorkSessionTitleOrder(t *testing.T) {
	work := entity.LogicalWork{Sessions: []entity.LogicalWorkSession{
		{SessionRef: "ses_recent", Title: "Проверка", TitleOrdinal: 2},
		{SessionRef: "ses_older", Title: "Проверка", TitleOrdinal: 1},
	}}
	cast := castLogicalWork(work)
	if len(cast.Sessions) != len(work.Sessions) {
		t.Fatal("incorrect session count")
	}
	for i, source := range work.Sessions {
		if cast.Sessions[i].SessionRef != source.SessionRef || cast.Sessions[i].GetTitleOrdinal() != source.TitleOrdinal {
			t.Fatal("session identity and title order diverged")
		}
	}
}
