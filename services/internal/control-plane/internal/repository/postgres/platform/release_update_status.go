package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/securefile"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

const (
	// releaseProjectionSchema identifies the bounded view delivered by the installation monitor.
	// releaseProjectionSchema определяет ограниченную проекцию от проверяющей команды установки.
	releaseProjectionSchema = "kodex.release-update-projection/v1"
	// releaseProjectionMaxAge bounds the display lifetime independently of the monitor and kubelet.
	// releaseProjectionMaxAge ограничивает время показа независимо от проверяющей команды и kubelet.
	releaseProjectionMaxAge = 2 * time.Hour
	// releaseProjectionMaxBytes bounds reading the optional Kubernetes projection.
	// releaseProjectionMaxBytes ограничивает чтение необязательной проекции Kubernetes.
	releaseProjectionMaxBytes = 20 * 1024
	// releaseProjectionTimeFormat is the millisecond UTC encoding emitted by the monitor.
	// releaseProjectionTimeFormat задаёт формат UTC с миллисекундами от проверяющей команды.
	releaseProjectionTimeFormat = "2006-01-02T15:04:05.000Z"
)

// releaseProjectionVersionPattern describes the ordered base version shared by all numbered releases.
// releaseProjectionVersionPattern задаёт упорядочиваемую базовую версию для всех нумерованных выпусков.
const releaseProjectionVersionPattern = `v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`

// stableReleaseProjectionTag identifies the only tag form shown as a stable release.
// stableReleaseProjectionTag определяет единственный формат тега стабильного релиза.
var stableReleaseProjectionTag = regexp.MustCompile("^" + releaseProjectionVersionPattern + "$")

// automaticReleaseProjectionTag restricts automatic selection to stable and numbered release candidates.
// automaticReleaseProjectionTag ограничивает автоматический выбор стабильными тегами и нумерованными RC.
var automaticReleaseProjectionTag = regexp.MustCompile("^" + releaseProjectionVersionPattern + `(-rc\.[1-9][0-9]*)?$`)

// orderedReleaseProjectionTag also recognizes installed previews without enabling automatic selection.
// orderedReleaseProjectionTag учитывает установленные предварительные версии без включения их в автоматический выбор.
var orderedReleaseProjectionTag = regexp.MustCompile("^" + releaseProjectionVersionPattern + `(-(prealpha|beta|rc)\.[1-9][0-9]*)?$`)

// validReleaseProjectionTag accepts a bounded exact Git tag name, including hierarchical tags.
// validReleaseProjectionTag принимает ограниченное по длине точное имя Git-тега, включая составные имена.
func validReleaseProjectionTag(tag string) bool {
	if len(tag) == 0 || len(tag) > 1024 || !utf8.ValidString(tag) ||
		strings.Contains(tag, "..") || strings.Contains(tag, "@{") || strings.HasSuffix(tag, ".") ||
		strings.ContainsAny(tag, "~^:?*[\\") {
		return false
	}
	for _, character := range tag {
		if character <= ' ' || character == '\u007f' {
			return false
		}
	}
	for _, part := range strings.Split(tag, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// releaseProjection is the on-disk contract; request data cannot select or replace the file.
// releaseProjection описывает контракт файла, который нельзя выбрать или заменить из запроса.
type releaseProjection struct {
	Schema       string `json:"schema"`
	CheckedAt    string `json:"checkedAt"`
	Status       string `json:"status"`
	Channel      string `json:"channel"`
	CurrentTag   string `json:"currentTag"`
	CandidateTag string `json:"candidateTag"`
	SelectedTag  string `json:"selectedTag,omitempty"`
}

// ConfigureReleaseUpdateStatus selects the read-only projection before the repository starts serving requests.
// ConfigureReleaseUpdateStatus задаёт путь проекции только для чтения до начала обработки запросов.
func (repository *Repository) ConfigureReleaseUpdateStatus(path string) {
	repository.releaseUpdateStatusFile = path
}

// GetReleaseUpdateObservation resolves the owner scope and exposes the same protected report as the complete administration query.
// GetReleaseUpdateObservation разрешает область владельца и выдаёт ту же защищённую проекцию, что полное чтение администрирования.
func (repository *Repository) GetReleaseUpdateObservation(ctx context.Context, principal value.Principal) (platformrepo.ReleaseUpdateObservation, error) {
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return platformrepo.ReleaseUpdateObservation{}, err
	}
	return repository.authorizedReleaseUpdate(ctx, current)
}

// administrationAccess checks the organization grant outside any project fence and
// returns its deadline so readers can suppress a response after the grant expires.
// administrationAccess проверяет разрешение организации вне проектной области
// и возвращает срок для отмены выдачи после истечения разрешения.
func (repository *Repository) administrationAccess(ctx context.Context, current scope) (time.Time, error) {
	if current.authorityProjectID != "" {
		return time.Time{}, errs.ErrNotFound
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return time.Time{}, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	deadline, err := repository.requireAccessUntil(ctx, tx, current, "organization.manage", organizationTarget(current.organizationRef))
	if err != nil {
		return time.Time{}, err
	}
	if tx.Commit(ctx) != nil {
		return time.Time{}, errs.ErrUnavailable
	}
	return deadline, nil
}

// authorizedReleaseUpdate applies organization eligibility and rechecks the permission deadline after reading the configured file.
// authorizedReleaseUpdate проверяет полномочие организации и его срок после чтения настроенного файла.
func (repository *Repository) authorizedReleaseUpdate(ctx context.Context, current scope) (platformrepo.ReleaseUpdateObservation, error) {
	deadline, err := repository.administrationAccess(ctx, current)
	if err != nil {
		return platformrepo.ReleaseUpdateObservation{}, err
	}
	report := readReleaseUpdateStatus(repository.releaseUpdateStatusFile)
	if ctx.Err() != nil {
		return platformrepo.ReleaseUpdateObservation{}, errs.ErrUnavailable
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return platformrepo.ReleaseUpdateObservation{}, errs.ErrNotFound
	}
	return platformrepo.ReleaseUpdateObservation{Report: report, ValidUntil: deadline}, nil
}

// readReleaseUpdateStatus reads the current projection once and treats a missing optional mount as an initial check state.
// readReleaseUpdateStatus один раз читает текущую проекцию, а отсутствие необязательного файла показывает как ожидание первой проверки.
func readReleaseUpdateStatus(path string) platformrepo.ReleaseUpdate {
	if path == "" {
		return platformrepo.ReleaseUpdate{Status: "NOT_CHECKED"}
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return platformrepo.ReleaseUpdate{Status: "NOT_CHECKED"}
	}
	data, err := securefile.Read(path, releaseProjectionMaxBytes)
	if err != nil {
		return platformrepo.ReleaseUpdate{Status: "REPORT_UNAVAILABLE"}
	}
	return decodeReleaseUpdateStatus(data, time.Now())
}

// decodeReleaseUpdateStatus checks the complete projection before showing any tag.
// An expired or future check retains its time and channel but drops the version claims.
// decodeReleaseUpdateStatus проверяет всю проекцию до показа тега.
// Для устаревшей проверки и проверки из будущего сохраняет время и канал без сведений о версиях.
func decodeReleaseUpdateStatus(data []byte, now time.Time) platformrepo.ReleaseUpdate {
	var report releaseProjection
	if err := json.Unmarshal(data, &report); err != nil {
		return platformrepo.ReleaseUpdate{Status: "REPORT_UNAVAILABLE"}
	}
	canonical, marshalErr := json.Marshal(report)
	checkedAt, timeErr := time.Parse(releaseProjectionTimeFormat, report.CheckedAt)
	if marshalErr != nil || timeErr != nil || checkedAt.Year() < 1 || !bytes.Equal(data, canonical) ||
		report.Schema != releaseProjectionSchema || !validReleaseProjection(report) {
		return platformrepo.ReleaseUpdate{Status: "REPORT_UNAVAILABLE"}
	}
	result := platformrepo.ReleaseUpdate{
		Status: report.Status, Channel: report.Channel, CheckedAt: checkedAt,
	}
	age := now.Sub(checkedAt)
	if age < 0 || age > releaseProjectionMaxAge {
		result.Status = "STALE_CHECK"
		return result
	}
	result.CurrentTag = report.CurrentTag
	result.CandidateTag = report.CandidateTag
	return result
}

// validReleaseProjection restricts the channel, tag syntax and field combinations to reported outcomes.
// validReleaseProjection ограничивает канал, формат тегов и сочетания полей состояниями проверяющей команды.
func validReleaseProjection(report releaseProjection) bool {
	if (report.Channel != "stable" && report.Channel != "rc") ||
		(report.CurrentTag != "" && !validReleaseProjectionTag(report.CurrentTag)) ||
		(report.CandidateTag != "" && !validReleaseProjectionTag(report.CandidateTag)) ||
		(report.SelectedTag != "" && !validReleaseProjectionTag(report.SelectedTag)) {
		return false
	}
	if report.Channel == "stable" &&
		((report.CandidateTag != "" && !stableReleaseProjectionTag.MatchString(report.CandidateTag)) ||
			(report.SelectedTag != "" && !stableReleaseProjectionTag.MatchString(report.SelectedTag))) {
		return false
	}
	if report.CandidateTag != "" {
		if report.SelectedTag != "" && report.CandidateTag != report.SelectedTag {
			return false
		}
		if report.SelectedTag == "" && !automaticReleaseProjectionTag.MatchString(report.CandidateTag) {
			return false
		}
	}
	switch report.Status {
	case "CHECK_FAILED":
		return report.CandidateTag == ""
	case "NO_RELEASE_TAGS":
		return report.CandidateTag == "" && report.SelectedTag == ""
	case "NO_NEWER_RELEASE":
		return report.CurrentTag != "" && report.CandidateTag == "" &&
			(report.SelectedTag == "" || report.SelectedTag == report.CurrentTag)
	case "INSTALLED_VERSION_UNKNOWN":
		return !orderedReleaseProjectionTag.MatchString(report.CurrentTag) && report.CandidateTag != "" && report.SelectedTag == ""
	case "PROFILE_MISMATCH", "SCHEMA_CHANGE_REQUIRES_PLAN", "SAME_SCHEMA_CANDIDATE":
		return report.CandidateTag != "" && report.CurrentTag != report.CandidateTag &&
			(orderedReleaseProjectionTag.MatchString(report.CurrentTag) || report.SelectedTag == report.CandidateTag)
	default:
		return false
	}
}
