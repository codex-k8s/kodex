package runtimecontract

import (
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"
)

const (
	// WorkspacePackagesNone disables the installer without changing tools already in the image.
	// WorkspacePackagesNone отключает установщик без изменения программ внутри образа.
	WorkspacePackagesNone = "NONE"
	// WorkspacePackagesMirrors requires explicit indexes and checks artifact hosts on every GET.
	// WorkspacePackagesMirrors требует явных индексов и сверяет адреса архивов на каждом GET.
	WorkspacePackagesMirrors = "MIRRORS"
	// WorkspacePackagesPublic supplies public defaults while respecting the separate web policy.
	// WorkspacePackagesPublic задаёт публичные адреса по умолчанию с учётом отдельной веб-политики.
	WorkspacePackagesPublic = "PUBLIC"
	// PackagePython selects the Python simple repository API and binary wheels.
	// PackagePython выбирает простой API индекса Python и готовые wheel.
	PackagePython = "python"
	// PackageNode selects the npm registry API and prebuilt package archives.
	// PackageNode выбирает API реестра npm и готовые архивы пакетов.
	PackageNode = "node"
)

// RuntimeWorkspacePackages defines public registry bases without embedded credentials or query tokens.
// RuntimeWorkspacePackages задаёт публичные реестры без встроенных реквизитов и токенов в запросе.
type RuntimeWorkspacePackages struct {
	Mode            string   `json:"mode"`
	PythonIndexURL  string   `json:"python_index_url,omitempty"`
	NodeRegistryURL string   `json:"node_registry_url,omitempty"`
	ArtifactDomains []string `json:"artifact_domains,omitempty"`
}

// Valid requires exact HTTPS mirror roots and unique public DNS names, never wildcard patterns.
// Valid требует точных HTTPS-корней зеркал и уникальных публичных имён DNS без шаблонов.
func (p *RuntimeWorkspacePackages) Valid() bool {
	if p == nil {
		return true
	}
	switch p.Mode {
	case WorkspacePackagesNone:
		return p.PythonIndexURL == "" && p.NodeRegistryURL == "" && len(p.ArtifactDomains) == 0
	case WorkspacePackagesMirrors:
		if p.PythonIndexURL == "" && p.NodeRegistryURL == "" {
			return false
		}
	case WorkspacePackagesPublic:
	default:
		return false
	}
	for _, raw := range []string{p.PythonIndexURL, p.NodeRegistryURL} {
		if raw == "" {
			continue
		}
		target, err := ParseRuntimeWebReadURL(raw)
		if err != nil || len(raw) > 512 || strings.ContainsAny(raw, "?%") || target.RawQuery != "" || strings.TrimSuffix(target.String(), "/") != strings.TrimSuffix(raw, "/") || path.Clean(target.Path) != strings.TrimSuffix(target.Path, "/") && target.Path != "/" {
			return false
		}
	}
	if len(p.ArtifactDomains) > 32 {
		return false
	}
	for i, domain := range p.ArtifactDomains {
		if !validRuntimeWebReadHostname(domain) || strings.ToLower(domain) != domain || slices.Contains(p.ArtifactDomains[:i], domain) {
			return false
		}
	}
	return true
}

// normalizedWorkspacePackages detaches and sorts the configuration before computing its digest.
// normalizedWorkspacePackages копирует и сортирует настройки до вычисления дайджеста.
func normalizedWorkspacePackages(p *RuntimeWorkspacePackages, managed bool) (*RuntimeWorkspacePackages, error) {
	if p == nil {
		return nil, nil
	}
	if !managed || !p.Valid() {
		return nil, errors.New("runtime workspace package policy is invalid")
	}
	copyPolicy := *p
	copyPolicy.ArtifactDomains = slices.Clone(p.ArtifactDomains)
	slices.Sort(copyPolicy.ArtifactDomains)
	return &copyPolicy, nil
}

// Index resolves only a configured ecosystem and ensures a single trailing slash for relative links.
// Index разрешает только настроенную экосистему и добавляет конечную косую черту для относительных ссылок.
func (p *RuntimeWorkspacePackages) Index(ecosystem string) string {
	if p == nil || !p.Valid() || p.Mode == WorkspacePackagesNone {
		return ""
	}
	var raw string
	switch ecosystem {
	case PackagePython:
		raw = p.PythonIndexURL
		if raw == "" && p.Mode == WorkspacePackagesPublic {
			return "https://pypi.org/simple/"
		}
	case PackageNode:
		raw = p.NodeRegistryURL
		if raw == "" && p.Mode == WorkspacePackagesPublic {
			return "https://registry.npmjs.org/"
		}
	}
	if raw == "" {
		return ""
	}
	return strings.TrimSuffix(raw, "/") + "/"
}

// RuntimeWorkspacePackageAllowed intersects selected commands, copy rights, index access,
// artifact host eligibility and the ordinary web policy at every redirect and response check.
// RuntimeWorkspacePackageAllowed пересекает разрешения программ, рабочей копии, реестра,
// домена архива и обычной веб-политики на каждом переходе и при проверке ответа.
func RuntimeWorkspacePackageAllowed(input RunnerInput, ecosystem string, target *url.URL) bool {
	p := input.EnvironmentPolicy.Resources.WorkspacePackages
	root, err := ParseRuntimeWebReadURL(p.Index(ecosystem))
	program := "python3"
	if ecosystem == PackageNode {
		program = "npm"
	}
	if err != nil || !RuntimeWebDownloadAvailable(input) || !RuntimeWorkspaceCommandAllowed(input, program) || !RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, root) {
		return false
	}
	if target == nil {
		return true
	}
	return target.Scheme == "https" && RuntimeWebAccessAllowsGET(input.EnvironmentPolicy.Network.WebAccess, target) && (p.Mode == WorkspacePackagesPublic || target.Host == root.Host || slices.Contains(p.ArtifactDomains, target.Host))
}

// WorkspacePackageRoute selects an exact package HTTP representation without allowing
// callers to supply arbitrary headers, authentication or an alternative network path.
// WorkspacePackageRoute выбирает конкретное HTTP-представление пакета без выдачи права
// задавать произвольные заголовки, аутентификацию или другой сетевой маршрут.
func WorkspacePackageRoute(route string) (ecosystem, accept string) {
	switch route {
	case "python-index":
		return PackagePython, "application/vnd.pypi.simple.v1+json, text/html;q=0.2"
	case "node-index":
		return PackageNode, "application/vnd.npm.install-v1+json, application/json;q=0.8"
	case "python-archive":
		return PackagePython, "*/*"
	case "node-archive":
		return PackageNode, "*/*"
	default:
		return "", ""
	}
}
