package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/s3store"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
	"github.com/codex-k8s/kodex/services/jobs/session-archive/internal/archive"
	"github.com/codex-k8s/kodex/services/jobs/session-archive/internal/model"
)

const (
	// snapshotStorageWait leaves time for streaming in even the shortest configured job.
	// snapshotStorageWait оставляет время на передачу снимка даже при минимальном бюджете задачи.
	snapshotStorageWait = 30 * time.Second
	// snapshotStorageProbeBudget bounds one read-only probe, including SDK retries.
	// snapshotStorageProbeBudget ограничивает одну проверку чтения вместе с повторами SDK.
	snapshotStorageProbeBudget = 4 * time.Second
	// snapshotStorageProbeDelay spaces sequential probes of the same bucket.
	// snapshotStorageProbeDelay задаёт паузу между последовательными проверками одного бакета.
	snapshotStorageProbeDelay = 2 * time.Second
)

// config holds the task/workspace mounts, protected storage credentials and bounded worker execution settings.
// RU: config хранит пути задания и workspace, защищённые реквизиты хранилища и ограниченные настройки выполнения worker.
type config struct {
	Environment        string        `env:"DEPLOYMENT_ENVIRONMENT"`
	TaskFile           string        `env:"SESSION_ARCHIVE_TASK_FILE"`
	Workspace          string        `env:"SESSION_ARCHIVE_WORKSPACE"`
	ResultFile         string        `env:"SESSION_ARCHIVE_RESULT_FILE"`
	Endpoint           string        `env:"SESSION_ARCHIVE_OBJECT_STORAGE_ENDPOINT"`
	Region             string        `env:"SESSION_ARCHIVE_OBJECT_STORAGE_REGION"`
	Bucket             string        `env:"SESSION_ARCHIVE_OBJECT_STORAGE_BUCKET"`
	AccessKeyFile      string        `env:"SESSION_ARCHIVE_OBJECT_STORAGE_ACCESS_KEY_FILE"`
	SecretKeyFile      string        `env:"SESSION_ARCHIVE_OBJECT_STORAGE_SECRET_KEY_FILE"`
	UsePathStyle       bool          `env:"SESSION_ARCHIVE_OBJECT_STORAGE_USE_PATH_STYLE"`
	AllowInsecureLocal bool          `env:"SESSION_ARCHIVE_OBJECT_STORAGE_ALLOW_INSECURE_LOCAL"`
	Timeout            time.Duration `env:"SESSION_ARCHIVE_WORKER_TIMEOUT"`
}

// Run validates one mounted task, opens object storage and writes a bounded result for its supported archive action.
// RU: Run проверяет смонтированное задание, открывает объектное хранилище и пишет ограниченный результат поддерживаемого действия архива.
func Run(lifecycle context.Context) error {
	configuration := config{TaskFile: "/var/run/config/kodex/session-archive/task.json", Workspace: "/workspace",
		ResultFile: "/dev/termination-log", Region: "us-east-1", Bucket: "kodex-session-archives", UsePathStyle: true,
		AccessKeyFile: "/var/run/secrets/kodex/session-archive/object-storage/access-key",
		SecretKeyFile: "/var/run/secrets/kodex/session-archive/object-storage/secret-key", Timeout: 8 * time.Minute}
	if env.ParseWithOptions(&configuration, env.Options{}) != nil || validateConfig(configuration) != nil {
		return errors.New("session archive worker configuration is invalid")
	}
	task, err := model.DecodeFile(configuration.TaskFile)
	if err != nil {
		return writeFailure(configuration.ResultFile, "SESSION_ARCHIVE_SOURCE_INVALID", err)
	}
	if task.Workspace != nil && (task.Kind != "SNAPSHOT" && task.Kind != "RESTORE" || task.Kind == "RESTORE" && task.Workspace.PVCUID == "") {
		return writeFailure(configuration.ResultFile, "SESSION_ARCHIVE_SOURCE_INVALID", errors.New("session workspace task consumer is unavailable"))
	}
	accessKey, err := readSecret(configuration.AccessKeyFile)
	if err != nil {
		return writeFailure(configuration.ResultFile, "SESSION_ARCHIVE_OBJECT_WRITE_FAILED", err)
	}
	secretKey, err := readSecret(configuration.SecretKeyFile)
	if err != nil {
		return writeFailure(configuration.ResultFile, "SESSION_ARCHIVE_OBJECT_WRITE_FAILED", err)
	}
	ctx, cancel := context.WithTimeout(lifecycle, configuration.Timeout)
	defer cancel()
	store, err := s3store.New(ctx, s3store.Config{Endpoint: configuration.Endpoint, Region: configuration.Region,
		Bucket: configuration.Bucket, AccessKeyID: accessKey, SecretKey: secretKey, UsePathStyle: configuration.UsePathStyle})
	if err != nil || checkArchiveStorage(ctx, store.Check, task) != nil {
		return writeFailure(configuration.ResultFile, "SESSION_ARCHIVE_OBJECT_WRITE_FAILED", errors.New("object storage is unavailable"))
	}
	var result model.Result
	switch task.Kind {
	case "SNAPSHOT":
		if task.Workspace != nil {
			result, err = archive.SnapshotWorkspace(ctx, store, task)
		} else {
			result, err = archive.Snapshot(ctx, store, configuration.Workspace, task)
		}
	case "RESTORE":
		if task.Workspace != nil {
			result, err = archive.RestoreWorkspace(ctx, store, task)
		} else {
			result, err = archive.Restore(ctx, store, configuration.Workspace, task)
		}
	case "DELETE_OBJECT":
		result, err = archive.Delete(ctx, store, task)
	default:
		err = errors.New("worker task kind is unsupported")
	}
	if err != nil {
		code := "SESSION_ARCHIVE_WORKER_FAILED"
		if task.Kind == "RESTORE" {
			code = "SESSION_ARCHIVE_RESTORE_INVALID"
		}
		if task.Kind == "DELETE_OBJECT" {
			code = "SESSION_ARCHIVE_OBJECT_DELETE_FAILED"
		}
		return writeFailure(configuration.ResultFile, code, err)
	}
	return writeResult(configuration.ResultFile, result)
}

// checkArchiveStorage waits for the read-only bucket probe before using initial snapshot write authority.
// Later attempts keep reconciliation-only semantics and the original single probe.
// checkArchiveStorage ждёт успешной проверки бакета перед использованием первого допуска к записи снимка.
// Поздние попытки сохраняют право только на сверку и выполняют прежнюю одиночную проверку.
func checkArchiveStorage(ctx context.Context, check func(context.Context) error, task model.Task) error {
	if task.Kind != "SNAPSHOT" || task.Workspace == nil || task.Workspace.ReconcileOnly {
		return check(ctx)
	}
	wait, cancel := context.WithTimeout(ctx, snapshotStorageWait)
	defer cancel()
	failed := serviceruntime.WaitStartupProbe(wait, check, func(err error) bool {
		return errors.Is(err, objectstorage.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded)
	}, snapshotStorageProbeBudget, snapshotStorageProbeDelay)
	if failed == nil {
		return nil
	}
	return errors.Join(failed.Cause, failed.Budget)
}

// validateConfig checks canonical absolute paths, deployment environment, storage boundary and execution timeout.
// RU: validateConfig проверяет канонические абсолютные пути, среду развёртывания, границу хранилища и timeout выполнения.
func validateConfig(value config) error {
	for _, path := range []string{value.TaskFile, value.Workspace, value.ResultFile, value.AccessKeyFile, value.SecretKeyFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("worker path is invalid")
		}
	}
	if value.Environment != "local" && value.Environment != "staging" && value.Environment != "production" {
		return errors.New("worker environment is invalid")
	}
	if value.Endpoint == "" || value.Region == "" || value.Bucket == "" || value.Timeout < time.Minute || value.Timeout > 15*time.Minute ||
		!validObjectStorageBoundary(value) {
		return errors.New("worker lifecycle is invalid")
	}
	return nil
}

// validObjectStorageBoundary permits HTTPS or the explicitly opted-in exact staging SeaweedFS endpoint.
// RU: validObjectStorageBoundary допускает HTTPS либо явно включённый точный staging-адрес SeaweedFS.
func validObjectStorageBoundary(value config) bool {
	return objectstorage.ValidEndpoint(value.Endpoint, objectstorage.EndpointPolicy{
		UsePathStyle:      value.UsePathStyle,
		AllowPlaintext:    value.AllowInsecureLocal && value.Environment == "staging",
		PlaintextHostname: "seaweedfs-s3.kodex-system.svc.cluster.local", PlaintextPort: "8333",
	})
}

// readSecret trims size-checked credential bytes, clears the conversion buffer and rejects empty or multiline values.
// RU: readSecret обрезает реквизит после проверки размера байтов, очищает буфер преобразования и отклоняет пустые либо многострочные значения.
func readSecret(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || len(raw) > 16<<10 {
		return "", errors.New("read object storage credential")
	}
	value := strings.TrimSpace(string(raw))
	for index := range raw {
		raw[index] = 0
	}
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return "", errors.New("object storage credential is invalid")
	}
	return value, nil
}

// writeFailure writes a closed result/stage while returning the original failure joined with any result-write error.
// RU: writeFailure записывает закрытые результат и этап, возвращая исходный отказ вместе с возможной ошибкой записи результата.
func writeFailure(path, code string, cause error) error {
	writeErr := writeResult(path, model.Result{Success: false, SafeErrorCode: code, FailureStage: archive.ClassifyFailureStage(cause)})
	return errors.Join(fmt.Errorf("session archive worker failed: %w", cause), writeErr)
}

// writeResult serializes at most four KiB of worker outcome JSON into the configured termination file.
// RU: writeResult сериализует не более четырёх КиБ JSON-результата worker в настроенный файл завершения.
func writeResult(path string, result model.Result) error {
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > 4<<10 {
		return errors.New("encode session archive worker result")
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return errors.New("write session archive worker result")
	}
	return nil
}
