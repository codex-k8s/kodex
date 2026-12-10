package main

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	containersapi "github.com/containerd/containerd/api/services/containers/v1"
	imagesapi "github.com/containerd/containerd/api/services/images/v1"
	"github.com/containerd/containerd/api/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/emptypb"
)

// fixtureImages simulates only image metadata and records the atomic server precondition.
// fixtureImages моделирует только metadata образов и сохраняет атомарное условие запроса серверу.
type fixtureImages struct {
	imagesapi.ImagesClient
	records []*imagesapi.Image
	deleted *imagesapi.DeleteImageRequest
	lostACK bool
}

// List returns synthetic records without any filesystem or daemon access.
// List возвращает synthetic записи без доступа к filesystem или daemon.
func (client *fixtureImages) List(context.Context, *imagesapi.ListImagesRequest, ...grpc.CallOption) (*imagesapi.ListImagesResponse, error) {
	return &imagesapi.ListImagesResponse{Images: client.records}, nil
}

// Delete records the target and models a committed deletion whose acknowledgement may be lost.
// Delete фиксирует target и моделирует завершённое удаление с возможной потерей подтверждения.
func (client *fixtureImages) Delete(_ context.Context, request *imagesapi.DeleteImageRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	client.deleted = request
	remaining := make([]*imagesapi.Image, 0, len(client.records))
	for _, record := range client.records {
		if record.Name != request.Name {
			remaining = append(remaining, record)
		}
	}
	client.records = remaining
	if client.lostACK {
		return nil, status.Error(codes.Unavailable, "synthetic lost acknowledgement")
	}
	return &emptypb.Empty{}, nil
}

// Get models authoritative absence after deletion without inventing a replacement.
// Get моделирует авторитетное отсутствие после удаления без создания replacement.
func (client *fixtureImages) Get(_ context.Context, request *imagesapi.GetImageRequest, _ ...grpc.CallOption) (*imagesapi.GetImageResponse, error) {
	for _, record := range client.records {
		if record.Name == request.Name {
			return &imagesapi.GetImageResponse{Image: record}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "synthetic absence")
}

// fixtureContainers provides synthetic container image bindings for foreign-consumer checks.
// fixtureContainers предоставляет synthetic привязки образов контейнеров для проверки чужих consumers.
type fixtureContainers struct {
	containersapi.ContainersClient
	bindings []*containersapi.Container
}

// ListStream returns the exact configured bindings without contacting a runtime.
// ListStream возвращает точные настроенные привязки без обращения к runtime.
func (client *fixtureContainers) ListStream(context.Context, *containersapi.ListContainersRequest, ...grpc.CallOption) (containersapi.Containers_ListStreamClient, error) {
	return &fixtureContainerStream{bindings: client.bindings}, nil
}

// fixtureContainerStream supplies records individually and signals completed inventory.
// fixtureContainerStream передаёт записи по одной и обозначает завершение списка.
type fixtureContainerStream struct {
	containersapi.Containers_ListStreamClient
	bindings []*containersapi.Container
}

// Recv returns one synthetic container or a clean end of stream.
// Recv возвращает один тестовый контейнер или штатное окончание потока.
func (stream *fixtureContainerStream) Recv() (*containersapi.ListContainerMessage, error) {
	if len(stream.bindings) == 0 {
		return nil, io.EOF
	}
	item := stream.bindings[0]
	stream.bindings = stream.bindings[1:]
	return &containersapi.ListContainerMessage{Container: item}, nil
}

// fixtureContainerService exercises real gRPC receiving limits and errors after a partial listing.
// fixtureContainerService проверяет реальный лимит gRPC и ошибку после частичной выдачи списка.
type fixtureContainerService struct {
	containersapi.UnimplementedContainersServer
	bindings  []*containersapi.Container
	streamErr error
}

// List returns the complete synthetic inventory in a single unary response.
// List выдаёт весь тестовый список одним ответом unary.
func (service *fixtureContainerService) List(context.Context, *containersapi.ListContainersRequest) (*containersapi.ListContainersResponse, error) {
	return &containersapi.ListContainersResponse{Containers: service.bindings}, nil
}

// ListStream sends the same inventory one message at a time and optionally returns a late transport error.
// ListStream выдаёт тот же список по одной записи и может вернуть отложенную ошибку транспорта.
func (service *fixtureContainerService) ListStream(_ *containersapi.ListContainersRequest, stream containersapi.Containers_ListStreamServer) error {
	bindings := service.bindings
	if service.streamErr != nil {
		bindings = bindings[:len(bindings)/2]
	}
	for _, item := range bindings {
		if err := stream.Send(&containersapi.ListContainerMessage{Container: item}); err != nil {
			return err
		}
	}
	return service.streamErr
}

// TestErasePreconditionsAndRejoin proves server-side target binding and absence-only rejoin after lost ACK.
// TestErasePreconditionsAndRejoin доказывает привязку target на сервере и rejoin только через отсутствие после lost ACK.
func TestErasePreconditionsAndRejoin(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	name := imagePrefix + "control-plane@" + digest
	for _, lost := range []bool{false, true} {
		images := &fixtureImages{records: []*imagesapi.Image{{Name: name, Target: &types.Descriptor{Digest: digest}}}, lostACK: lost}
		err := erase(context.Background(), images, &fixtureContainers{}, name, digest, "")
		if (err != nil) != lost {
			t.Fatalf("unexpected first-call result: lost=%v error=%v", lost, err)
		}
		if images.deleted == nil || !images.deleted.Sync || images.deleted.Target.GetDigest() != digest || images.deleted.Name != name {
			t.Fatal("atomic target precondition missing")
		}
		previous := images.deleted
		if err := erase(context.Background(), images, &fixtureContainers{}, name, digest, ""); err != nil || images.deleted != previous {
			t.Fatal("rejoin repeated deletion instead of accepting authoritative absence")
		}
	}
}

// TestEraseRejectsForeignAliasesConsumersAndTargetDrift checks failures before any mutation request.
// TestEraseRejectsForeignAliasesConsumersAndTargetDrift проверяет отказы до любого mutation запроса.
func TestEraseRejectsForeignAliasesConsumersAndTargetDrift(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	name := imagePrefix + "control-plane:fixture"
	for _, scenario := range []string{"foreign-alias", "consumer", "replacement", "outside-scope", "immutable-mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			images := &fixtureImages{records: []*imagesapi.Image{{Name: name, Target: &types.Descriptor{Digest: digest}}}}
			containers := &fixtureContainers{}
			reference := name
			switch scenario {
			case "foreign-alias":
				images.records = append(images.records, &imagesapi.Image{Name: "example.invalid/foreign:fixture", Target: &types.Descriptor{Digest: digest}})
			case "consumer":
				containers.bindings = []*containersapi.Container{{Image: name}}
			case "replacement":
				images.records[0].Target.Digest = "sha256:" + strings.Repeat("b", 64)
			case "outside-scope":
				reference = "example.invalid/foreign:fixture"
			case "immutable-mismatch":
				reference = imagePrefix + "control-plane@sha256:" + strings.Repeat("b", 64)
			}
			if err := erase(context.Background(), images, containers, reference, digest, ""); err == nil || images.deleted != nil {
				t.Fatal("unsafe image deletion accepted")
			}
		})
	}
}

// TestEraseScansCompleteInventoryAboveUnaryReceiveLimit protects late consumers and errors before EOF.
// TestEraseScansCompleteInventoryAboveUnaryReceiveLimit защищает поздние записи и ошибки до окончания потока.
func TestEraseScansCompleteInventoryAboveUnaryReceiveLimit(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	name := imagePrefix + "agent-runner@" + digest
	for _, scenario := range []string{"complete", "late-consumer", "partial-error"} {
		t.Run(scenario, func(t *testing.T) {
			bindings := make([]*containersapi.Container, 100)
			spec := &anypb.Any{TypeUrl: "fixture", Value: make([]byte, 48<<10)}
			for index := range bindings {
				bindings[index] = &containersapi.Container{Image: "fixture.example/untouched:1", Spec: spec}
			}
			service := &fixtureContainerService{bindings: bindings}
			if scenario == "late-consumer" {
				bindings[len(bindings)-1].Image = name
			}
			if scenario == "partial-error" {
				service.streamErr = status.Error(codes.Unavailable, "synthetic inventory read failure")
			}
			listener := bufconn.Listen(1 << 20)
			server := grpc.NewServer()
			containersapi.RegisterContainersServer(server, service)
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(server.Stop)
			connection, err := grpc.NewClient("passthrough:///fixture",
				grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = connection.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			containers := containersapi.NewContainersClient(connection)
			if _, err := containers.List(ctx, &containersapi.ListContainersRequest{}); status.Code(err) != codes.ResourceExhausted {
				t.Fatalf("fixture did not exceed the unary receive limit: %v", err)
			}
			images := &fixtureImages{records: []*imagesapi.Image{{Name: name, Target: &types.Descriptor{Digest: digest}}}}
			err = erase(ctx, images, containers, name, digest, "")
			shouldDelete := scenario == "complete"
			if (err == nil) != shouldDelete || (images.deleted != nil) != shouldDelete {
				t.Fatalf("unexpected deletion decision: %v", err)
			}
		})
	}
}

// TestEraseRejectsContainerInventoryAboveRecordLimit ensures a large valid stream cannot extend the safe bound.
// TestEraseRejectsContainerInventoryAboveRecordLimit проверяет, что корректный большой поток ограничен по числу записей.
func TestEraseRejectsContainerInventoryAboveRecordLimit(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	name := imagePrefix + "agent-runner@" + digest
	bindings := make([]*containersapi.Container, maxContainerRecords+1)
	for index := range bindings {
		bindings[index] = &containersapi.Container{Image: "fixture.example/untouched:1"}
	}
	images := &fixtureImages{records: []*imagesapi.Image{{Name: name, Target: &types.Descriptor{Digest: digest}}}}
	if err := erase(context.Background(), images, &fixtureContainers{bindings: bindings}, name, digest, ""); err == nil || images.deleted != nil {
		t.Fatal("oversized container inventory authorized deletion")
	}
}

// TestAliasRequiresExistingExactWitness binds promoted and CRI aliases to a still-present owned target.
// TestAliasRequiresExistingExactWitness связывает promoted и CRI aliases с ещё существующим собственным target.
func TestAliasRequiresExistingExactWitness(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	witness := imagePrefix + "agent-runner:fixture"
	for _, alias := range []string{"example.invalid/kodex/agent-runner@" + digest, "sha256:" + strings.Repeat("b", 64)} {
		for _, valid := range []bool{false, true} {
			images := &fixtureImages{records: []*imagesapi.Image{{Name: alias, Target: &types.Descriptor{Digest: digest}}}}
			if valid {
				images.records = append(images.records, &imagesapi.Image{Name: witness, Target: &types.Descriptor{Digest: digest}})
			}
			err := erase(context.Background(), images, &fixtureContainers{}, alias, digest, witness)
			if (err == nil) != valid || (images.deleted != nil) != valid {
				t.Fatal("alias deletion did not require the exact witness")
			}
			if valid && (len(images.records) != 1 || images.records[0].Name != witness || images.deleted.Name != alias) {
				t.Fatal("alias deletion affected the witness")
			}
		}
	}
}
