package workspace

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// PrivateUsage carries only descendant totals for provider-private roots over a trusted local pipe.
// The outer directories themselves are always charged to the visible walk.
// PrivateUsage передаёт по доверенному локальному каналу только суммарные расходы внутри
// закрытых каталогов исполнителя. Сами внешние каталоги всегда учитываются видимым обходом.
type PrivateUsage struct {
	Binding  string `json:"binding"`
	Device   uint64 `json:"device"`
	Inode    uint64 `json:"inode"`
	Roots    string `json:"roots"`
	Entries  int64  `json:"entries"`
	Files    int64  `json:"files"`
	Bytes    int64  `json:"bytes"`
	restored bool
}

// UnmarshalJSON requires the exact private writer encoding. Missing zero counters, nulls,
// duplicate fields, aliases and unrecognized fields must not turn into a smaller usage.
// UnmarshalJSON требует точную внутреннюю запись исполнителя. Пропущенные нулевые значения,
// null, повторные, переименованные и посторонние поля не могут уменьшить расход.
func (usage *PrivateUsage) UnmarshalJSON(raw []byte) error {
	// wire suppresses recursive decoding while keeping the same closed field set.
	// wire отключает рекурсивное декодирование и сохраняет закрытый набор полей.
	type wire PrivateUsage
	var value wire
	if json.Unmarshal(raw, &value) != nil {
		return &Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	}
	expected, err := json.Marshal(value)
	if err != nil || !bytes.Equal(expected, raw) {
		return &Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	}
	*usage = PrivateUsage(value)
	return nil
}

// PrivateDirectory admits exactly the provider-owned private mode with optional inherited setgid.
// PrivateDirectory допускает только закрытый режим исполнителя с возможным унаследованным setgid.
func PrivateDirectory(info unix.Stat_t) bool {
	return privateDirectoryFor(info, 10002, 29000)
}

// privateDirectoryFor checks the two admitted modes for the supplied fixed identities.
// privateDirectoryFor проверяет два разрешённых режима для заданных фиксированных идентификаторов.
func privateDirectoryFor(info unix.Stat_t, writer, group uint32) bool {
	return info.Uid == writer && info.Gid == group && info.Mode&unix.S_IFMT == unix.S_IFDIR && info.Mode&0o5777 == 0o700
}

// privateIdentity retains fixed-size metadata only for each outer boundary, never path names.
// privateIdentity хранит лишь метаданные фиксированной длины каждой внешней границы без имён.
type privateIdentity struct {
	inode          uint64
	seconds, nanos int64
	mode           uint32
}

// PrivateRoots compares two unordered walks by their outer directory identities and change times.
// PrivateRoots сопоставляет два неупорядоченных обхода по внешним каталогам и времени их изменения.
type PrivateRoots struct{ identities []privateIdentity }

// Observe records a visible boundary only on the bound device and for the exact provider identity.
// Observe учитывает видимую границу только на привязанном устройстве и у точного исполнителя.
func (roots *PrivateRoots) Observe(usage *PrivateUsage, info unix.Stat_t) bool {
	return roots.observeFor(usage, info, 10002, 29000)
}

// observeFor mirrors the executor identity check for the testable role walk.
// observeFor повторяет проверку личности исполнителя в проверяемом обходе роли.
func (roots *PrivateRoots) observeFor(usage *PrivateUsage, info unix.Stat_t, writer, group uint32) bool {
	if roots == nil || usage == nil || !privateDirectoryFor(info, writer, group) || usage.Device != uint64(info.Dev) {
		return false
	}
	roots.record(info)
	return true
}

// record retains no descriptor or command-controlled byte string across the walk.
// record не сохраняет дескрипторов или строк из данных команды между шагами обхода.
func (roots *PrivateRoots) record(info unix.Stat_t) {
	roots.identities = append(roots.identities, privateIdentity{info.Ino, info.Ctim.Sec, info.Ctim.Nsec, info.Mode})
}

// digest rejects repeated directory identities and uses a fixed binary record independent of walk order.
// digest отклоняет повторные идентификаторы каталогов и использует фиксированную запись независимо от порядка обхода.
func (roots *PrivateRoots) digest() string {
	slices.SortFunc(roots.identities, func(a, b privateIdentity) int { return cmp.Compare(a.inode, b.inode) })
	hash := sha256.New()
	var buf [28]byte
	for i, id := range roots.identities {
		if id.inode == 0 || i > 0 && roots.identities[i-1].inode == id.inode {
			return ""
		}
		binary.BigEndian.PutUint64(buf[:8], id.inode)
		binary.BigEndian.PutUint64(buf[8:16], uint64(id.seconds))
		binary.BigEndian.PutUint64(buf[16:24], uint64(id.nanos))
		binary.BigEndian.PutUint32(buf[24:], id.mode)
		hash.Write(buf[:])
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// RestoredUsage selects immutable archive totals only in the trusted pre-command initializer.
// RestoredUsage выбирает неизменяемые итоги архива только при доверенной подготовке до команд.
func RestoredUsage(input runtimecontract.RunnerInput) (*PrivateUsage, error) {
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.Source == nil || !runtimecontract.RuntimeWorkspaceExecutorAvailable(input) {
		return nil, nil
	}
	source := input.WorkspaceStorage.Source
	usage := &PrivateUsage{Binding: input.InputDigest, Entries: source.Entries, Bytes: source.Bytes, restored: true}
	if err := usage.Verify(input); err != nil {
		return nil, err
	}
	return usage, nil
}

// Verify requires both the read-only owner receipt and an exact local mount proof. Only the
// initializer may derive the device and inode locally instead of comparing an executor result.
// Verify требует подтверждение владельца только для чтения и точное доказательство монтирования.
// Только при подготовке устройство и inode берутся локально вместо сравнения с ответом исполнителя.
func (usage *PrivateUsage) Verify(input runtimecontract.RunnerInput) error {
	denied := &Denial{Reason: runtimecontract.RuntimeWorkspacePathOutsideWorkspace}
	if usage == nil || input.WorkspaceStorage == nil || !runtimecontract.RuntimeWorkspaceExecutorAvailable(input) ||
		input.WorkspaceRoot != runtimecontract.RuntimeWorkspaceRoot || usage.Binding != input.InputDigest ||
		!validSHA256(usage.Binding) || !usage.validTotals(input.WorkspacePolicy) || (!usage.restored && !validSHA256(usage.Roots)) {
		return denied
	}
	if _, err := ReadBoundWriterAcknowledgement(input); err != nil {
		return denied
	}
	root, err := unix.Open(input.WorkspaceRoot, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return denied
	}
	defer unix.Close(root)
	work, err := OpenBoundWorkDirectory(root, input)
	if err != nil {
		return denied
	}
	defer unix.Close(work)
	var info unix.Stat_t
	if unix.Fstat(work, &info) != nil {
		return denied
	}
	if usage.restored {
		usage.Device, usage.Inode = uint64(info.Dev), info.Ino
	}
	if usage.Device != uint64(info.Dev) || usage.Inode != info.Ino {
		return denied
	}
	return nil
}

// validTotals checks signed bounds before any addition or subtraction.
// validTotals проверяет границы знаковых чисел до сложения и вычитания.
func (usage *PrivateUsage) validTotals(policy runtimecontract.RuntimeWorkspacePolicy) bool {
	return usage.Entries >= 0 && usage.Entries <= policy.MaximumFileCount && usage.Files >= 0 && usage.Files <= usage.Entries &&
		usage.Bytes >= 0 && usage.Bytes <= policy.MaximumWritableBytes && (usage.Bytes == 0 || usage.Entries > 0 && (usage.restored || usage.Files > 0))
}

// Merge adds only the hidden portion after matching every visible boundary. The archive has
// no separate file count, so its hidden entries are the upper bound returned for the file count.
// Merge прибавляет только скрытую часть после сверки всех видимых границ. Архив не разделяет
// типы записей, поэтому для числа файлов возвращается верхняя граница скрытых записей.
func (roots *PrivateRoots) Merge(usage *PrivateUsage, policy runtimecontract.RuntimeWorkspacePolicy, visibleEntries, visibleBytes int64, entries, files, bytes *int64) error {
	denied := &Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	if usage == nil {
		if len(roots.identities) > 0 {
			return denied
		}
		return nil
	}
	if !usage.validTotals(policy) || visibleEntries < 0 || visibleBytes < 0 {
		return denied
	}
	extraEntries, extraFiles, extraBytes := usage.Entries, usage.Files, usage.Bytes
	if usage.restored {
		if len(roots.identities) == 0 {
			return nil
		}
		if visibleEntries > extraEntries || visibleBytes > extraBytes {
			return denied
		}
		extraEntries -= visibleEntries
		extraFiles = extraEntries
		extraBytes -= visibleBytes
		if extraEntries == 0 && extraBytes != 0 {
			return denied
		}
	} else if usage.Roots == "" || roots.digest() != usage.Roots || len(roots.identities) == 0 && extraEntries != 0 {
		return denied
	}
	if *entries < 0 || *bytes < 0 || *entries > policy.MaximumFileCount-extraEntries || *bytes > policy.MaximumWritableBytes-extraBytes ||
		files != nil && (*files < 0 || *files > *entries) {
		return &Denial{Reason: runtimecontract.RuntimeWorkspaceQuotaExceeded}
	}
	*entries += extraEntries
	*bytes += extraBytes
	if files != nil {
		*files += extraFiles
	}
	return nil
}

// usageContextKey scopes an immutable receipt to a single internal check or publication.
// usageContextKey ограничивает неизменяемое подтверждение одной внутренней проверкой или публикацией.
type usageContextKey struct{}

// WithPrivateUsage attaches an already verified local receipt, never a request-supplied value.
// WithPrivateUsage передаёт уже проверенный локальный результат, без значений из запроса.
func WithPrivateUsage(ctx context.Context, usage *PrivateUsage) context.Context {
	if usage == nil && CurrentPrivateUsage(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, usageContextKey{}, usage)
}

// CurrentPrivateUsage preserves the original plain walk when there is no verified receipt.
// CurrentPrivateUsage сохраняет прежний обычный обход при отсутствии подтверждённых данных.
func CurrentPrivateUsage(ctx context.Context) *PrivateUsage {
	if ctx == nil {
		return nil
	}
	usage, _ := ctx.Value(usageContextKey{}).(*PrivateUsage)
	return usage
}

// CanaryInput encodes an internal pipe payload. The initializer can only request re-derivation
// of the trusted checkpoint, never supply checkpoint counters to the child.
// CanaryInput кодирует данные внутреннего канала. При подготовке можно только запросить повторное
// получение доверенной контрольной точки, без передачи её счётчиков дочернему процессу.
func (usage *PrivateUsage) CanaryInput() ([]byte, error) {
	if usage == nil {
		return nil, nil
	}
	if usage.restored {
		return []byte("RESTORED"), nil
	}
	return json.Marshal(usage)
}

// CanaryUsage verifies a bounded local pipe against the child's immutable input and mount.
// CanaryUsage сверяет ограниченный внутренний канал с неизменяемым входом и томом дочернего процесса.
func CanaryUsage(reader io.Reader, input runtimecontract.RunnerInput) (*PrivateUsage, error) {
	denied := &Denial{Reason: runtimecontract.RuntimeWorkspaceIOError}
	raw, err := io.ReadAll(io.LimitReader(reader, 1025))
	if err != nil || len(raw) > 1024 {
		return nil, denied
	}
	if len(raw) == 0 {
		return nil, nil
	}
	if string(raw) == "RESTORED" {
		usage, err := RestoredUsage(input)
		if err != nil || usage == nil {
			return nil, denied
		}
		return usage, nil
	}
	var usage PrivateUsage
	if usage.UnmarshalJSON(raw) != nil || usage.Verify(input) != nil {
		return nil, denied
	}
	return &usage, nil
}
