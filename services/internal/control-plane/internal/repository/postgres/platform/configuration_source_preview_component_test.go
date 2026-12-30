package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// queryGitPackageAudit counts one command on one disposable configuration or connection.
// queryGitPackageAudit считает команды одного вида над тестовой конфигурацией или подключением.
//
//go:embed testdata/sql/git_package_audit.sql
var queryGitPackageAudit string

// testIntegrationGitSourcePreview proves that staged manifest content survives readback without publishing,
// that stale versions and revoked connection pins are denied, and that apply and archive fence the work.
// testIntegrationGitSourcePreview проверяет чтение подготовленного манифеста без публикации, запрет
// устаревших версий и отозванного подключения, а также закрытие работы при применении и архивации.
func testIntegrationGitSourcePreview(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner, worker value.Principal, connection entity.IntegrationConnection, gateway *gitCatalogGateway) {
	t.Helper()
	available := repository.integrationDefinitions["synthetic"]
	read, ok := available.Capability("synthetic.journal.read")
	if !ok {
		t.Fatal("synthetic read capability missing")
	}
	previousDigest := sha256.Sum256(asJSON(available))
	previous := integrationpackage.CatalogEntry{Key: available.Metadata.Key, Version: available.Metadata.Version, Path: "previous/integration.json", SHA256: hex.EncodeToString(previousDigest[:])}
	available.Metadata.Version = "3.1.2"
	available.Spec.Capabilities = []integrationpackage.Capability{read}
	raw := asJSON(available)
	rawDigest := sha256.Sum256(raw)
	commit := strings.Repeat("e", 40)
	if gateway != nil {
		commit = gateway.commit
	}
	draft, err := service.Execute(ctx, command.Command{Kind: command.CreateIntegrationDefinition, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-draft"},
		Payload:  command.ManagedConfigurationInput{Name: "Review source package", ContentFormat: "JSON", Content: string(raw)},
	})
	if err != nil || draft.ManagedConfiguration == nil || draft.ManagedRevision == nil {
		t.Fatalf("create integration draft: %v", err)
	}
	draftRef := draft.ManagedRevision.Ref
	configurationRef := draft.ManagedConfiguration.Ref
	version := draft.ManagedConfiguration.Version
	prepare := command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-prepare", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationGitSourceInput{ConfigurationRef: configurationRef, ConnectionRef: connection.Ref,
			ExpectedConnectionVersion: connection.Version, RepositoryRef: "example/configuration", RefName: commit,
			Path: "integration.json", ContentFormat: "JSON", PreviewOnly: true},
	}
	catalogEntry := integrationpackage.CatalogEntry{Key: "synthetic", Version: available.Metadata.Version, Path: "integration.json", SHA256: hex.EncodeToString(rawDigest[:])}
	if gateway != nil {
		prepare.Payload = gateway.selectVersion(t, ctx, service, owner, worker, prepare.Payload.(command.ManagedConfigurationGitSourceInput), &version, catalogEntry)
	} else {
		prepare.Payload = testCatalogSelection(t, ctx, service, owner, worker, prepare.Payload.(command.ManagedConfigurationGitSourceInput), &version, previous, catalogEntry, raw)
	}
	prepared, err := service.Execute(ctx, prepare)
	if err != nil || prepared.ManagedConfiguration == nil || prepared.ManagedConfiguration.ManagedBy != "UI" ||
		prepared.ManagedConfiguration.GitSource.State != entity.ConfigurationSourceQueued ||
		prepared.ManagedConfiguration.GitSource.PreviewConfigurationVersion != prepared.ManagedConfiguration.Version {
		t.Fatalf("stage review while preserving UI ownership: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.claim"
	work, err := service.ClaimConfigurationSourceWork(ctx, worker, "git-preview", 1)
	if err != nil || len(work) != 1 || !work[0].PreviewOnly || work[0].ConfigurationRef != configurationRef || work[0].RefName != commit {
		t.Fatalf("claim exact preview: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.complete"
	completion := port.ConfigurationSourceCompletion{Lease: work[0].Lease, CommitSHA: commit,
		ContentSHA256: hex.EncodeToString(rawDigest[:]), Content: raw, Ancestry: "INITIAL",
	}
	if gateway != nil {
		completion = gateway.fetch(t, work[0])
	}
	reviewed, err := service.CompleteConfigurationSourceWork(ctx, worker, completion)
	if err != nil || reviewed.State != entity.ConfigurationSourcePreviewReady || reviewed.AcceptedRevisionRef != "" || reviewed.Preview != nil {
		t.Fatalf("stage candidate without publication: %v", err)
	}
	if replay, err := service.CompleteConfigurationSourceWork(ctx, worker, completion); err != nil || replay.Version != reviewed.Version {
		t.Fatalf("preview completion recovery: %v", err)
	}
	observed, revisions, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, configurationRef, query.Page{Size: 20})
	if err != nil || observed.ManagedBy != "UI" || observed.CurrentRevision != nil || len(revisions) != 1 ||
		revisions[0].Ref != draftRef || revisions[0].State != "DRAFT" || observed.GitSource == nil || observed.GitSource.Preview == nil {
		t.Fatalf("read candidate while preserving history and draft: %v", err)
	}
	if observed.GitSource.Catalog == nil || observed.GitSource.Catalog.Ref != prepare.Payload.(command.ManagedConfigurationGitSourceInput).CatalogRef {
		t.Fatal("catalog not retained while reviewing package")
	}
	catalogRef := observed.GitSource.Catalog.Ref
	reader, _ := previewAuthorityActor(t, ctx, repository, service, owner, "index-reader", []string{"organization.view"}, entity.AccessScope{Kind: "ORGANIZATION"})
	assertHidden := func() {
		visible, _, _, _, err := service.ListManagedConfigurationHistory(ctx, reader, configurationRef, query.Page{Size: 20})
		if err != nil || visible.Ref != configurationRef || visible.GitSource != nil {
			t.Fatalf("configuration reader received private source details: %v", err)
		}
	}
	assertHidden()
	preview := observed.GitSource.Preview
	if preview.Ref != work[0].Lease.WorkRef || preview.CommitSHA != commit || preview.RawContentSHA256 != completion.ContentSHA256 ||
		preview.CanonicalContentSHA256 == "" || preview.PackageKey != "synthetic" || preview.PackageVersion != catalogEntry.Version ||
		len(preview.Operations) != 1 || preview.Operations[0].Key != read.Key || preview.Operations[0].Risk != "READ" ||
		preview.Operations[0].ApprovalPolicy != "NONE" || len(preview.RequiredConfigurationFields) != 1 || preview.RequiredConfigurationFields[0] != "journal" {
		t.Fatal("review projection lost immutable provenance or operation scope")
	}
	stale := observed.Version - 1
	apply := command.Command{Kind: command.ApplyIntegrationDefinitionGitSourcePreview, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-stale", ExpectedVersion: &stale},
		Payload:  command.ManagedConfigurationGitSourceInput{ConfigurationRef: configurationRef, PreviewRef: preview.Ref},
	}
	if _, err := service.Execute(ctx, apply); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("apply with stale version = %v", err)
	}
	apply.Mutation = value.Mutation{IdempotencyKey: "git-preview-foreign", ExpectedVersion: &observed.Version}
	apply.Payload = command.ManagedConfigurationGitSourceInput{ConfigurationRef: configurationRef, PreviewRef: "mcswork_foreign_preview"}
	if _, err := service.Execute(ctx, apply); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("apply with foreign ref = %v", err)
	}
	apply.Mutation.IdempotencyKey = "git-preview-apply"
	apply.Payload = command.ManagedConfigurationGitSourceInput{ConfigurationRef: configurationRef, PreviewRef: preview.Ref}
	published, err := service.Execute(ctx, apply)
	if err != nil || published.ManagedConfiguration == nil || published.ManagedConfiguration.ManagedBy != "GIT" ||
		published.ManagedConfiguration.GitSource.State != entity.ConfigurationSourceReady ||
		published.ManagedConfiguration.GitSource.AcceptedCommitSHA != commit ||
		published.ManagedRevision == nil || published.ManagedRevision.State != "PUBLISHED" || published.ManagedRevision.Digest != preview.CanonicalContentSHA256 {
		t.Fatalf("apply exact candidate: %v", err)
	}
	repeated, err := service.Execute(ctx, apply)
	if err != nil || repeated.ManagedRevision == nil || repeated.ManagedRevision.Ref != published.ManagedRevision.Ref {
		t.Fatalf("apply acknowledgement recovery: %v", err)
	}
	observed, revisions, _, _, err = service.ListManagedConfigurationHistory(ctx, owner, configurationRef, query.Page{Size: 20})
	if err != nil || len(revisions) != 2 || observed.CurrentRevision == nil || observed.CurrentRevision.Ref != published.ManagedRevision.Ref ||
		observed.GitSource.Preview != nil || observed.GitSource.Catalog == nil || observed.GitSource.Catalog.Ref != catalogRef || observed.GitSource.PreviewConfigurationVersion != 0 {
		t.Fatalf("published history and consumed preview: %v", err)
	}
	assertHidden()

	connected, definition := bindPublishedGitConsumer(t, ctx, repository, service, owner, published, gateway)
	testPublishedCatalogOffline(t, ctx, repository, service, owner, worker, prepare, catalogRef, published.ManagedRevision.Ref, gateway, func() {
		assertHidden()
		revoked := exerciseGitPackageRead(t, ctx, repository, service, connected, definition, gateway)
		removePublishedGitConsumer(t, ctx, repository, service, owner, revoked, configurationRef)
	})
	if gateway != nil {
		return
	}

	draft, err = service.Execute(ctx, command.Command{Kind: command.CreateIntegrationDefinition, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-archive-draft"},
		Payload:  command.ManagedConfigurationInput{Name: "Abandoned source package", ContentFormat: "JSON", Content: string(raw)},
	})
	if err != nil || draft.ManagedConfiguration == nil {
		t.Fatalf("create archive fixture: %v", err)
	}
	configurationRef = draft.ManagedConfiguration.Ref
	version = draft.ManagedConfiguration.Version
	prepare.Mutation.IdempotencyKey = "git-preview-archive-prepare"
	prepare.Payload = command.ManagedConfigurationGitSourceInput{ConfigurationRef: configurationRef, ConnectionRef: connection.Ref,
		ExpectedConnectionVersion: connection.Version, RepositoryRef: "example/configuration", RefName: commit,
		Path: "integration.json", ContentFormat: "JSON", PreviewOnly: true}
	prepared, err = service.Execute(ctx, prepare)
	if err != nil || prepared.ManagedConfiguration == nil {
		t.Fatalf("prepare candidate to cancel: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.claim"
	work, err = service.ClaimConfigurationSourceWork(ctx, worker, "git-preview-archive", 1)
	if err != nil || len(work) != 1 || work[0].ConfigurationRef != configurationRef {
		t.Fatalf("claim candidate to cancel: %v", err)
	}
	version = prepared.ManagedConfiguration.Version
	archived, err := service.Execute(ctx, command.Command{Kind: command.ArchiveIntegrationDefinitionConfiguration, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-archive", ExpectedVersion: &version},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: configurationRef},
	})
	if err != nil || archived.ManagedConfiguration == nil || !archived.ManagedConfiguration.Archived ||
		archived.ManagedConfiguration.GitSource.State != entity.ConfigurationSourceDetached {
		t.Fatalf("archive fences pending candidate: %v", err)
	}
	completion.Lease = work[0].Lease
	worker.Permission = "platform.configuration-sources.work.complete"
	if _, err := service.CompleteConfigurationSourceWork(ctx, worker, completion); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("completion with archived lease = %v", err)
	}
	var candidates int
	if err := repository.pool.QueryRow(ctx, `SELECT count(*) FROM control_plane.integration_git_source_previews WHERE work_ref = ANY($1)`,
		[]string{preview.Ref, completion.Lease.WorkRef}).Scan(&candidates); err != nil || candidates != 0 {
		t.Fatalf("consumed or archived candidate stored %d rows: %v", candidates, err)
	}

	testIntegrationGitPreviewConnectionRevocation(t, ctx, service, owner, worker, connection, completion)
}

// testPublishedCatalogOffline keeps the index readable across a failed refresh, forbids its reuse as a preview and checks physical deletion at detach.
// testPublishedCatalogOffline проверяет чтение индекса при сбое обновления, запрет установки из истории и удаление индекса при отвязке.
func testPublishedCatalogOffline(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner, worker value.Principal, prepare command.Command, catalogRef, revisionRef string, gateway *gitCatalogGateway, whileOffline func()) {
	t.Helper()
	ref := prepare.Payload.(command.ManagedConfigurationGitSourceInput).ConfigurationRef
	set, _, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, ref, query.Page{Size: 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RefreshIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "refresh-index-offline", ExpectedVersion: &set.Version}, Payload: command.ManagedConfigurationGitSourceInput{ConfigurationRef: ref}}); err != nil {
		t.Fatal(err)
	}
	worker.Permission = "platform.configuration-sources.work.claim"
	work, err := service.ClaimConfigurationSourceWork(ctx, worker, "git-offline", 1)
	if err != nil || len(work) != 1 || work[0].ConfigurationRef != ref || work[0].PreviewOnly {
		t.Fatalf("claim refresh after publication: %v", err)
	}
	if gateway != nil {
		gateway.verifyOffline(t, work[0])
	}
	worker.Permission = "platform.configuration-sources.work.fail"
	if _, err := service.FailConfigurationSourceWork(ctx, worker, work[0].Lease, entity.ConfigurationSourceAccess); err != nil {
		t.Fatal(err)
	}
	set, _, _, _, err = service.ListManagedConfigurationHistory(ctx, owner, ref, query.Page{Size: 20})
	if err != nil || set.CurrentRevision == nil || set.CurrentRevision.Ref != revisionRef || set.GitSource == nil || set.GitSource.State != entity.ConfigurationSourceBlocked ||
		set.GitSource.Catalog == nil || set.GitSource.Catalog.Ref != catalogRef || set.GitSource.Preview != nil {
		t.Fatalf("lost offline catalog or published revision: %v", err)
	}
	prepare.Mutation = value.Mutation{IdempotencyKey: "reject-offline-catalog", ExpectedVersion: &set.Version}
	if _, err := service.Execute(ctx, prepare); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("reused historical index: %v", err)
	}
	whileOffline()
	if _, err := service.Execute(ctx, command.Command{Kind: command.DetachGitManagedConfiguration, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "detach-offline-catalog", ExpectedVersion: &set.Version}, Payload: command.ManagedConfigurationInput{ConfigurationRef: ref}}); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := repository.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM control_plane.integration_git_source_previews WHERE work_ref=$1)`, catalogRef).Scan(&exists); err != nil || exists {
		t.Fatalf("detached source retained catalog: %v", err)
	}
}

// testIntegrationGitPreviewConnectionRevocation disables the originally pinned connection after reviewing
// a manifest, then requires apply to preserve the UI draft and private candidate without publishing.
// testIntegrationGitPreviewConnectionRevocation отключает закреплённое подключение после просмотра
// манифеста и проверяет, что применение сохраняет черновик UI и закрытого кандидата без публикации.
func testIntegrationGitPreviewConnectionRevocation(t *testing.T, ctx context.Context, service *serviceplatform.Service, owner, worker value.Principal, connection entity.IntegrationConnection, completion port.ConfigurationSourceCompletion) {
	t.Helper()
	draft, err := service.Execute(ctx, command.Command{Kind: command.CreateIntegrationDefinition, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-revoked-draft"},
		Payload:  command.ManagedConfigurationInput{Name: "Review with revocable connection", ContentFormat: "JSON", Content: string(completion.Content)},
	})
	if err != nil || draft.ManagedConfiguration == nil {
		t.Fatalf("create revocation fixture: %v", err)
	}
	set := draft.ManagedConfiguration
	prepared, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-revoked-prepare", ExpectedVersion: &set.Version},
		Payload: command.ManagedConfigurationGitSourceInput{ConfigurationRef: set.Ref, ConnectionRef: connection.Ref,
			ExpectedConnectionVersion: connection.Version, RepositoryRef: "example/configuration", RefName: completion.CommitSHA,
			Path: "integration.json", ContentFormat: "JSON", PreviewOnly: true},
	})
	if err != nil || prepared.ManagedConfiguration == nil {
		t.Fatalf("prepare with revocable connection: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.claim"
	work, err := service.ClaimConfigurationSourceWork(ctx, worker, "git-preview-revoked", 1)
	if err != nil || len(work) != 1 || work[0].ConfigurationRef != set.Ref {
		t.Fatalf("claim revocation fixture: %v", err)
	}
	worker.Permission = "platform.configuration-sources.work.complete"
	completion.Lease = work[0].Lease
	reviewed, err := service.CompleteConfigurationSourceWork(ctx, worker, completion)
	if err != nil || reviewed.State != entity.ConfigurationSourcePreviewReady {
		t.Fatalf("complete review before revocation: %v", err)
	}
	disabled, err := service.Execute(ctx, command.Command{Kind: command.SetConnectionEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-disable-source", ExpectedVersion: &connection.Version},
		Payload:  command.ConnectionInput{Ref: connection.Ref, Enabled: false},
	})
	if err != nil || disabled.Connection == nil || disabled.Connection.Enabled {
		t.Fatalf("disable source connection fixture: %v", err)
	}
	observed, revisions, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, set.Ref, query.Page{Size: 20})
	if err != nil || observed.GitSource == nil || observed.GitSource.Preview == nil {
		t.Fatalf("read candidate after revocation: %v", err)
	}
	apply := command.Command{Kind: command.ApplyIntegrationDefinitionGitSourcePreview, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-preview-revoked-apply", ExpectedVersion: &observed.Version},
		Payload:  command.ManagedConfigurationGitSourceInput{ConfigurationRef: set.Ref, PreviewRef: observed.GitSource.Preview.Ref},
	}
	if _, err := service.Execute(ctx, apply); !errors.Is(err, errs.ErrVersionMismatch) {
		t.Fatalf("apply with revoked source = %v", err)
	}
	observed, revisions, _, _, err = service.ListManagedConfigurationHistory(ctx, owner, set.Ref, query.Page{Size: 20})
	if err != nil || observed.ManagedBy != "UI" || observed.CurrentRevision != nil || observed.GitSource.Preview == nil ||
		len(revisions) != 1 || revisions[0].State != "DRAFT" {
		t.Fatalf("denied publication changed owner or draft: %v", err)
	}
}

// bindPublishedGitConsumer replaces a shipped connection definition with the reviewed Git revision.
// bindPublishedGitConsumer заменяет поставленное определение подключения проверенной ревизией Git.
func bindPublishedGitConsumer(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner value.Principal, published command.Result, gateway *gitCatalogGateway) (entity.IntegrationConnection, integrationpackage.Package) {
	t.Helper()
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-reviewed-create"}, Payload: command.ConnectionInput{DefinitionKey: "synthetic", Name: "Reviewed Git consumer", PublicConfiguration: map[string]any{"journal": "reviewed-git"}}})
	if err != nil || created.Connection == nil {
		t.Fatalf("create Git consumer: %v", err)
	}
	ref := created.Connection.Ref
	config, revision := published.ManagedConfiguration, published.ManagedRevision
	impact, err := service.GetManagedConfigurationImpact(ctx, owner, config.Ref, revision.Ref, query.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	bind := command.Command{Kind: command.RebindIntegrationDefinition, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-reviewed-binding", ExpectedVersion: &config.Version}, Payload: command.ManagedConfigurationInput{
			ConfigurationRef: config.Ref, RevisionRef: revision.Ref, ImpactDigest: impact.Digest,
			Consumers: []entity.ManagedConfigurationConsumer{{Kind: "INTEGRATION_CONNECTION", Ref: ref, ExpectedAbsent: true}}}}
	if _, err := service.Execute(ctx, bind); err != nil {
		t.Fatal("bind Git package", err)
	}
	if _, err := service.Execute(ctx, bind); err != nil {
		t.Fatal("recover Git package binding", err)
	}
	if created.Connection.DefinitionDigest == revision.Digest {
		t.Fatal("test did not upgrade a shipped connection")
	}
	return exercisePinnedPackage(t, ctx, repository, service, owner, ref, published, "GIT", gateway)
}

// removePublishedGitConsumer separates suspension from deletion and checks exact audit cardinality.
// removePublishedGitConsumer разделяет приостановку и удаление, затем сверяет число записей аудита.
func removePublishedGitConsumer(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner value.Principal, active entity.IntegrationConnection, configRef string) {
	t.Helper()
	ref := active.Ref
	disabled, err := service.Execute(ctx, command.Command{Kind: command.SetConnectionEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-reviewed-disable", ExpectedVersion: &active.Version}, Payload: command.ConnectionInput{Ref: ref, Enabled: false}})
	if err != nil || disabled.Connection == nil || disabled.Connection.Enabled || disabled.Connection.State != "DISABLED" {
		t.Fatalf("revoke Git consumer: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.TestConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-reviewed-retest", ExpectedVersion: &disabled.Connection.Version}, Payload: command.ConnectionInput{Ref: ref}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("disabled Git consumer must reject new jobs: %v", err)
	}
	remove := command.Command{Kind: command.DeleteConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "git-reviewed-delete", ExpectedVersion: &disabled.Connection.Version}, Payload: command.ConnectionInput{Ref: ref}}
	for range 2 {
		deleted, err := service.Execute(ctx, remove)
		if err != nil || deleted.Connection == nil || deleted.Connection.State != "DELETED" || deleted.Connection.Version != disabled.Connection.Version+1 {
			t.Fatalf("remove disabled Git consumer: %v", err)
		}
	}
	if _, err := service.GetIntegrationConnection(ctx, owner, ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("deleted Git consumer remained visible: %v", err)
	}
	for kind, resource := range map[command.Kind]string{
		command.ApplyIntegrationDefinitionGitSourcePreview: configRef, command.RebindIntegrationDefinition: configRef,
		command.SetConnectionEnabled: ref, command.DeleteConnection: ref,
	} {
		var count int64
		if err := repository.pool.QueryRow(ctx, queryGitPackageAudit, resource, "controlplane."+strings.ToLower(string(kind))).Scan(&count); err != nil || count != 1 {
			t.Fatalf("audit for %s: count %d, error %v", kind, count, err)
		}
	}
}

// testCatalogSelection exercises index-only work, denial of publication, cached readback after
// losing access and manifest digest rejection before the ordinary preview and publication flow.
// testCatalogSelection проверяет отдельную работу индекса, отказ публикации, чтение после
// потери доступа и отбраковку подменённого файла до штатного просмотра и публикации.
func testCatalogSelection(t *testing.T, ctx context.Context, service *serviceplatform.Service, owner, worker value.Principal, input command.ManagedConfigurationGitSourceInput, version *int64, previous, entry integrationpackage.CatalogEntry, manifest []byte) command.ManagedConfigurationGitSourceInput {
	t.Helper()
	request := func(key string, payload command.ManagedConfigurationGitSourceInput, content []byte) entity.ManagedConfigurationGitSource {
		t.Helper()
		prepared, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "catalog-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil || prepared.ManagedConfiguration == nil {
			t.Fatalf("prepare %s: %v", key, err)
		}
		*version = prepared.ManagedConfiguration.Version
		worker.Permission = "platform.configuration-sources.work.claim"
		work, err := service.ClaimConfigurationSourceWork(ctx, worker, "catalog-preview", 1)
		if err != nil || len(work) != 1 || work[0].ConfigurationRef != input.ConfigurationRef || work[0].Path != payload.Path {
			t.Fatalf("claim %s: %v", key, err)
		}
		if content == nil {
			worker.Permission = "platform.configuration-sources.work.fail"
			_, err = service.FailConfigurationSourceWork(ctx, worker, work[0].Lease, entity.ConfigurationSourceAccess)
		} else {
			digest := sha256.Sum256(content)
			worker.Permission = "platform.configuration-sources.work.complete"
			_, err = service.CompleteConfigurationSourceWork(ctx, worker, port.ConfigurationSourceCompletion{
				Lease: work[0].Lease, CommitSHA: payload.RefName, Content: content, ContentSHA256: hex.EncodeToString(digest[:]), Ancestry: "INITIAL",
			})
		}
		if err != nil {
			t.Fatalf("finish %s: %v", key, err)
		}
		read, revisions, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, input.ConfigurationRef, query.Page{Size: 20})
		if err != nil || read.GitSource == nil || read.GitSource.Catalog == nil || read.CurrentRevision != nil || len(revisions) != 1 || read.ManagedBy != "UI" {
			t.Fatalf("read catalog %s: %v", key, err)
		}
		return *read.GitSource
	}
	index := input
	index.Path = integrationpackage.CatalogPath
	raw := asJSON(map[string]any{"schema": integrationpackage.CatalogSchema, "entries": []integrationpackage.CatalogEntry{previous, entry}})
	first := request("first", index, raw)
	if first.State != entity.ConfigurationSourcePreviewReady || first.Preview != nil || len(first.Catalog.Entries) != 2 || first.Catalog.Entries[0] != previous || first.Catalog.Entries[1] != entry {
		t.Fatal("index changed or became executable")
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ApplyIntegrationDefinitionGitSourcePreview, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "catalog-reject-apply", ExpectedVersion: version},
		Payload:  command.ManagedConfigurationGitSourceInput{ConfigurationRef: input.ConfigurationRef, PreviewRef: first.Catalog.Ref}}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("index publication: %v", err)
	}
	failed := request("denied", index, nil)
	if failed.State != entity.ConfigurationSourceBlocked || failed.Catalog.Ref != first.Catalog.Ref || failed.Preview != nil {
		t.Fatal("failed refresh replaced index")
	}
	blocked := input
	blocked.CatalogRef = first.Catalog.Ref
	if _, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "catalog-denied-selection", ExpectedVersion: version}, Payload: blocked}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("selection from a blocked catalog: %v", err)
	}
	direct := input
	direct.Path = "standalone.json"
	changed, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "replace-catalog-source", ExpectedVersion: version}, Payload: direct})
	if err != nil || changed.ManagedConfiguration == nil {
		t.Fatalf("switch to a direct file: %v", err)
	}
	*version = changed.ManagedConfiguration.Version
	replaced, _, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, input.ConfigurationRef, query.Page{Size: 20})
	if err != nil || replaced.GitSource == nil || replaced.GitSource.Path != direct.Path || replaced.GitSource.Catalog != nil {
		t.Fatalf("previous index visible after switching sources: %v", err)
	}
	fresh := request("refresh", index, raw)
	input.CatalogRef = first.Catalog.Ref
	if _, err := service.Execute(ctx, command.Command{Kind: command.ConfigureIntegrationDefinitionGitSource, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "catalog-stale", ExpectedVersion: version}, Payload: input}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("stale index: %v", err)
	}
	input.CatalogRef = fresh.Catalog.Ref
	invalid := request("substitution", input, append([]byte(" "), manifest...))
	if invalid.State != entity.ConfigurationSourceBlocked || invalid.Preview != nil || invalid.FailureCode != entity.ConfigurationSourceContent {
		t.Fatal("substituted package became selectable")
	}
	incompatible := []byte(strings.Replace(string(manifest), integrationpackage.APIVersion, "integrations.kodex.io/v99", 1))
	digest := sha256.Sum256(incompatible)
	unsupported := entry
	unsupported.SHA256 = hex.EncodeToString(digest[:])
	rawUnsupported := asJSON(map[string]any{"schema": integrationpackage.CatalogSchema, "entries": []integrationpackage.CatalogEntry{unsupported}})
	input.CatalogRef = request("unsupported-index", index, rawUnsupported).Catalog.Ref
	invalid = request("unsupported", input, incompatible)
	if invalid.State != entity.ConfigurationSourceBlocked || invalid.Preview != nil || invalid.FailureCode != entity.ConfigurationSourceContent {
		t.Fatal("index digest authorized an incompatible contract")
	}
	input.CatalogRef = request("again", index, raw).Catalog.Ref
	return input
}
