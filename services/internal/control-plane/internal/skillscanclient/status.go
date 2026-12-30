package skillscanclient

import (
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// Ready checks the loaded database on each admission without trusting update job success.
// Ready проверяет базу процесса при каждом допуске независимо от успеха обновления на диске.
func (client *Client) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err := client.version(ctx)
	return err
}

// Status adds bounded updater diagnostics for administrators. They never authorize a scan.
// Status дополняет срез для администратора сведениями об обновлении. Они не разрешают проверку.
func (client *Client) Status(ctx context.Context) value.ArtifactScannerStatus {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, status := client.inspect(ctx)
	readUpdate("/var/lib/clamav", &status)
	return status
}

// inspect keeps the raw reply private so scans can compare the engine before and after streaming.
// inspect оставляет исходный ответ внутри клиента для сравнения движка до и после передачи файла.
func (client *Client) inspect(ctx context.Context) (string, value.ArtifactScannerStatus) {
	raw, _ := client.readVersion(ctx)
	return raw, signatureStatus(raw, time.Now())
}

// signatureStatus uses the same inclusive freshness limits for admission, streaming and display.
// signatureStatus применяет единые включительные границы свежести к допуску, проверке и интерфейсу.
func signatureStatus(raw string, now time.Time) value.ArtifactScannerStatus {
	result := value.ArtifactScannerStatus{ScannerStatus: "UNAVAILABLE", UpdaterStatus: "UNKNOWN"}
	fields := strings.SplitN(raw, "/", 3)
	if len(fields) != 3 || !strings.HasPrefix(fields[0], "ClamAV ") || strings.TrimSpace(fields[0]) == "ClamAV" {
		return result
	}
	version, err := strconv.ParseUint(fields[1], 10, 32)
	if err != nil || version == 0 {
		return result
	}
	date, err := time.Parse("Mon Jan _2 15:04:05 2006", fields[2])
	if err != nil {
		return result
	}
	result.SignatureTime = date.UTC().Format(time.RFC3339)
	result.SignatureVersion = strconv.FormatUint(version, 10)
	switch age := now.Sub(date); {
	case age < -24*time.Hour:
		result.ScannerStatus = "FUTURE"
	case age > 7*24*time.Hour:
		result.ScannerStatus = "STALE"
	case age >= 6*24*time.Hour:
		result.ScannerStatus = "EXPIRING"
	default:
		result.ScannerStatus = "READY"
	}
	return result
}

// readUpdate accepts only the atomic five-field record. Missing or invalid data remains unknown.
// readUpdate принимает только атомарную запись из пяти полей. Без корректной записи статус неизвестен.
func readUpdate(directory string, status *value.ArtifactScannerStatus) {
	const name = ".kodex-update"
	root, err := os.OpenRoot(directory)
	if err != nil {
		return
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 160 {
		return
	}
	file, err := root.Open(name)
	if err != nil {
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 161))
	if err != nil || len(raw) > 160 {
		return
	}
	fields := strings.Split(strings.TrimSuffix(string(raw), "\n"), " ")
	if len(fields) != 5 {
		return
	}
	switch fields[0] {
	case "UPDATED", "CURRENT", "STALE", "CDN_BLOCKED", "FAILED":
	default:
		return
	}
	var dates [3]string
	for i, s := range fields[1:4] {
		seconds, err := strconv.ParseUint(s, 10, 38)
		if err != nil || seconds > 253402300799 || (i == 0 && seconds == 0) {
			return
		}
		if seconds > 0 {
			dates[i] = time.Unix(int64(seconds), 0).UTC().Format(time.RFC3339)
		}
	}
	version, err := strconv.ParseUint(fields[4], 10, 32)
	if err != nil {
		return
	}
	if version > 0 {
		status.DownloadedVersion = strconv.FormatUint(version, 10)
	}
	status.UpdaterStatus = fields[0]
	status.UpdateAttempt, status.UpdateSuccess, status.UpdateNext = dates[0], dates[1], dates[2]
}
