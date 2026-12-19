package managedworkspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/net/html"
)

// packageName accepts a single project, never a URL, filesystem path or package-manager option.
// packageName принимает одно имя проекта и исключает URL, пути и параметры менеджера пакетов.
var packageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,159}$`)

// nodeName accepts a simple or scoped npm package without any version or locator suffix.
// nodeName принимает простое или составное имя npm без версии и ссылки на источник.
var nodeName = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

// packageRegistry serves one install on loopback. Only registry project names and exact archive
// handles derived from previous index replies are accepted. It is not a general HTTP proxy.
// packageRegistry обслуживает одну установку на локальном интерфейсе. Принимает лишь имена
// пакетов реестра и точные ссылки на архивы из полученных ответов. Произвольные URL запрещены.
type packageRegistry struct {
	input                     runtimecontract.RunnerInput
	ecosystem, origin, prefix string
	fetch                     WebFileCall
	mu                        sync.Mutex
	archives                  map[string]string
	archiveDenied             bool
	remaining                 int64
	requests                  int
	slots                     chan struct{}
}

// runWithRegistry opens a fresh loopback port and joins the server before releasing the writer gate.
// All request contexts descend from the current tool call and are cancelled on execution completion.
// runWithRegistry открывает новый локальный порт и завершает сервер до снятия блокировки записи.
// Контексты запросов принадлежат текущему вызову и отменяются при завершении исполнения.
func (handler *Handler) runWithRegistry(ctx context.Context, args packageArguments, staging string) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errFiles
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		listener.Close()
		return errFiles
	}
	input := handler.store.input
	port := listener.Addr().(*net.TCPAddr).Port
	reg := &packageRegistry{input: input, ecosystem: args.Ecosystem, origin: listener.Addr().String(), prefix: "/" + hex.EncodeToString(nonce) + "/", fetch: handler.openWebFile, archives: make(map[string]string), remaining: input.WorkspacePolicy.MaximumWritableBytes, slots: make(chan struct{}, 3)}
	bounded, cancel := context.WithCancel(ctx)
	defer cancel()
	server := &http.Server{Handler: reg, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 50 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return bounded }}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	result, runErr := handler.execute(ctx, args.request(input, staging, "http://"+reg.origin+reg.prefix, port))
	cancel()
	stop, finish := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer finish()
	if err := server.Shutdown(stop); err != nil {
		_ = server.Close()
		handler.closed.Store(true)
		runErr = errFiles
	}
	if <-done != http.ErrServerClosed || runErr != nil || (result.Status != "SUCCEEDED" && result.Status != "FAILED") {
		handler.closed.Store(true)
		return errExecutor
	}
	if result.Status == "SUCCEEDED" && result.ExitCode == 0 {
		return nil
	}
	if result.ExitCode == 127 {
		return errExecutor
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if reg.archiveDenied {
		return errPackageArchiveDenied
	}
	return errPackageInstall
}

// ServeHTTP admits bounded origin-form GETs with no forwarding of headers or caller credentials.
// ServeHTTP допускает ограниченные GET к локальному реестру без передачи заголовков и реквизитов.
func (reg *packageRegistry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.Host != reg.origin || r.URL.IsAbs() || r.URL.RawQuery != "" || r.ContentLength != 0 || !strings.HasPrefix(r.URL.Path, reg.prefix) || len(r.URL.Path) > 512 || r.Header.Get("Authorization") != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	select {
	case reg.slots <- struct{}{}:
		defer func() { <-reg.slots }()
	case <-r.Context().Done():
		return
	}
	key := strings.TrimPrefix(r.URL.Path, reg.prefix)
	reg.mu.Lock()
	raw, isArchive := reg.archives[key]
	reg.requests++
	available := reg.requests <= 256 && reg.remaining > 0
	reg.mu.Unlock()
	if !available {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if !isArchive {
		name := strings.TrimSuffix(key, "/")
		if !validPackageName(reg.ecosystem, name) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		raw = reg.input.EnvironmentPolicy.Resources.WorkspacePackages.Index(reg.ecosystem) + strings.ReplaceAll(name, "/", "%2f")
		if reg.ecosystem == runtimecontract.PackagePython {
			raw += "/"
		}
	}
	target, err := runtimecontract.ParseRuntimeWebReadURL(raw)
	if err != nil || !runtimecontract.RuntimeWorkspacePackageAllowed(reg.input, reg.ecosystem, target) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if isArchive {
		reg.archive(w, r.Context(), raw)
		return
	}
	var body bytes.Buffer
	if reg.receive(r.Context(), raw, "-index", &body, 16<<20) != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	var encoded []byte
	if reg.ecosystem == runtimecontract.PackagePython {
		encoded, err = reg.pythonIndex(target, body.Bytes())
		w.Header().Set("Content-Type", "application/vnd.pypi.simple.v1+json")
	} else {
		encoded, err = reg.nodeIndex(target, body.Bytes())
		w.Header().Set("Content-Type", "application/json")
	}
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	_, _ = w.Write(encoded)
}

// receive verifies the post-authorization digest before a package manager sees any byte.
// receive сверяет контрольную сумму после повторной авторизации до выдачи байтов установщику.
func (reg *packageRegistry) receive(ctx context.Context, raw, suffix string, dst io.Writer, limit int64) error {
	stream, err := reg.fetch(ctx, reg.input, raw, reg.ecosystem+suffix)
	if err != nil || stream.Body == nil {
		return errFiles
	}
	reg.mu.Lock()
	limit = min(limit, reg.remaining)
	reg.mu.Unlock()
	digest := sha256.New()
	size, err := io.Copy(io.MultiWriter(dst, digest), io.LimitReader(resultCopyReader{ctx, stream.Body}, limit+1))
	if stream.Body.Close() != nil || err != nil || size < 1 || size > limit || stream.Digest == nil || hex.EncodeToString(digest.Sum(nil)) != stream.Digest() {
		return errFiles
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if size > reg.remaining {
		return errFiles
	}
	reg.remaining -= size
	return nil
}

// archive uses an unlinked private temporary file, keeping archive bodies out of the Go heap.
// archive использует удалённый из каталога приватный временный файл без загрузки архива в память Go.
func (reg *packageRegistry) archive(w http.ResponseWriter, ctx context.Context, raw string) {
	file, err := os.CreateTemp("", ".package-*")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer file.Close()
	if os.Remove(file.Name()) != nil || reg.receive(ctx, raw, "-archive", file, runtimecontract.MaximumCompletionFileBytes) != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, io.NewSectionReader(file, 0, size))
}

// archiveURL records a validated absolute HTTPS location behind an opaque local lookup key.
// archiveURL закрепляет проверенный абсолютный HTTPS-адрес за локальным непрозрачным ключом.
func (reg *packageRegistry) archiveURL(base *url.URL, raw, name string) string {
	if name == "" || len(name) > 255 || path.Base(name) != name || strings.ContainsAny(name, "\\#?%") {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil || ref.User != nil {
		return ""
	}
	ref.Fragment = ""
	target, err := runtimecontract.ParseRuntimeWebReadURL(base.ResolveReference(ref).String())
	if err != nil {
		return ""
	}
	if !runtimecontract.RuntimeWorkspacePackageAllowed(reg.input, reg.ecosystem, target) {
		reg.mu.Lock()
		reg.archiveDenied = true
		reg.mu.Unlock()
		return ""
	}
	digest := sha256.Sum256([]byte(target.String()))
	key := "archives/" + hex.EncodeToString(digest[:]) + "/" + name
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if len(reg.archives) >= 50000 {
		return ""
	}
	reg.archives[key] = target.String()
	return "http://" + reg.origin + reg.prefix + "archives/" + hex.EncodeToString(digest[:]) + "/" + url.PathEscape(name)
}

// pythonIndex projects only wheels and their integrity and interpreter constraints. Direct metadata
// links and source distributions are omitted, so pip never runs setup code to resolve dependencies.
// pythonIndex выдаёт только wheel, их хеши и требования к версии Python. Ссылки на внешние
// метаданные и исходные дистрибутивы исключены, поэтому pip не запускает сборку из исходников.
func (reg *packageRegistry) pythonIndex(base *url.URL, raw []byte) ([]byte, error) {
	var index struct {
		Files []map[string]any `json:"files"`
	}
	if json.Unmarshal(raw, &index) != nil {
		tokenizer := html.NewTokenizer(bytes.NewReader(raw))
		for {
			kind := tokenizer.Next()
			if kind == html.ErrorToken {
				if tokenizer.Err() != io.EOF {
					return nil, errFiles
				}
				break
			}
			if kind != html.StartTagToken {
				continue
			}
			token := tokenizer.Token()
			if token.Data != "a" {
				continue
			}
			item := map[string]any{"hashes": map[string]string{}}
			for _, a := range token.Attr {
				switch a.Key {
				case "href":
					ref, err := url.Parse(a.Val)
					if err != nil {
						continue
					}
					item["url"] = a.Val
					item["filename"] = path.Base(ref.Path)
					if digest, ok := strings.CutPrefix(ref.Fragment, "sha256="); ok {
						item["hashes"] = map[string]string{"sha256": digest}
					}
				case "data-requires-python":
					item["requires-python"] = a.Val
				case "data-yanked":
					item["yanked"] = true
				}
			}
			index.Files = append(index.Files, item)
			if len(index.Files) > 50000 {
				return nil, errFiles
			}
		}
	}
	files := make([]map[string]any, 0)
	for _, file := range index.Files {
		name, _ := file["filename"].(string)
		rawURL, _ := file["url"].(string)
		if !strings.HasSuffix(name, ".whl") || rawURL == "" {
			continue
		}
		local := reg.archiveURL(base, rawURL, name)
		if local == "" {
			continue
		}
		item := map[string]any{"filename": name, "url": local, "hashes": file["hashes"]}
		for _, field := range []string{"requires-python", "yanked"} {
			if value, ok := file[field]; ok {
				item[field] = value
			}
		}
		files = append(files, item)
	}
	if len(files) == 0 {
		return nil, errFiles
	}
	return json.Marshal(map[string]any{"meta": map[string]string{"api-version": "1.0"}, "name": path.Base(base.Path), "files": files})
}

// nodeIndex rewrites registry tarball links, retaining the native package manager's own integrity
// and dependency resolver. It drops versions pointing outside permitted artifact origins.
// nodeIndex заменяет ссылки на архивы реестра, сохраняя штатную проверку целостности и разрешение
// зависимостей. Версии со ссылками за пределы разрешённых источников отбрасываются.
func (reg *packageRegistry) nodeIndex(base *url.URL, raw []byte) ([]byte, error) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil, errFiles
	}
	versions, _ := doc["versions"].(map[string]any)
	for key, value := range versions {
		manifest, _ := value.(map[string]any)
		dist, _ := manifest["dist"].(map[string]any)
		remote, _ := dist["tarball"].(string)
		integrity, _ := dist["integrity"].(string)
		if remote == "" || !strings.HasPrefix(integrity, "sha512-") {
			delete(versions, key)
			continue
		}
		local := reg.archiveURL(base, remote, "package.tgz")
		if local == "" {
			delete(versions, key)
			continue
		}
		dist["tarball"] = local
	}
	if len(versions) == 0 {
		return nil, errFiles
	}
	return json.Marshal(doc)
}
