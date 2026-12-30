package sshcompose

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ApplicationChunkSize limits each SSH data frame so a renewal can interrupt the transfer.
// ApplicationChunkSize ограничивает размер кадра SSH, позволяя продлить аренду во время передачи.
const ApplicationChunkSize = 48 << 10

// applicationTransfer keeps private bytes in owner-only files until independent content verification.
// applicationTransfer сохраняет закрытые байты в файлах владельца до независимой проверки содержимого.
type applicationTransfer struct {
	wire      *os.File
	ready     chan struct{}
	offset    int64
	ended     bool
	directory string
}

// beginApplicationTransfer checks the small-host disk budget before accepting any image bytes.
// beginApplicationTransfer проверяет запас диска на малом сервере до приёма данных образа.
func beginApplicationTransfer(root string) (*applicationTransfer, error) {
	var stat syscall.Statfs_t
	if syscall.Statfs(root, &stat) != nil || stat.Bsize <= 0 || stat.Bavail < uint64(512<<20)/uint64(stat.Bsize) {
		return nil, ErrorInvalid
	}
	directory, err := os.MkdirTemp(root, ".application-")
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(directory, "stream"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		_ = os.Remove(directory)
		return nil, err
	}
	return &applicationTransfer{directory: directory, wire: f, ready: make(chan struct{})}, nil
}

// close removes only this attempt's staging files after both control reader and loader have joined.
// close удаляет временные файлы попытки только после завершения чтения и загрузки.
func (a *applicationTransfer) close() {
	_ = a.wire.Close()
	_ = os.RemoveAll(a.directory)
}

// appendChunk requires contiguous offsets and exactly one explicit end frame before decoding.
// appendChunk требует последовательных смещений и ровно одного конечного кадра до разбора.
func (a *applicationTransfer) appendChunk(chunk ApplicationChunk) error {
	if a == nil || a.ended || chunk.Offset != a.offset || chunk.End != (len(chunk.Data) == 0) || len(chunk.Data) > ApplicationChunkSize || a.offset+int64(len(chunk.Data)) > MaximumApplicationBytes {
		return ErrorInvalid
	}
	if chunk.End {
		if a.offset == 0 {
			return ErrorInvalid
		}
		a.ended = true
		close(a.ready)
		return nil
	}
	n, err := a.wire.Write(chunk.Data)
	a.offset += int64(n)
	return err
}

// prepare verifies all descriptors and creates a single local import archive with no registry URLs.
// prepare проверяет дескрипторы и создаёт один локальный архив для импорта без адресов реестра.
func (a *applicationTransfer) prepare(ctx context.Context, app ApplicationDeployment) (applicationImagePins, error) {
	select {
	case <-a.ready:
	case <-ctx.Done():
		return applicationImagePins{}, ErrorInvalid
	}
	out, err := os.OpenFile(filepath.Join(a.directory, "image.tar"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return applicationImagePins{}, err
	}
	digest, err := prepareApplicationArchive(ctx, app, io.NewSectionReader(a.wire, 0, a.offset), a.directory, out)
	if out.Close() != nil || err != nil {
		return applicationImagePins{}, ErrorInvalid
	}
	return digest, nil
}

// applicationLoader verifies the immutable image ID immediately after rootless import.
// applicationLoader проверяет неизменяемый идентификатор образа сразу после импорта без root.
type applicationLoader interface {
	LoadApplication(context.Context, string, string, applicationImagePins) error
}

// LoadApplication uses only the local archive and confirms the imported tag by its exact OCI identity.
// LoadApplication использует только локальный архив и сверяет загруженную метку по точной привязке OCI.
func (d DockerRunner) LoadApplication(ctx context.Context, path, image string, pins applicationImagePins) error {
	if d.Run(ctx, []string{"docker", "image", "load", "--input", path}) != nil {
		return ErrorInvalid
	}
	raw, err := readDocker(ctx, 256, "image", "inspect", "--format", "{{.Id}}", image)
	if err != nil || !pins.matches(strings.TrimSpace(string(raw))) {
		return ErrorInvalid
	}
	return nil
}
