package websockettransport

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	httptransport "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http"
	api "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// releaseUpdateReadTimeout bounds the protected check independently of other socket work.
	// releaseUpdateReadTimeout ограничивает проверку независимо от остальной работы сокета.
	releaseUpdateReadTimeout = 2 * time.Second
	// releaseUpdateReadInterval also limits a socket that replaces its active watch.
	// releaseUpdateReadInterval ограничивает и сокет, который заменяет своё наблюдение.
	releaseUpdateReadInterval = time.Second
)

// watchReleaseUpdateCommand selects one observation on the current authorized browser socket.
// watchReleaseUpdateCommand выбирает одно наблюдение в текущем авторизованном сокете браузера.
type watchReleaseUpdateCommand struct {
	generated.WatchReleaseUpdateEnvelope
}

// unwatchReleaseUpdateCommand ends only the matching observation in this socket.
// unwatchReleaseUpdateCommand завершает только совпадающее наблюдение в этом сокете.
type unwatchReleaseUpdateCommand struct {
	generated.UnwatchReleaseUpdateEnvelope
}

// isSessionCommand admits a validated start command to the socket owner loop.
// isSessionCommand передаёт проверенную команду начала в цикл владельца сокета.
func (watchReleaseUpdateCommand) isSessionCommand() {}

// isSessionCommand admits a validated stop command to the socket owner loop.
// isSessionCommand передаёт проверенную команду завершения в цикл владельца сокета.
func (unwatchReleaseUpdateCommand) isSessionCommand() {}

// releaseUpdateWatch keeps only the last successful wire enqueue for one exact request reference.
// releaseUpdateWatch хранит только последний поставленный в очередь кадр для точной ссылки запроса.
type releaseUpdateWatch struct {
	requestRef string
	last       generated.ReleaseUpdateWatchStatusEnvelope
}

// releaseUpdateReport uses the same protobuf JSON projection as HTTP and checks the closed socket shape.
// releaseUpdateReport использует ту же JSON-проекцию protobuf, что HTTP, и проверяет закрытую форму кадра.
func releaseUpdateReport(report *controlplanev1.ReleaseUpdateStatus) (*generated.ReleaseUpdateReport, bool) {
	if report == nil || !api.ReleaseUpdateStatusStatus(report.GetStatus()).Valid() {
		return nil, false
	}
	if channel := report.GetChannel(); channel != "" && !api.ReleaseUpdateStatusChannel(channel).Valid() {
		return nil, false
	}
	public, err := httptransport.ProtoMap(report)
	if err != nil {
		return nil, false
	}
	encoded, err := json.Marshal(public)
	if err != nil {
		return nil, false
	}
	value, err := decodeClosed[generated.ReleaseUpdateReport](encoded)
	return &value, err == nil
}

// readReleaseUpdateStatus projects exactly one authorized result or a safe outcome without report fields.
// readReleaseUpdateStatus проецирует один разрешённый результат либо безопасное состояние без полей отчёта.
func (multiplexer *sessionMultiplexer) readReleaseUpdateStatus(requestRef string) generated.ReleaseUpdateWatchStatusEnvelope {
	frame := generated.ReleaseUpdateWatchStatusEnvelope{
		Type: "RELEASE_UPDATE_WATCH_STATUS", RequestRef: requestRef, Outcome: generated.ReleaseUpdateWatchOutcomeUnavailable,
	}
	ctx, cancel := context.WithTimeout(multiplexer.ctx, releaseUpdateReadTimeout)
	defer cancel()
	response, err := multiplexer.server.query.GetAdministration(ctx, &controlplanev1.GetAdministrationRequest{ReleaseUpdateOnly: true})
	if err != nil {
		switch status.Code(err) {
		case codes.Unauthenticated, codes.PermissionDenied, codes.NotFound:
			frame.Outcome = generated.ReleaseUpdateWatchOutcomeForbidden
		}
		return frame
	}
	observation := response.GetReleaseUpdateObservation()
	if response.GetState() != nil {
		if observation == nil {
			frame.Outcome = generated.ReleaseUpdateWatchOutcomeUnsupported
		}
		return frame
	}
	report, ok := releaseUpdateReport(observation.GetReport())
	if !ok || ctx.Err() != nil {
		return frame
	}
	if expires := observation.GetValidUntil(); expires != nil {
		if expires.CheckValid() != nil || !time.Now().Before(expires.AsTime()) {
			frame.Outcome = generated.ReleaseUpdateWatchOutcomeForbidden
			return frame
		}
		expiry := expires.AsTime().UTC().Format(time.RFC3339Nano)
		frame.ValidUntil = &expiry
	}
	frame.Report, frame.Outcome = report, generated.ReleaseUpdateWatchOutcomeReady
	return frame
}

// releaseUpdateWriteBounds drops expired report fields before serialization and limits any valid write to its authorization deadline.
// releaseUpdateWriteBounds скрывает просроченные поля отчёта до сериализации и ограничивает запись сроком допуска.
func releaseUpdateWriteBounds(value generated.SessionStream, now time.Time) (generated.SessionStream, time.Time) {
	frame, ok := value.(generated.ReleaseUpdateWatchStatusEnvelope)
	if !ok || frame.ValidUntil == nil {
		return value, time.Time{}
	}
	deadline, err := time.Parse(time.RFC3339Nano, *frame.ValidUntil)
	if err != nil || !now.Before(deadline) {
		frame.Outcome, frame.Report, frame.ValidUntil = generated.ReleaseUpdateWatchOutcomeForbidden, nil, nil
		return frame, time.Time{}
	}
	return frame, deadline
}

// refreshReleaseUpdate publishes a changed protected view only to the requesting live connection.
// refreshReleaseUpdate выдаёт изменившееся защищённое представление только запрашивающему живому соединению.
func (multiplexer *sessionMultiplexer) refreshReleaseUpdate(now time.Time) bool {
	watch := multiplexer.releaseUpdate
	if watch == nil || now.Before(multiplexer.lastReleaseUpdateRead.Add(releaseUpdateReadInterval)) {
		return true
	}
	multiplexer.lastReleaseUpdateRead = now
	frame := multiplexer.readReleaseUpdateStatus(watch.requestRef)
	if multiplexer.ctx.Err() != nil {
		return false
	}
	if reflect.DeepEqual(watch.last, frame) {
		return true
	}
	if !multiplexer.send(frame) {
		return false
	}
	watch.last = frame
	return true
}
