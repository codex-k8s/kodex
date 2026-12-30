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
	StagingRepository  string             `json:"stagingRepository"`
	PromotedRepository string             `json:"promotedRepository"`
	SignerSHA256       string             `json:"signerSha256"`
	ProjectRef         string             `json:"projectRef"`
	TargetRef          string             `json:"targetRef"`
	RootRunRef         string             `json:"rootRunRef"`
	RevisionID         string             `json:"revisionId"`
	MergeRef           string             `json:"mergeRef"`
	Repository         string             `json:"repository"`
	MergedSHA          string             `json:"mergedSha"`
	TreeSHA            string             `json:"treeSha"`
	SourceSHA256       string             `json:"sourceSha256"`
	RecipeSHA256       string             `json:"recipeSha256"`
	Platform           string             `json:"platform"`
	Service            ApplicationService `json:"service"`
	BuilderImage       string             `json:"builderImage"`
	PolicySHA256       string             `json:"policySha256"`
	PolicyVersion      int64              `json:"policyVersion"`
	InputSHA256        string             `json:"inputSha256,omitempty"`
}

// NewApplicationInput derives the only accepted build identity from the server snapshot and exact bytes.
// NewApplicationInput выводит единственную допустимую привязку сборки из снимка сервера и точных байтов.
func NewApplicationInput(snapshot Snapshot, raw []byte, builder, policy string, revision int64, staging, promoted, signer string) (ApplicationInput, error) {
	if snapshot.Version != ApplicationProtocol || snapshot.Target.RuntimeImage != ApplicationTarget || snapshot.Source == nil ||
		!refPattern.MatchString(snapshot.RootRunRef) || !refPattern.MatchString(snapshot.MergeInvocationRef) ||
		!refPattern.MatchString(snapshot.OriginRuntimeRevisionID) || !refPattern.MatchString(snapshot.Target.ProjectRef) ||
		!refPattern.MatchString(snapshot.Target.Ref) || revision < 1 || !digestPattern.MatchString(policy) ||
		!digestPattern.MatchString(signer) || staging == promoted || !imagePattern.MatchString(staging+"@sha256:"+policy) || !imagePattern.MatchString(promoted+"@sha256:"+policy) {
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
	input := ApplicationInput{StagingRepository: staging, PromotedRepository: promoted, SignerSHA256: signer, ProjectRef: snapshot.Target.ProjectRef, TargetRef: snapshot.Target.Ref, RootRunRef: snapshot.RootRunRef,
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

// ApplicationAdmission is the closed, signed statement shared by verifier, owner and promotion.
// ApplicationAdmission задаёт подписываемые поля, общие для проверки, владельца и продвижения.
type ApplicationAdmission struct {
	ReleaseRef          string `json:"releaseRef"`
	InputSHA256         string `json:"inputSha256"`
	ManifestDigest      string `json:"manifestDigest"`
	Platform            string `json:"platform"`
	ProvenanceSHA256    string `json:"provenanceSha256"`
	SBOMSHA256          string `json:"sbomSha256"`
	VulnerabilitySHA256 string `json:"vulnerabilitySha256"`
	PolicyRevision      int64  `json:"policyRevision"`
	PolicySHA256        string `json:"policySha256"`
	SignatureIdentity   string `json:"signatureIdentity"`
	Verdict             string `json:"verdict"`
}

// Canonical returns deterministic statement bytes only for a complete application verdict.
// Canonical возвращает детерминированные байты заключения только при полном наборе доказательств.
func (a ApplicationAdmission) Canonical() ([]byte, error) {
	if !refPattern.MatchString(a.ReleaseRef) || a.Platform != ApplicationPlatform || !strings.HasPrefix(a.ManifestDigest, "sha256:") ||
		a.PolicyRevision < 1 || (a.Verdict != "SUCCEEDED" && a.Verdict != "REJECTED") {
		return nil, ErrorInvalid
	}
	for _, digest := range []string{a.InputSHA256, strings.TrimPrefix(a.ManifestDigest, "sha256:"), a.ProvenanceSHA256, a.SBOMSHA256, a.VulnerabilitySHA256, a.PolicySHA256, a.SignatureIdentity} {
		if !digestPattern.MatchString(digest) {
			return nil, ErrorInvalid
		}
	}
	return json.Marshal(a)
}

// Protocol selects a wire version from the immutable, owner-derived target profile.
// Protocol выбирает версию протокола по неизменяемому профилю цели, закреплённому владельцем.
func (target Target) Protocol() int {
	if target.RuntimeImage == ApplicationTarget {
		return ApplicationProtocol
	}
	return ProtocolVersion
}

// SSHCommand is the exact original command expected by the target's forced command.
// SSHCommand задаёт единственную исходную команду для принудительного обработчика цели.
func (target Target) SSHCommand() string {
	if target.Protocol() == ApplicationProtocol {
		return "kodex-ssh-compose-v2"
	}
	return "kodex-ssh-compose-v1"
}

// ApplicationDeployment binds the service configuration and published image to a signed permit.
// ApplicationDeployment закрепляет параметры сервиса и опубликованный образ в подписанном разрешении.
type ApplicationDeployment struct {
	Service         ApplicationService `json:"service"`
	ManifestDigest  string             `json:"manifestDigest"`
	AdmissionSHA256 string             `json:"admissionSha256"`
	InputSHA256     string             `json:"inputSha256"`
}

// Validate rejects mutable tags and incomplete admission evidence at both ends of a transfer.
// Validate отклоняет изменяемые метки и неполное доказательство допуска на обоих концах передачи.
func (a ApplicationDeployment) Validate() error {
	if !strings.HasPrefix(a.ManifestDigest, "sha256:") || !digestPattern.MatchString(strings.TrimPrefix(a.ManifestDigest, "sha256:")) ||
		!digestPattern.MatchString(a.InputSHA256) || !digestPattern.MatchString(a.AdmissionSHA256) || a.Service.Validate() != nil {
		return ErrorInvalid
	}
	return nil
}

// LocalImage derives a deterministic private tag without contacting a registry on the target.
// LocalImage выводит детерминированную локальную метку без обращения к реестру с сервера назначения.
func (a ApplicationDeployment) LocalImage() string {
	return "kodex.local/application:" + strings.TrimPrefix(a.ManifestDigest, "sha256:")
}

// DeployedDigest returns only a valid manifest digest for the selected target protocol.
// DeployedDigest возвращает только допустимый дайджест манифеста для протокола цели.
func (snapshot Snapshot) DeployedDigest() string {
	if snapshot.Target.Protocol() == ApplicationProtocol {
		if snapshot.Application == nil || snapshot.Application.Validate() != nil {
			return ""
		}
		return snapshot.Application.ManifestDigest
	}
	if snapshot.Application != nil || !imagePattern.MatchString(snapshot.Target.RuntimeImage) {
		return ""
	}
	_, digest, _ := strings.Cut(snapshot.Target.RuntimeImage, "@")
	return digest
}

// MatchesTarget rejects mixed protocols and requires the precise local image identity.
// MatchesTarget отклоняет смешение протоколов и требует точного локального имени образа.
func (receipt Receipt) MatchesTarget(target Target) bool {
	return receipt.Version == target.Protocol() && receipt.validVersion() && receipt.TargetRef == target.Ref && receipt.ProjectRef == target.ProjectRef &&
		(receipt.Version == ApplicationProtocol || receipt.Image == target.RuntimeImage)
}

// MatchesSnapshot compares all immutable deployment pins including the signed application admission.
// MatchesSnapshot сверяет все неизменяемые параметры выкладки, включая подписанный допуск приложения.
func (receipt Receipt) MatchesSnapshot(snapshot Snapshot) bool {
	return receipt.MatchesTarget(snapshot.Target) && receipt.matchesProfile(Permit{Version: snapshot.Target.Protocol(), Application: snapshot.Application}) &&
		receipt.DeploymentRef == snapshot.DeploymentRef && receipt.EffectKey == snapshot.DeploymentEffectKey && receipt.InputDigest == snapshot.DeploymentInputDigest &&
		receipt.MergedSHA == snapshot.MergedSHA && receipt.TreeSHA == snapshot.TreeSHA && receipt.BundleSHA256 == snapshot.BundleSHA256
}

// ApplicationSummary is the bounded output shared by the gateway and the owner completion check.
// ApplicationSummary задаёт ограниченный результат, общий для шлюза и проверки завершения у владельца.
type ApplicationSummary struct {
	ReleaseRef      string `json:"release_ref"`
	State           string `json:"state"`
	TargetRef       string `json:"target_ref"`
	MergedSHA       string `json:"merged_sha"`
	TreeSHA         string `json:"tree_sha"`
	BundleSHA256    string `json:"bundle_sha256"`
	RecipeSHA256    string `json:"recipe_sha256"`
	ImageDigest     string `json:"image_digest,omitempty"`
	AdmissionSHA256 string `json:"admission_sha256,omitempty"`
}
