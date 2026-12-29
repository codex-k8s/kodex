package opencode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
)

const (
	// v2StateSchema identifies the quiesced SQLite snapshot independently of native transcript export.
	// v2StateSchema обозначает снимок остановленной SQLite независимо от экспорта истории.
	v2StateSchema = "kodex.opencode-state.v2"

	// v2DatabasePath fixes the SQLite filename supplied through the pinned OPENCODE_DB contract.
	// v2DatabasePath закрепляет имя SQLite в контракте OPENCODE_DB.
	v2DatabasePath = "opencode.db"

	// v2MaximumDatabaseBytes leaves space for the JSON envelope and base64 expansion.
	// v2MaximumDatabaseBytes оставляет запас под base64 и поля JSON.
	v2MaximumDatabaseBytes = (MaximumCheckpointBytes - 4096) * 3 / 4
)

// v2State binds one SQLite database to one exact native session and engine pin. Kodex treats the
// database as opaque upstream state, including inbox rows and media. It never uses SQL to patch it.
// v2State связывает базу с точной сессией и версией. Kodex не изменяет внутреннюю схему SQLite.
type v2State struct {
	Schema    string `json:"schema"`
	SessionID string `json:"session_id"`
	Version   string `json:"version"`
	Database  []byte `json:"database"`
}

// WriteV2StateCheckpoint waits for local settlement, checks the exact session then joins the process
// before reading SQLite. A live or non-checkpointed journal never becomes a restorable snapshot.
// WriteV2StateCheckpoint сверяет сессию и ждёт завершения процесса до чтения SQLite. Активный журнал не сохраняется.
func (server *Server) WriteV2StateCheckpoint(ctx context.Context, sessionID, destination string, credentials ...string) (Checkpoint, error) {
	if server.joined || !nativeSessionPattern.MatchString(sessionID) || !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return Checkpoint{}, ErrCheckpoint
	}
	if err := server.Client.WaitIdle(ctx, sessionID); err != nil {
		return Checkpoint{}, err
	}
	var info struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := server.Client.call(ctx, http.MethodGet, "/api/session/"+sessionID, nil, &info); err != nil || info.Data.ID != sessionID {
		return Checkpoint{}, ErrCheckpoint
	}
	if err := server.Stop(); err != nil {
		return Checkpoint{}, err
	}
	if ctx.Err() != nil {
		return Checkpoint{}, ctx.Err()
	}
	database, err := readStoppedV2Database(server.dataRoot)
	if err != nil {
		return Checkpoint{}, err
	}
	defer clear(database)
	for _, value := range append(append([]string(nil), credentials...), server.Client.password) {
		if value != "" && bytes.Contains(database, []byte(value)) {
			return Checkpoint{}, ErrCheckpoint
		}
	}
	raw, err := json.Marshal(v2State{Schema: v2StateSchema, SessionID: sessionID, Version: NativeV2Version, Database: database})
	if err != nil || len(raw) > MaximumCheckpointBytes {
		return Checkpoint{}, ErrCheckpoint
	}
	defer clear(raw)
	if err := writeSyncedPrivateFile(destination, raw); err != nil {
		return Checkpoint{}, err
	}
	digest := sha256.Sum256(raw)
	return Checkpoint{SessionID: sessionID, SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(raw))}, nil
}

// readStoppedV2Database accepts only a complete private regular file and refuses remaining WAL bytes.
// readStoppedV2Database принимает только полный приватный обычный файл и отклоняет ненулевой WAL.
func readStoppedV2Database(dataRoot string) ([]byte, error) {
	root, err := os.OpenRoot(dataRoot)
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer root.Close()
	for _, suffix := range []string{"-journal", "-wal"} {
		info, err := root.Lstat(v2DatabasePath + suffix)
		if !errors.Is(err, os.ErrNotExist) && (err != nil || !info.Mode().IsRegular() || info.Size() != 0) {
			return nil, ErrCheckpoint
		}
	}
	file, err := root.OpenFile(v2DatabasePath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrCheckpoint
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !isV2StateRegular(info) || info.Size() < 100 || info.Size() > v2MaximumDatabaseBytes {
		return nil, ErrCheckpoint
	}
	data, err := io.ReadAll(io.LimitReader(file, v2MaximumDatabaseBytes+1))
	after, statErr := file.Stat()
	if err != nil || int64(len(data)) != info.Size() || statErr != nil || !os.SameFile(info, after) ||
		info.ModTime() != after.ModTime() || !bytes.HasPrefix(data, []byte("SQLite format 3\x00")) {
		return nil, ErrCheckpoint
	}
	return data, nil
}

// isV2StateRegular rejects multiple links and write access outside the owning account.
// isV2StateRegular отклоняет hardlink и запись для других владельцев.
func isV2StateRegular(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && info.Mode().Perm()&0o022 == 0 &&
		ok && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}

// RestoreV2StateCheckpoint restores exact bytes into uninitialized private XDG data. A corrupt or
// incompatible source cannot create an empty successful session or overwrite any destination state.
// RestoreV2StateCheckpoint восстанавливает точные байты в новый приватный XDG. Существующая база не подменяется.
func RestoreV2StateCheckpoint(dataRoot, source, sessionID, expectedSHA256 string) error {
	if !filepath.IsAbs(dataRoot) || filepath.Clean(dataRoot) != dataRoot || validatePrivateDirectory(dataRoot) != nil || !nativeSessionPattern.MatchString(sessionID) || len(expectedSHA256) != 64 {
		return ErrCheckpoint
	}
	file, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ErrCheckpoint
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !isV2StateRegular(info) || (info.Mode().Perm() != 0o600 && info.Mode().Perm() != 0o640) ||
		info.Size() < 1 || info.Size() > MaximumCheckpointBytes {
		return ErrCheckpoint
	}
	raw, err := io.ReadAll(io.LimitReader(file, MaximumCheckpointBytes+1))
	if err != nil || int64(len(raw)) != info.Size() {
		return ErrCheckpoint
	}
	defer clear(raw)
	digest := sha256.Sum256(raw)
	var state v2State
	if hex.EncodeToString(digest[:]) != expectedSHA256 || decodeNativeJSON(raw, &state) != nil || state.Schema != v2StateSchema ||
		state.SessionID != sessionID || state.Version != NativeV2Version || len(state.Database) < 100 || len(state.Database) > v2MaximumDatabaseBytes ||
		!bytes.HasPrefix(state.Database, []byte("SQLite format 3\x00")) {
		return ErrCheckpoint
	}
	defer clear(state.Database)
	// A previous SQLite journal can alter the restored database when the new process opens it.
	// Журнал прежней SQLite может изменить восстановленную базу при открытии новым процессом.
	destination, err := os.OpenFile(dataRoot, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return ErrCheckpoint
	}
	names, readErr := destination.Readdirnames(1)
	if closeErr := destination.Close(); len(names) != 0 || readErr != io.EOF || closeErr != nil {
		return ErrCheckpoint
	}
	return writeSyncedPrivateFile(filepath.Join(dataRoot, v2DatabasePath), state.Database)
}

// writeSyncedPrivateFile writes only a new regular file, flushes data and parent metadata and
// removes its own incomplete output if any step fails.
// writeSyncedPrivateFile пишет только новый обычный файл, синхронизирует данные и очищает свой частичный результат.
func writeSyncedPrivateFile(path string, contents []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ErrCheckpoint
	}
	written, writeErr := file.Write(contents)
	syncErr, closeErr := file.Sync(), file.Close()
	if written != len(contents) || writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(path)
		return ErrCheckpoint
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		_ = os.Remove(path)
		return ErrCheckpoint
	}
	err = errors.Join(directory.Sync(), directory.Close())
	if err != nil {
		_ = os.Remove(path)
		return ErrCheckpoint
	}
	return nil
}
