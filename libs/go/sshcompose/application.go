package sshcompose

import (
	"bytes"
	"encoding/json"
	"strings"
)

// ApplicationProtocol selects an off-host image build and an admitted OCI transfer.
// ApplicationProtocol выбирает сборку вне сервера назначения и передачу допущенного OCI.
const ApplicationProtocol = 2

// ApplicationTarget is a stable target profile, independent of any proposed release digest.
// ApplicationTarget задаёт постоянный профиль цели, независимый от дайджеста будущего выпуска.
const ApplicationTarget = "APPLICATION"

// ApplicationPlatform limits the first delivery profile to a single native Linux architecture.
// ApplicationPlatform ограничивает первый профиль поставки одной архитектурой Linux.
const ApplicationPlatform = "linux/amd64"

// ApplicationService describes the only mutable runtime options of an off-host build.
// The repository cannot set an image, host path, startup command or registry.
// ApplicationService описывает единственные изменяемые параметры запуска после отдельной сборки.
// Репозиторий не назначает образ, путь на сервере, команду запуска или реестр.
type ApplicationService struct {
	ContainerPort int    `json:"containerPort"`
	HealthPath    string `json:"healthPath"`
}

// manifest binds process execution to the statically linked entry point installed by the builder.
// manifest закрепляет запуск статически собранного исполняемого файла, установленного сборщиком.
func (service ApplicationService) manifest() Manifest {
	return Manifest{Command: []string{"/app/server"}, ContainerPort: service.ContainerPort, HealthPath: service.HealthPath}
}

// Validate excludes absolute URLs, query strings and path traversal from the local health check.
// Validate исключает полные URL, строки запроса и обход пути из локальной проверки готовности.
func (service ApplicationService) Validate() error {
	if strings.HasPrefix(service.HealthPath, "//") || strings.ContainsAny(service.HealthPath, "% \t") {
		return ErrorInvalid
	}
	return service.manifest().validateService()
}

// ApplicationSource validates all Git object identities before exposing the build context.
// A repository cannot provide a Dockerfile frontend, context exclusions or workspace replacement.
// ApplicationSource проверяет идентичность всех объектов Git до выдачи контекста сборки.
// Репозиторий не может подменить frontend Dockerfile, исключения контекста или рабочую область.
func (bundle Bundle) ApplicationSource() ([]byte, ApplicationService, error) {
	raw, manifest, err := bundle.canonical(ApplicationProtocol)
	if err != nil {
		return nil, ApplicationService{}, ErrorInvalid
	}
	module := false
	for _, file := range bundle.Files {
		switch file.Path {
		case "go.mod":
			module = true
		case ".dockerignore", "Dockerfile.dockerignore", "go.work", "go.work.sum":
			return nil, ApplicationService{}, ErrorInvalid
		}
	}
	if !module {
		return nil, ApplicationService{}, ErrorInvalid
	}
	return raw, ApplicationService{ContainerPort: manifest.ContainerPort, HealthPath: manifest.HealthPath}, nil
}

// OpenApplicationSource accepts one canonical owner snapshot matching the protected merge pins.
// OpenApplicationSource принимает канонический снимок владельца с закреплёнными параметрами слияния.
func OpenApplicationSource(raw []byte, repository, mergedSHA string) (Bundle, ApplicationService, error) {
	var bundle Bundle
	if Decode(raw, &bundle, MaximumBundleBytes) != nil || bundle.Repository != repository || bundle.MergedSHA != mergedSHA {
		return Bundle{}, ApplicationService{}, ErrorInvalid
	}
	encoded, service, err := bundle.ApplicationSource()
	if err != nil || !bytes.Equal(raw, encoded) {
		return Bundle{}, ApplicationService{}, ErrorInvalid
	}
	return bundle, service, nil
}

// ApplicationRecipe builds the module root without network, secrets or repository-supplied scripts.
// The owner pins a trusted toolchain with an offline module cache. Only the executable is exported.
// ApplicationRecipe собирает корневой модуль без сети, секретов и сценариев из репозитория.
// Владелец закрепляет доверенные инструменты с автономным кешем модулей. В образ входит только программа.
func ApplicationRecipe(builder string) ([]byte, error) {
	if !imagePattern.MatchString(builder) || strings.Contains(builder, "..") || strings.Contains(builder, "//") {
		return nil, ErrorInvalid
	}
	return []byte("FROM " + builder + " AS build\n" +
		"WORKDIR /workspace\nCOPY . .\n" +
		"RUN --network=none GOTOOLCHAIN=local GOWORK=off GOPROXY=off CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/server .\n" +
		"FROM scratch\nCOPY --from=build /out/server /app/server\n" +
		"WORKDIR /app\nCMD [\"/app/server\"]\n"), nil
}

// ApplicationInput commits source, recipe, target and the origin of the employee authority.
// ApplicationInput закрепляет исходники, рецепт, цель и происхождение полномочий сотрудника.
type ApplicationInput struct {
	ProjectRef    string             `json:"projectRef"`
	TargetRef     string             `json:"targetRef"`
	RootRunRef    string             `json:"rootRunRef"`
	RevisionID    string             `json:"revisionId"`
	MergeRef      string             `json:"mergeRef"`
	Repository    string             `json:"repository"`
	MergedSHA     string             `json:"mergedSha"`
	TreeSHA       string             `json:"treeSha"`
	SourceSHA256  string             `json:"sourceSha256"`
	RecipeSHA256  string             `json:"recipeSha256"`
	Platform      string             `json:"platform"`
	Service       ApplicationService `json:"service"`
	BuilderImage  string             `json:"builderImage"`
	PolicySHA256  string             `json:"policySha256"`
	PolicyVersion int64              `json:"policyVersion"`
	InputSHA256   string             `json:"inputSha256,omitempty"`
}

// NewApplicationInput derives the only accepted build identity from the server snapshot and exact bytes.
// NewApplicationInput выводит единственную допустимую привязку сборки из снимка сервера и точных байтов.
func NewApplicationInput(snapshot Snapshot, raw []byte, builder, policy string, revision int64) (ApplicationInput, error) {
	if snapshot.Version != ApplicationProtocol || snapshot.Target.RuntimeImage != ApplicationTarget || snapshot.Source == nil ||
		!refPattern.MatchString(snapshot.RootRunRef) || !refPattern.MatchString(snapshot.MergeInvocationRef) ||
		!refPattern.MatchString(snapshot.OriginRuntimeRevisionID) || !refPattern.MatchString(snapshot.Target.ProjectRef) ||
		!refPattern.MatchString(snapshot.Target.Ref) || revision < 1 || !digestPattern.MatchString(policy) {
		return ApplicationInput{}, ErrorInvalid
	}
	bundle, service, err := OpenApplicationSource(raw, snapshot.Target.Repository, snapshot.MergedSHA)
	if err != nil {
		return ApplicationInput{}, ErrorInvalid
	}
	recipe, err := ApplicationRecipe(builder)
	if err != nil {
		return ApplicationInput{}, ErrorInvalid
	}
	input := ApplicationInput{ProjectRef: snapshot.Target.ProjectRef, TargetRef: snapshot.Target.Ref, RootRunRef: snapshot.RootRunRef,
		RevisionID: snapshot.OriginRuntimeRevisionID, MergeRef: snapshot.MergeInvocationRef, Repository: bundle.Repository,
		MergedSHA: bundle.MergedSHA, TreeSHA: bundle.TreeSHA, SourceSHA256: Digest(raw), RecipeSHA256: Digest(recipe),
		Platform: ApplicationPlatform, Service: service, BuilderImage: builder, PolicySHA256: policy, PolicyVersion: revision}
	encoded, err := json.Marshal(input)
	if err != nil {
		return ApplicationInput{}, ErrorInvalid
	}
	input.InputSHA256 = Digest(encoded)
	return input, nil
}
