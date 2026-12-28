package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	broker "github.com/codex-k8s/kodex/libs/go/secretbrokerapi/gen/secretbroker/v1"
	"github.com/codex-k8s/kodex/services/internal/secret-broker/internal/integration/stagingcrypto"
	"github.com/codex-k8s/kodex/services/internal/secret-broker/internal/integration/stagingguard"
	store "github.com/codex-k8s/kodex/services/internal/secret-broker/internal/kubernetes"
	"github.com/codex-k8s/kodex/services/internal/secret-broker/internal/observability"
	transport "github.com/codex-k8s/kodex/services/internal/secret-broker/internal/transport/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// composedDraftOwner replaces PostgreSQL/authority with a programmable generated-client port while real
// AEAD/keyring/Kubernetes adapters/casters execute against synthetic storage; it is not a durable owner.
// composedDraftOwner заменяет PostgreSQL/authority programmable generated-client port, пока реальные
// AEAD/keyring/Kubernetes adapters/casters работают с synthetic storage; durable owner не является.
type composedDraftOwner struct {
	cp.RuntimeSecretDraftWorkServiceClient
	t            *testing.T
	work         *cp.RuntimeSecretDraftWork
	recoveryErr  error
	materialized *cp.RuntimeSecretMaterialization
	recoveryWork *cp.RuntimeSecretDraftWork
	recovered    int
}

// CheckRuntimeSecretDraftWorkReadiness returns fixed synthetic readiness without checking a database or
// transport identity.
// CheckRuntimeSecretDraftWorkReadiness возвращает fixed synthetic readiness без проверки database и
// transport identity.
func (owner *composedDraftOwner) CheckRuntimeSecretDraftWorkReadiness(context.Context, *cp.CheckRuntimeSecretDraftWorkReadinessRequest, ...grpc.CallOption) (*cp.CheckRuntimeSecretDraftWorkReadinessResponse, error) {
	return &cp.CheckRuntimeSecretDraftWorkReadinessResponse{Ready: true}, nil
}

// ListRuntimeSecretDraftRecoveryWork returns a cloned configured recovery item or empty page with the
// configured error; no authoritative pagination is implemented.
// ListRuntimeSecretDraftRecoveryWork возвращает копию настроенного recovery item либо пустую страницу с
// настроенной ошибкой; authoritative pagination не реализует.
func (owner *composedDraftOwner) ListRuntimeSecretDraftRecoveryWork(context.Context, *cp.ListRuntimeSecretDraftRecoveryWorkRequest, ...grpc.CallOption) (*cp.ListRuntimeSecretDraftRecoveryWorkResponse, error) {
	if owner.recoveryWork != nil {
		return &cp.ListRuntimeSecretDraftRecoveryWorkResponse{Operations: []*cp.RuntimeSecretDraftWork{proto.Clone(owner.recoveryWork).(*cp.RuntimeSecretDraftWork)}}, owner.recoveryErr
	}
	return &cp.ListRuntimeSecretDraftRecoveryWorkResponse{}, owner.recoveryErr
}

// RecoverRuntimeSecretDraftMaterialization asserts exact operation/claim/encrypted/runtime inputs, counts
// the call and returns KEEP/COMPLETED without performing a real owner transaction.
// RecoverRuntimeSecretDraftMaterialization проверяет exact operation/claim/encrypted/runtime inputs,
// учитывает вызов и возвращает KEEP/COMPLETED без реальной owner transaction.
func (owner *composedDraftOwner) RecoverRuntimeSecretDraftMaterialization(_ context.Context, request *cp.RecoverRuntimeSecretDraftMaterializationRequest, _ ...grpc.CallOption) (*cp.RecoverRuntimeSecretDraftMaterializationResponse, error) {
	w := owner.recoveryWork
	if w == nil || request.GetOperationRef() != w.GetOperationRef() || request.GetClaimGeneration() != w.GetClaimGeneration() || request.GetClaimantId() != w.GetClaimantId() ||
		!proto.Equal(request.GetEncrypted(), w.GetEncrypted()) || !proto.Equal(request.GetMaterialization(), owner.materialized) {
		owner.t.Fatal("recovery lost exact immutable scoped effects")
	}
	owner.recovered++
	return &cp.RecoverRuntimeSecretDraftMaterializationResponse{Draft: proto.Clone(w.Draft).(*cp.RuntimeSecretDraft),
		OperationState:        cp.RuntimeSecretOperationState_RUNTIME_SECRET_OPERATION_STATE_COMPLETED,
		EncryptedAction:       cp.RuntimeSecretRecoveryAction_RUNTIME_SECRET_RECOVERY_ACTION_KEEP,
		MaterializationAction: cp.RuntimeSecretRecoveryAction_RUNTIME_SECRET_RECOVERY_ACTION_KEEP}, nil
}

// ConsumeRuntimeSecretDraftOperation asserts the configured claimant and synthetic grant, then returns
// cloned work rather than consuming durable authority.
// ConsumeRuntimeSecretDraftOperation сверяет настроенный claimant и synthetic grant, затем возвращает
// копию work вместо потребления durable authority.
func (owner *composedDraftOwner) ConsumeRuntimeSecretDraftOperation(_ context.Context, request *cp.ConsumeRuntimeSecretDraftOperationRequest, _ ...grpc.CallOption) (*cp.ConsumeRuntimeSecretDraftOperationResponse, error) {
	if request.GetClaimantId() != owner.work.ClaimantId || request.GetOperationGrant() != "synthetic-grant" {
		owner.t.Fatal("composition lost operation grant or claimant")
	}
	return &cp.ConsumeRuntimeSecretDraftOperationResponse{Work: proto.Clone(owner.work).(*cp.RuntimeSecretDraftWork)}, nil
}

// CompleteRuntimeSecretDraftOperation verifies claim/effect pins, clones and advances synthetic draft
// state for each kind and captures publication metadata without a display hint; this mutation models owner
// replies, not actual persistence.
// CompleteRuntimeSecretDraftOperation проверяет claim/effect pins, копирует и переводит synthetic draft
// state по kind, сохраняет publication metadata без display hint; mutation моделирует owner replies, не
// реальное persistence.
func (owner *composedDraftOwner) CompleteRuntimeSecretDraftOperation(_ context.Context, request *cp.CompleteRuntimeSecretDraftOperationRequest, _ ...grpc.CallOption) (*cp.CompleteRuntimeSecretDraftOperationResponse, error) {
	w := owner.work
	if request.GetOperationRef() != w.OperationRef || request.GetClaimantId() != w.ClaimantId || request.GetClaimGeneration() != w.ClaimGeneration {
		owner.t.Fatal("composition lost completion fence")
	}
	if request.GetEncrypted() == nil {
		owner.t.Fatal("composition omitted encrypted descriptor")
	}
	w.Encrypted = proto.Clone(request.Encrypted).(*cp.RuntimeSecretDraftEncryptedDescriptor)
	d := proto.Clone(w.Draft).(*cp.RuntimeSecretDraft)
	d.Version++
	result := &cp.CompleteRuntimeSecretDraftOperationResponse{Draft: d}
	switch w.Kind {
	case cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_SAVE:
		d.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_DRAFT
	case cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_VALIDATE:
		d.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_VALID
	case cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_PUBLISH:
		if request.GetMaterialization() == nil || request.GetMaterialization().GetDisplayHint() != nil {
			owner.t.Fatal("composition omitted materialization or exposed a value hint")
		}
		owner.materialized = proto.Clone(request.Materialization).(*cp.RuntimeSecretMaterialization)
		d.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_PUBLISHED
		d.SecretVersion++
		d.PublishedRevision = w.TargetRevision
		result.Secret = &cp.RuntimeSecret{Ref: d.SecretRef, ScopeKind: d.ScopeKind, OrganizationRef: d.OrganizationRef, ProjectRef: d.ProjectRef, Name: d.Name, ValueType: d.ValueType,
			Version: d.SecretVersion, CurrentRevision: w.TargetRevision, State: "ACTIVE", CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	case cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_DISCARD:
		d.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_DISCARDED
	default:
		owner.t.Fatal("unexpected operation")
	}
	w.Draft = proto.Clone(d).(*cp.RuntimeSecretDraft)
	return result, nil
}

// composedDraftKubernetes creates a fake genesis guard and reactors assigning Secret UID/RV and
// CAS-checking guard updates; it mimics selected API semantics without claiming a full Kubernetes server.
// composedDraftKubernetes создаёт fake genesis guard и reactors для Secret UID/RV и CAS-проверки guard
// updates; моделирует отдельные API semantics, не полный Kubernetes server.
func composedDraftKubernetes(t *testing.T, namespace, guardName string) *fake.Clientset {
	t.Helper()
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: guardName, Namespace: namespace,
		UID: "guard-uid", ResourceVersion: "1", Labels: map[string]string{stagingguard.OwnerLabel: stagingguard.OwnerValue,
			stagingguard.PurposeLabel: stagingguard.PurposeValue}}, Data: map[string]string{stagingguard.StateKey: `{"v":1,"manifest":null,"uses":[]}`}})
	var version atomic.Int64
	version.Store(100)
	client.PrependReactor("create", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		object := action.(k8stesting.CreateAction).GetObject().(*corev1.Secret).DeepCopy()
		object.UID = types.UID("uid-" + object.Name)
		object.ResourceVersion = strconv.FormatInt(version.Add(1), 10)
		err := client.Tracker().Create(corev1.SchemeGroupVersion.WithResource("secrets"), object, object.Namespace)
		return true, object, err
	})
	client.PrependReactor("update", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		next := action.(k8stesting.UpdateAction).GetObject().(*corev1.ConfigMap).DeepCopy()
		resource := corev1.SchemeGroupVersion.WithResource("configmaps")
		old, err := client.Tracker().Get(resource, next.Namespace, next.Name)
		if err != nil {
			return true, nil, err
		}
		previous := old.(*corev1.ConfigMap)
		if next.UID != previous.UID || next.ResourceVersion != previous.ResourceVersion {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, next.Name, errors.New("fixture conflict"))
		}
		next.ResourceVersion = strconv.FormatInt(version.Add(1), 10)
		err = client.Tracker().Update(resource, next, next.Namespace)
		return true, next, err
	})
	return client
}

// TestSecretDraftCompositionEncryptedLifecycleAndReadiness runs the same real adapter/domain/transport
// composition for PROJECT and ORGANIZATION with synthetic owner/storage and no external model.
// TestSecretDraftCompositionEncryptedLifecycleAndReadiness запускает одинаковую реальную
// adapter/domain/transport composition для PROJECT и ORGANIZATION с synthetic owner/storage без внешней
// модели.
func TestSecretDraftCompositionEncryptedLifecycleAndReadiness(t *testing.T) {
	for _, scope := range []cp.RuntimeResourceScopeKind{cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_PROJECT, cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_ORGANIZATION} {
		t.Run(scope.String(), func(t *testing.T) { testScopedSecretDraftComposition(t, scope, false) })
		t.Run(scope.String()+"/rotate", func(t *testing.T) { testScopedSecretDraftComposition(t, scope, true) })
	}
}

// testScopedSecretDraftComposition exercises recovery readiness, SAVE clearing/encrypted staging,
// VALIDATE/PUBLISH, foreign recovery refusal, exact KEEP projection consumption and a later discarded
// draft without changing the published source; owner authority remains stubbed.
// testScopedSecretDraftComposition проверяет recovery readiness, SAVE clearing/encrypted staging,
// VALIDATE/PUBLISH, foreign recovery refusal, exact KEEP projection consumption и последующий discarded
// draft без изменения published source; owner authority остаётся подменённой.
// Rotation leaves one replica on the old file while a second reads the first draft and encrypts the next.
// При ротации одна реплика сохраняет прежний файл, вторая читает первый черновик и шифрует следующий.
func testScopedSecretDraftComposition(t *testing.T, scope cp.RuntimeResourceScopeKind, rotate bool) {
	ctx := context.Background()
	// stagedNamespace, runtimeNamespace and guardName pin separate fake storage scopes and the exact durable-guard name.
	// stagedNamespace, runtimeNamespace и guardName закрепляют разные fake storage scopes и exact durable-guard name.
	const stagedNamespace, runtimeNamespace, guardName = "kodex-secret-drafts", "kodex-runtime", "secret-broker-draft-key-guard"
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	keyring := filepath.Join(directory, "keyring.json")
	if err := stagingcrypto.GenerateFile(keyring); err != nil {
		t.Fatal(err)
	}
	client := composedDraftKubernetes(t, stagedNamespace, guardName)
	runtimeStore, err := store.New(client, runtimeNamespace)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	fixture := []byte("synthetic composition value")
	digest := sha256.Sum256(fixture)
	refDigest := sha256.Sum256([]byte("draft_composition"))
	owner := &composedDraftOwner{t: t, work: &cp.RuntimeSecretDraftWork{
		OperationRef: "operation_save", Kind: cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_SAVE,
		Draft: &cp.RuntimeSecretDraft{Ref: "draft_composition", ScopeKind: cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_PROJECT, OrganizationRef: "org_fixture", ProjectRef: "project_composition", SecretRef: "sec_fixture01", Name: "SYNTHETIC_KEY",
			Version: 1, Generation: 1, SecretVersion: 1, ValueType: cp.RuntimeSecretValueType_RUNTIME_SECRET_VALUE_TYPE_STRING,
			State:     cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_PREPARING,
			CreatedAt: timestamppb.New(now), UpdatedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now.Add(time.Hour))},
		ExpectedContentSha256: hex.EncodeToString(digest[:]), Namespace: runtimeNamespace, StagedNamespace: stagedNamespace,
		StagedSecretName: "runtime-secret-draft-" + hex.EncodeToString(refDigest[:16]), StagedSecretKey: "ciphertext",
		ClaimantId: "pod_composition", ClaimGeneration: 1, LeaseDeadline: timestamppb.New(now.Add(time.Minute)), ExpiresAt: timestamppb.New(now.Add(2 * time.Minute)),
	}}
	owner.work.Draft.ScopeKind = scope
	if scope == cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_ORGANIZATION {
		owner.work.Draft.ProjectRef = ""
	}
	config := Config{ClaimantID: "pod_composition", MaximumSecretBytes: 1024, RuntimeNamespace: runtimeNamespace,
		DraftNamespace: stagedNamespace, DraftKeyGuardName: guardName, DraftKeyringFile: keyring}
	service, err := composeSecretDrafts(config, owner, runtimeStore, observability.NewSecretDrafts(), client)
	if err != nil {
		t.Fatal(err)
	}
	server := &transport.Server{}
	transport.WithDraftCommands(service)(server)
	if _, err := server.CheckSecretDraftReadiness(ctx, nil); status.Code(err) != codes.Unavailable {
		t.Fatal("startup skipped recovery barrier")
	}
	if err := service.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if ready, err := server.CheckSecretDraftReadiness(ctx, nil); err != nil || !ready.GetReady() {
		t.Fatal("composed service did not become ready")
	}
	request := &broker.SaveSecretDraftRequest{OperationGrant: "synthetic-grant", Value: bytes.Clone(fixture)}
	saved, err := server.SaveSecretDraft(ctx, request)
	if err != nil || saved.GetDraft().GetSecretVersion() != 1 {
		t.Fatalf("save failed: %v", err)
	}
	if saved.GetDraft().GetScopeKind().String() != scope.String() || saved.GetDraft().GetOrganizationRef() != owner.work.Draft.OrganizationRef || saved.GetDraft().GetProjectRef() != owner.work.Draft.ProjectRef {
		t.Fatal("secure form response lost canonical owner scope")
	}
	if !bytes.Equal(request.Value, make([]byte, len(request.Value))) {
		t.Fatal("save retained request plaintext")
	}
	staged, err := client.CoreV1().Secrets(stagedNamespace).Get(ctx, owner.work.StagedSecretName, metav1.GetOptions{})
	if err != nil || staged.Immutable == nil || !*staged.Immutable || len(staged.Data) != 1 || len(staged.Data["ciphertext"]) != len(fixture)+28 || bytes.Contains(staged.Data["ciphertext"], fixture) {
		t.Fatal("save did not store only immutable authenticated ciphertext")
	}
	objects, err := client.CoreV1().Secrets(runtimeNamespace).List(ctx, metav1.ListOptions{})
	if err != nil || len(objects.Items) != 0 {
		t.Fatal("save published an active secret")
	}
	if owner.work.Encrypted.GetEncryptionKeyGeneration() != 1 {
		t.Fatal("first save did not use the initial generation")
	}
	stale := server
	if rotate {
		// Both consumers use the same Kubernetes guard. Only the replacement has received revision two.
		// Обе реплики используют общий счётчик Kubernetes. Новую ревизию получила только замещающая.
		config.ClaimantID = "pod_replacement"
		config.DraftKeyringFile = filepath.Join(directory, "second.json")
		if err := stagingcrypto.RotateFile(keyring, config.DraftKeyringFile, 1); err != nil {
			t.Fatal(err)
		}
		if ready, err := stale.CheckSecretDraftReadiness(ctx, nil); err != nil || !ready.GetReady() {
			t.Fatal("offline rotation interrupted the serving replica")
		}
		service, err = composeSecretDrafts(config, owner, runtimeStore, observability.NewSecretDrafts(), client)
		if err != nil {
			t.Fatal(err)
		}
		if err := service.ReconcileOnce(ctx); err != nil {
			t.Fatal(err)
		}
		server = &transport.Server{}
		transport.WithDraftCommands(service)(server)
		if ready, err := server.CheckSecretDraftReadiness(ctx, nil); err != nil || !ready.GetReady() {
			t.Fatal("replacement did not confirm rotation")
		}
		if _, err := stale.CheckSecretDraftReadiness(ctx, nil); status.Code(err) != codes.Unavailable {
			t.Fatal("stale replica survived durable key advancement")
		}
		owner.work.ClaimantId = config.ClaimantID
	}
	owner.work.Kind = cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_VALIDATE
	owner.work.OperationRef = "operation_validate"
	validated, err := server.ValidateSecretDraft(ctx, &broker.ValidateSecretDraftRequest{OperationGrant: "synthetic-grant"})
	if err != nil || validated.GetDraft().GetState() != broker.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_VALID {
		t.Fatalf("validate failed: %v", err)
	}
	owner.work.Kind = cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_PUBLISH
	owner.work.OperationRef, owner.work.TargetRevision = "operation_publish", 1
	owner.work.Draft.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_PUBLISHING
	published, err := server.PublishSecretDraft(ctx, &broker.PublishSecretDraftRequest{OperationGrant: "synthetic-grant"})
	if err != nil || published.GetSecret().GetVersion() != 2 || published.GetDraft().GetSecretVersion() != 2 {
		t.Fatalf("publish failed: %v", err)
	}
	materialized := owner.materialized
	active, err := client.CoreV1().Secrets(runtimeNamespace).Get(ctx, materialized.GetSecretName(), metav1.GetOptions{})
	if err != nil || !bytes.Equal(active.Data["value"], fixture) || string(active.UID) != materialized.GetSecretUid() || active.ResourceVersion != materialized.GetSecretResourceVersion() || active.Immutable == nil || !*active.Immutable {
		t.Fatal("publish did not read back exact immutable runtime bytes")
	}
	if published.GetSecret().GetScopeKind().String() != scope.String() || published.GetSecret().GetOrganizationRef() != owner.work.Draft.OrganizationRef || published.GetSecret().GetProjectRef() != owner.work.Draft.ProjectRef {
		t.Fatal("publication response lost canonical owner scope")
	}
	owner.recoveryWork = proto.Clone(owner.work).(*cp.RuntimeSecretDraftWork)
	for name, mutate := range map[string]func(*cp.RuntimeSecretDraft){
		"foreign organization": func(d *cp.RuntimeSecretDraft) { d.OrganizationRef = "org_foreign" },
		"unknown scope":        func(d *cp.RuntimeSecretDraft) { d.ScopeKind = cp.RuntimeResourceScopeKind(99) },
		"cross scope": func(d *cp.RuntimeSecretDraft) {
			if d.ProjectRef == "" {
				d.ScopeKind = cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_PROJECT
				d.ProjectRef = "project_composition"
			} else {
				d.ScopeKind = cp.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_ORGANIZATION
				d.ProjectRef = ""
			}
		},
	} {
		t.Run("recovery_"+name, func(t *testing.T) {
			owner.recoveryWork = proto.Clone(owner.work).(*cp.RuntimeSecretDraftWork)
			mutate(owner.recoveryWork.Draft)
			if err := service.ReconcileOnce(ctx); err == nil || owner.recovered != 0 {
				t.Fatal("foreign recovery work reached owner reconciliation")
			}
			untouched, err := client.CoreV1().Secrets(runtimeNamespace).Get(ctx, active.Name, metav1.GetOptions{})
			if err != nil || untouched.UID != active.UID || untouched.ResourceVersion != active.ResourceVersion {
				t.Fatal("foreign recovery changed published source")
			}
		})
	}
	owner.recoveryWork = proto.Clone(owner.work).(*cp.RuntimeSecretDraftWork)
	if err := service.ReconcileOnce(ctx); err != nil || owner.recovered != 1 {
		t.Fatalf("scoped published effect recovery failed: %v", err)
	}
	owner.recoveryWork = nil
	recovered, err := client.CoreV1().Secrets(runtimeNamespace).Get(ctx, active.Name, metav1.GetOptions{})
	if err != nil || recovered.UID != active.UID || recovered.ResourceVersion != active.ResourceVersion || !bytes.Equal(recovered.Data["value"], fixture) {
		t.Fatal("recovery rewrote published immutable effect")
	}
	testScopedPublishedRuntimeConsumer(t, runtimeStore, client, scope, materialized, fixture)
	// Следующий черновик того же active Secret можно сохранить и отбросить,
	// сохранив опубликованную immutable revision.
	owner.work.Draft.Ref = "draft_next"
	owner.work.Draft.Generation++
	owner.work.Draft.Version, owner.work.Draft.PublishedRevision = 1, 0
	owner.work.Draft.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_PREPARING
	nextDigest := sha256.Sum256([]byte(owner.work.Draft.Ref))
	owner.work.StagedSecretName = "runtime-secret-draft-" + hex.EncodeToString(nextDigest[:16])
	owner.work.Encrypted = nil
	owner.work.Kind = cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_SAVE
	owner.work.OperationRef, owner.work.TargetRevision = "operation_save_next", 0
	if _, err := server.SaveSecretDraft(ctx, &broker.SaveSecretDraftRequest{OperationGrant: "synthetic-grant", Value: bytes.Clone(fixture)}); err != nil {
		t.Fatalf("save next draft failed: %v", err)
	}
	if rotate {
		if owner.work.Encrypted.GetEncryptionKeyGeneration() != 2 {
			t.Fatal("next save reused the previous encryption generation")
		}
		if _, err := stale.CheckSecretDraftReadiness(ctx, nil); status.Code(err) != codes.Unavailable {
			t.Fatal("stale replica recovered before key delivery")
		}
		// Deliver the same confirmed revision to the lagging replica without rotating again.
		// Отставшая реплика получает ту же подтверждённую ревизию без повторной ротации.
		delivery := filepath.Join(directory, "delivery.json")
		if err := stagingcrypto.CopyFile(config.DraftKeyringFile, delivery); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(delivery, keyring); err != nil {
			t.Fatal(err)
		}
		if ready, err := stale.CheckSecretDraftReadiness(ctx, nil); err != nil || !ready.GetReady() {
			t.Fatal("replica did not recover after exact key delivery")
		}
	}
	owner.work.Kind = cp.RuntimeSecretDraftOperationKind_RUNTIME_SECRET_DRAFT_OPERATION_KIND_DISCARD
	owner.work.OperationRef, owner.work.TargetRevision = "operation_discard", 0
	owner.work.Draft.State = cp.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_DISCARDED
	discarded, err := server.DiscardSecretDraft(ctx, &broker.DiscardSecretDraftRequest{OperationGrant: "synthetic-grant"})
	if err != nil || discarded.GetDraft().GetState() != broker.RuntimeSecretDraftState_RUNTIME_SECRET_DRAFT_STATE_DISCARDED {
		t.Fatalf("discard failed: %v", err)
	}
	if _, err := client.CoreV1().Secrets(stagedNamespace).Get(ctx, owner.work.StagedSecretName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("discard did not delete ciphertext")
	}
	if _, err := client.CoreV1().Secrets(runtimeNamespace).Get(ctx, active.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("discard touched published runtime bytes")
	}
	owner.recoveryErr = status.Error(codes.Unavailable, "synthetic private diagnostic")
	if service.ReconcileOnce(ctx) == nil {
		t.Fatal("failed recovery became successful")
	}
	if _, err := server.CheckSecretDraftReadiness(ctx, nil); status.Code(err) != codes.Unavailable || bytes.Contains([]byte(err.Error()), []byte("private")) {
		t.Fatal("failed recovery remained ready or exposed upstream diagnostics")
	}
	owner.recoveryErr = nil
	if err := service.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if ready, err := server.CheckSecretDraftReadiness(ctx, nil); err != nil || !ready.GetReady() {
		t.Fatal("readiness did not recover")
	}
}
