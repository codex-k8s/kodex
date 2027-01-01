package workspace

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/sys/unix"
)

// TestPrivateUsageTwoWalks uses local test IDs to compare visible-only, restored and live
// accounting with the full tree. Each directory, temporary byte and private file counts once.
// TestPrivateUsageTwoWalks с локальными ID сравнивает обычный обход с учётом по архиву и после
// запуска. Каждый каталог, временный байт и закрытый файл учитываются однократно.
func TestPrivateUsageTwoWalks(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	private := filepath.Join(work, "private")
	for _, dir := range []string{work, private, filepath.Join(private, "nested"), filepath.Join(work, "empty")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"root.tmp": "12", "work/public": "345", "work/private/nested/hidden": "6789"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	receipt := measurePrivateAt(t.Context(), work, strings.Repeat("b", 64), uid, gid)
	if receipt == nil || receipt.Entries != 2 || receipt.Files != 1 || receipt.Bytes != 4 {
		t.Fatal("incorrect private totals")
	}
	policy, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 9, MaxFiles: 8})
	if err != nil {
		t.Fatal(err)
	}
	source := &PrivateUsage{Device: receipt.Device, Inode: receipt.Inode, Entries: 5, Bytes: 7, restored: true}
	for _, usage := range []*PrivateUsage{nil, receipt, source} {
		size, files, entries, err := writableUsageFor(WithPrivateUsage(t.Context(), usage), root, policy, uid, gid)
		expectedFiles := int64(3)
		if usage == source {
			expectedFiles = 4
		}
		if err != nil || size != 9 || files != expectedFiles || entries != 8 {
			t.Fatalf("size=%d files=%d entries=%d err=%v", size, files, entries, err)
		}
		for _, limit := range []string{"bytes", "entries"} {
			smaller := policy
			if limit == "bytes" {
				smaller.MaximumWritableBytes--
			} else {
				smaller.MaximumFileCount--
			}
			smaller, err = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: smaller.MaximumWritableBytes, MaxFiles: smaller.MaximumFileCount})
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, err = writableUsageFor(WithPrivateUsage(t.Context(), usage), root, smaller, uid, gid)
			if DenialReason(err) != runtimecontract.RuntimeWorkspaceQuotaExceeded {
				t.Fatal("quota was not enforced", limit, err)
			}
		}
	}
	for _, fault := range []string{"device", "inode", "boundaries", "remaining entries", "remaining bytes", "overflow", "negative count"} {
		bad := *receipt
		switch fault {
		case "device":
			bad.Device++
		case "inode":
			bad.Inode++
		case "boundaries":
			bad.Roots = strings.Repeat("0", 64)
		case "remaining entries":
			bad = *source
			bad.Entries = 2
		case "remaining bytes":
			bad = *source
			bad.Bytes = 2
		case "overflow":
			bad.Bytes = math.MaxInt64
		case "negative count":
			bad.Files = -1
		}
		if _, _, _, err := writableUsageFor(WithPrivateUsage(t.Context(), &bad), root, policy, uid, gid); err == nil {
			t.Fatal("accepted", fault)
		}
	}
	if err := os.Rename(private, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := writableUsageFor(WithPrivateUsage(t.Context(), receipt), root, testPolicy(), uid, gid); err == nil {
		t.Fatal("accepted replaced boundary")
	}
}

// TestPrivateUsageNoPartialScan rejects aliases, non-regular entries, oversized files and cancellation.
// TestPrivateUsageNoPartialScan исключает ссылки, специальные файлы, превышение лимита и отменённый обход.
func TestPrivateUsageNoPartialScan(t *testing.T) {
	for _, fault := range []string{"link", "hardlink", "fifo", "oversize", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			work := t.TempDir()
			private := filepath.Join(work, "hidden")
			if err := os.Mkdir(private, 0o700); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(private, "file")
			if err := os.WriteFile(name, []byte("test"), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var err error
			switch fault {
			case "link":
				err = os.Symlink("file", name+".link")
			case "hardlink":
				err = os.Link(name, name+".link")
			case "fifo":
				err = unix.Mkfifo(name+".fifo", 0o600)
			case "oversize":
				err = os.Truncate(name, runtimecontract.RuntimeWorkspaceWritableBytes+1)
			case "cancel":
				cancel()
			}
			if err != nil {
				t.Fatal(err)
			}
			if measurePrivateAt(ctx, work, strings.Repeat("c", 64), uint32(os.Geteuid()), uint32(os.Getegid())) != nil {
				t.Fatal("partial result")
			}
		})
	}
}

// TestPrivateUsageIdentityAndPipe accepts only provider-private modes and canonical complete
// measurements. Even a well-formed pipe does not establish a mount or grant authority.
// TestPrivateUsageIdentityAndPipe принимает только закрытые режимы исполнителя и полные
// канонические измерения. Корректная запись не заменяет проверку прав и привязки тома.
func TestPrivateUsageIdentityAndPipe(t *testing.T) {
	info := unix.Stat_t{Uid: 10002, Gid: 29000, Mode: unix.S_IFDIR | 0o700}
	if !PrivateDirectory(info) {
		t.Fatal("private provider directory rejected")
	}
	info.Mode |= 0o2000
	if !PrivateDirectory(info) {
		t.Fatal("inherited setgid rejected")
	}
	for _, bad := range []unix.Stat_t{
		{Uid: 10001, Gid: 29000, Mode: info.Mode}, {Uid: 10002, Gid: 10002, Mode: info.Mode},
		{Uid: 10002, Gid: 29000, Mode: unix.S_IFLNK | 0o700}, {Uid: 10002, Gid: 29000, Mode: unix.S_IFDIR | 0o770},
		{Uid: 10002, Gid: 29000, Mode: unix.S_IFDIR | 0o1700},
	} {
		if PrivateDirectory(bad) {
			t.Fatal("invalid provider boundary")
		}
	}
	usage := PrivateUsage{Binding: strings.Repeat("e", 64), Roots: strings.Repeat("d", 64), Device: 1, Inode: 2}
	raw, err := usage.CanaryInput()
	var decoded PrivateUsage
	if err != nil || json.Unmarshal(raw, &decoded) != nil || decoded != usage {
		t.Fatal("private receipt changed in transit")
	}
	for _, bad := range []string{strings.Replace(string(raw), `,"files":0`, "", 1), strings.Replace(string(raw), `"bytes":0`, `"bytes":null`, 1), strings.Replace(string(raw), `"entries":0`, `"entries":2,"entries":0`, 1)} {
		if json.Unmarshal([]byte(bad), &decoded) == nil {
			t.Fatal("incomplete or ambiguous private receipt")
		}
	}
	input := runtimecontract.RunnerInput{}
	if u, err := CanaryUsage(strings.NewReader(""), input); u != nil || err != nil {
		t.Fatal("plain check changed")
	}
	for _, bad := range []string{"RESTORED", string(raw), strings.Repeat(" ", 1025), "{}", "null"} {
		if _, err := CanaryUsage(strings.NewReader(bad), input); err == nil {
			t.Fatal("unbound source accepted")
		}
	}
}
