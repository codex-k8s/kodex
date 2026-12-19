package managedworkspace

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/security"
	"golang.org/x/sys/unix"
)

// testRegistry builds two tiny packages per ecosystem. Neither real registry nor platform
// credentials are required. Successful imports require resolving the transitive dependency.
// testRegistry создаёт два минимальных пакета для каждой экосистемы без реальных реестров
// и реквизитов платформы. Успешный импорт требует разрешения косвенной зависимости.
func testRegistry(t *testing.T, ecosystem string) map[string][]byte {
	t.Helper()
	fixtures := map[string][]byte{}
	for _, name := range []string{"fixturemain", "fixturedep"} {
		var buf bytes.Buffer
		root := name == "fixturemain"
		if ecosystem == runtimecontract.PackagePython {
			info := name + "-1.0.0.dist-info/"
			metadata := "Metadata-Version: 2.1\nName: " + name + "\nVersion: 1.0.0\n"
			src := "value=42\n"
			if root {
				metadata += "Requires-Dist: fixturedep==1.0.0\n"
				src = "from fixturedep import value\n"
			}
			files := map[string]string{name + ".py": src, info + "METADATA": metadata + "\n", info + "WHEEL": "Wheel-Version: 1.0\nGenerator: fixture\nRoot-Is-Purelib: true\nTag: py3-none-any\n", info + "RECORD": name + ".py,,\n" + info + "METADATA,,\n" + info + "WHEEL,,\n" + info + "RECORD,,\n"}
			w := zip.NewWriter(&buf)
			for file, content := range files {
				entry, err := w.Create(file)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = io.WriteString(entry, content); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			filename := name + "-1.0.0-py3-none-any.whl"
			archive := "https://cdn.example.org/" + filename
			digest := sha256.Sum256(buf.Bytes())
			fixtures[archive] = buf.Bytes()
			fixtures["https://index.example.org/simple/"+name+"/"] = []byte(fmt.Sprintf(`{"meta":{"api-version":"1.0"},"name":%q,"files":[{"filename":%q,"url":%q,"hashes":{"sha256":"%x"}}]}`, name, filename, archive, digest))
			fixtures["https://pypi.org/simple/"+name+"/"] = []byte(fmt.Sprintf(`<html><body><a href="%s#sha256=%x" data-requires-python="&gt;=3.10">%s</a></body></html>`, archive, digest, filename))
		} else {
			manifest := map[string]any{"name": name, "version": "1.0.0", "main": "index.js", "scripts": map[string]string{"postinstall": "exit 78"}}
			src := "module.exports=42;"
			if root {
				manifest["dependencies"] = map[string]string{"fixturedep": "^1.0.0"}
				src = "module.exports=require('fixturedep');"
			}
			raw, _ := json.Marshal(manifest)
			gz := gzip.NewWriter(&buf)
			w := tar.NewWriter(gz)
			for file, content := range map[string]string{"package/package.json": string(raw), "package/index.js": src} {
				if err := w.WriteHeader(&tar.Header{Name: file, Mode: 0o644, Size: int64(len(content))}); err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(w, content); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			archive := "https://cdn.example.org/" + name + ".tgz"
			digest := sha512.Sum512(buf.Bytes())
			manifest["dist"] = map[string]string{"tarball": archive, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(digest[:])}
			fixtures[archive] = buf.Bytes()
			fixtures["https://index.example.org/npm/"+name], _ = json.Marshal(map[string]any{"name": name, "dist-tags": map[string]string{"latest": "1.0.0"}, "versions": map[string]any{"1.0.0": manifest}})
			fixtures["https://registry.npmjs.org/"+name] = fixtures["https://index.example.org/npm/"+name]
		}
	}
	return fixtures
}

// TestPackageSandboxChild execs the exact local pip or npm command on a separate thread-locked
// test process after applying production network and filesystem restrictions.
// TestPackageSandboxChild запускает локальный pip или npm в отдельном тестовом процессе после
// применения штатных ограничений сети и файловой системы на закреплённом потоке.
func TestPackageSandboxChild(t *testing.T) {
	if os.Getenv("KODEX_TEST_PACKAGE_CHILD") != "yes" {
		return
	}
	i := slices.Index(os.Args, "--")
	if i < 0 || len(os.Args) < i+4 {
		t.Fatal("missing installer args")
	}
	port, err := strconv.Atoi(os.Args[i+1])
	cwd, e := os.Getwd()
	if err != nil || e != nil || !strings.HasPrefix(filepath.Base(cwd), ".install-") {
		t.Fatal("invalid fixture")
	}
	executable := os.Args[i+2]
	env := packageEnvironment()
	env[0] = "PATH=" + filepath.Dir(executable) + ":" + commandSearchPath
	unix.Umask(0o002)
	if security.RestrictCommandFilesystem(filepath.Join(cwd, "modules"), filepath.Join(cwd, "temp")) != nil || security.RestrictPackageNetwork(port) != nil {
		t.Fatal("restricted installer unavailable")
	}
	if err := unix.Exec(executable, os.Args[i+2:], env); err != nil {
		t.Fatal("installer unavailable")
	}
}

// installerFixture invokes real package managers through the isolated local registry using only
// synthetic responses. The trusted test process itself never installs dependencies.
// installerFixture запускает реальные менеджеры через локальный изолированный реестр только с
// синтетическими ответами. Сам доверенный процесс теста зависимости не устанавливает.
func installerFixture(t *testing.T, ecosystem string) *Handler {
	t.Helper()
	h, _ := handlerFixture(t)
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessPublicReadOnly}
	policy.Resources.WorkspacePackages = &runtimecontract.RuntimeWorkspacePackages{Mode: runtimecontract.WorkspacePackagesMirrors, PythonIndexURL: "https://index.example.org/simple/", NodeRegistryURL: "https://index.example.org/npm/", ArtifactDomains: []string{"cdn.example.org"}}
	var err error
	h.store.input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	h.store.input.EnvironmentTools = []runtimecontract.RuntimeEnvironmentTool{{Name: "python3", Command: "python3"}, {Name: "npm", Command: "npm"}}
	fixtures := testRegistry(t, ecosystem)
	h.openWebFile = func(_ context.Context, _ runtimecontract.RunnerInput, raw string, routes ...string) (filetransfer.WebFile, error) {
		data, ok := fixtures[raw]
		if !ok || len(routes) != 1 || !strings.HasPrefix(routes[0], ecosystem+"-") {
			return filetransfer.WebFile{}, errFiles
		}
		digest := sha256.Sum256(data)
		return filetransfer.WebFile{Body: io.NopCloser(bytes.NewReader(data)), Digest: func() string { return hex.EncodeToString(digest[:]) }}, nil
	}
	h.execute = func(ctx context.Context, request ExecutorRequest) (CommandResult, error) {
		exe, err := exec.LookPath(request.Command)
		if err != nil {
			t.Fatal("required package manager unavailable")
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, self, append([]string{"-test.run=^TestPackageSandboxChild$", "--", strconv.Itoa(request.PackagePort), exe}, request.Arguments...)...)
		cmd.Env = []string{"KODEX_TEST_PACKAGE_CHILD=yes"}
		cmd.Dir = filepath.Join(h.store.root, request.Directory)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Logf("synthetic package fixture failed: %s", out)
			return CommandResult{Status: "FAILED", ExitCode: 1}, nil
		}
		return CommandResult{Status: "SUCCEEDED"}, nil
	}
	return h
}

// TestWorkspacePackageInstall imports a package and its dependency, refuses an overwrite,
// removes the disposable mirror copy and restores it using synthetic public registry responses.
// TestWorkspacePackageInstall проверяет импорт пакета и зависимости, запрет перезаписи,
// удаление копии из зеркала и повторную установку на синтетических ответах публичных реестров.
func TestWorkspacePackageInstall(t *testing.T) {
	for _, ecosystem := range []string{runtimecontract.PackagePython, runtimecontract.PackageNode} {
		t.Run(ecosystem, func(t *testing.T) {
			h := installerFixture(t, ecosystem)
			raw, _ := json.Marshal(packageArguments{Ecosystem: ecosystem, Name: "fixturemain", Version: "1.0.0", Path: "work/modules"})
			target := filepath.Join(h.store.root, "work/modules")
			for _, mode := range []string{runtimecontract.WorkspacePackagesMirrors, runtimecontract.WorkspacePackagesPublic} {
				if mode == runtimecontract.WorkspacePackagesPublic {
					policy := h.store.input.EnvironmentPolicy
					policy.Resources.WorkspacePackages = &runtimecontract.RuntimeWorkspacePackages{Mode: mode}
					normalized, err := runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
					if err != nil {
						t.Fatal(err)
					}
					h.store.input.EnvironmentPolicy = normalized
				}
				if _, err := h.call(t.Context(), "package-call", runtimecontract.WorkspaceToolInstall, raw); err != nil {
					t.Fatalf("installation failed: %v", err)
				}
				if _, err := h.call(t.Context(), "package-replay", runtimecontract.WorkspaceToolInstall, raw); err == nil {
					t.Fatal("overwritten installation")
				}
				cmd := exec.CommandContext(t.Context(), "python3", "-I", "-c", "import sys; sys.path.insert(0,'.'); import fixturemain; print(fixturemain.value)")
				if ecosystem == runtimecontract.PackageNode {
					cmd = exec.CommandContext(t.Context(), "node", "-e", "console.log(require('fixturemain'))")
				}
				cmd.Dir = target
				cmd.Env = packageEnvironment()
				if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "42" {
					t.Fatalf("synthetic import failed: %s", out)
				}
				if err := os.RemoveAll(target); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestWorkspacePackageDenials blocks disabled registries, unapproved mirrors, executable and path
// substitutions, and callback digest failures without leaving an installed destination.
// TestWorkspacePackageDenials проверяет запрет реестра, зеркала, подмены программы и пути,
// а также отказ при ошибке контрольной суммы без появления установленного каталога.
func TestWorkspacePackageDenials(t *testing.T) {
	for _, condition := range []string{"disabled", "mirror", "argument", "command", "path", "web", "digest", "revoked", "quota", "unknown", "missing"} {
		t.Run(condition, func(t *testing.T) {
			h := installerFixture(t, runtimecontract.PackagePython)
			args := packageArguments{Ecosystem: runtimecontract.PackagePython, Name: "fixturemain", Version: "1.0.0", Path: "work/modules"}
			p := h.store.input.EnvironmentPolicy.Resources.WorkspacePackages
			switch condition {
			case "disabled":
				*p = runtimecontract.RuntimeWorkspacePackages{Mode: runtimecontract.WorkspacePackagesNone}
			case "mirror":
				p.ArtifactDomains = nil
			case "unknown":
				h.execute = func(context.Context, ExecutorRequest) (CommandResult, error) {
					return CommandResult{Status: "UNKNOWN", ExitCode: -1}, nil
				}
			case "missing":
				args.Version = "9.0.0"
			case "argument":
				args.Name = "--index-url=https://evil.example.org/"
			case "command":
				h.store.input.EnvironmentTools = nil
			case "path":
				args.Path = "work/../modules"
			case "web":
				h.store.input.EnvironmentPolicy.NetworkDigest = ""
			case "digest":
				original := h.openWebFile
				h.openWebFile = func(ctx context.Context, input runtimecontract.RunnerInput, raw string, routes ...string) (filetransfer.WebFile, error) {
					f, err := original(ctx, input, raw, routes...)
					f.Digest = func() string { return strings.Repeat("0", 64) }
					return f, err
				}
			case "quota":
				h.store.input.WorkspacePolicy.MaximumFileCount = 3
			case "revoked":
				original := h.owner
				h.owner = func(ctx context.Context, id, tool string, fields map[string]any) (map[string]any, error) {
					if strings.HasSuffix(id, "-commit") {
						return nil, errFiles
					}
					return original(ctx, id, tool, fields)
				}
			}
			raw, _ := json.Marshal(args)
			_, err := h.call(t.Context(), "package-denied", runtimecontract.WorkspaceToolInstall, raw)
			if err == nil {
				t.Fatal("forbidden installation succeeded")
			}
			want := map[string]error{"mirror": errPackageArchiveDenied, "missing": errPackageInstall, "unknown": errExecutor}[condition]
			if want != nil && !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			files, err := os.ReadDir(filepath.Join(h.store.root, "work"))
			if err != nil || len(files) != 0 {
				t.Fatal("installation left files after denial")
			}
		})
	}
}

// TestPackageRouteIntersection checks defaults, approved hosts, excluded domains and redirected
// HTTP targets against live-style normalized environment settings without outbound requests.
// TestPackageRouteIntersection проверяет адреса по умолчанию, зеркала, исключения и переходы
// на HTTP по нормализованной политике без обращений к внешним источникам.
func TestPackageRouteIntersection(t *testing.T) {
	handler := installerFixture(t, runtimecontract.PackagePython)
	input := handler.store.input
	policy := input.EnvironmentPolicy
	for _, mode := range []string{runtimecontract.WorkspacePackagesMirrors, runtimecontract.WorkspacePackagesPublic} {
		if mode == runtimecontract.WorkspacePackagesPublic {
			policy.Resources.WorkspacePackages = &runtimecontract.RuntimeWorkspacePackages{Mode: mode}
		}
		policy.Network.WebAccess.ExcludedDomains = []string{"excluded.example.org"}
		var err error
		input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			raw     string
			allowed bool
		}{
			{"https://index.example.org/simple/", true}, {"https://cdn.example.org/archive.whl", true},
			{"https://excluded.example.org/archive.whl", false}, {"http://cdn.example.org/archive.whl", false},
			{"https://files.pythonhosted.org/archive.whl", mode == runtimecontract.WorkspacePackagesPublic},
		} {
			target, err := runtimecontract.ParsePublicWebURL(test.raw)
			if err != nil || runtimecontract.RuntimeWorkspacePackageAllowed(input, runtimecontract.PackagePython, target) != test.allowed {
				t.Fatal("package grant mismatch", test.raw)
			}
		}
	}
}
