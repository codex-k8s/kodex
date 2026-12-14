// Package main exposes a bounded, local-only containerd image inventory and digest-preconditioned deletion.
// Пакет main предоставляет ограниченный локальный inventory containerd и удаление образа с проверкой digest сервером.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	containersapi "github.com/containerd/containerd/api/services/containers/v1"
	imagesapi "github.com/containerd/containerd/api/services/images/v1"
	"github.com/containerd/containerd/api/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// failureText hides runtime response bodies and limits diagnostics to one closed message.
// failureText скрывает тела ответов runtime и ограничивает диагностику одним закрытым сообщением.
const failureText = "Installation image operation rejected: scope, usage, target or readback mismatch"

// maxContainerRecords bounds the metadata inspected before one deletion is authorized.
// maxContainerRecords ограничивает число записей, проверяемых перед разрешением одного удаления.
const maxContainerRecords = 4096

// imagePrefix is the repository-owned local image namespace; other repositories are never deleted.
// imagePrefix задаёт принадлежащую репозиторию локальную область образов; другие репозитории не удаляются.
const imagePrefix = "registry.local.kodex/kodex/"

// referencePattern excludes selectors, path traversal and arbitrary registry destinations.
// referencePattern исключает selectors, обход пути и произвольные registry destinations.
var referencePattern = regexp.MustCompile(`^registry\.local\.kodex/kodex/[a-z0-9][a-z0-9-]*(?::[A-Za-z0-9][A-Za-z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})$`)

// digestPattern requires a complete SHA256 content address rather than a tag or abbreviated digest.
// digestPattern требует полный SHA256 адрес содержимого, а не tag или сокращённый digest.
var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// aliasPattern bounds a promoted alias whose ownership the wrapper proved from an immutable Kubernetes policy.
// aliasPattern ограничивает promoted alias, принадлежность которого wrapper доказал по immutable Kubernetes policy.
var aliasPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(?::[0-9]+)?/kodex/[a-z0-9][a-z0-9-]*(?::[A-Za-z0-9][A-Za-z0-9_.-]{0,127}|@sha256:[a-f0-9]{64})$`)

// imageRecord projects only public image identity; arbitrary labels and container configuration are excluded.
// imageRecord проецирует только публичную identity образа; произвольные labels и конфигурация контейнера исключены.
type imageRecord struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// inspect reads bounded metadata through the generated API without accessing content blobs or secrets.
// inspect читает ограниченные metadata через generated API, не обращаясь к blobs или секретам.
func inspect(ctx context.Context, client imagesapi.ImagesClient) ([]imageRecord, error) {
	response, err := client.List(ctx, &imagesapi.ListImagesRequest{})
	if err != nil || response == nil || len(response.Images) > 4096 {
		return nil, errors.New(failureText)
	}
	result := make([]imageRecord, 0, len(response.Images))
	seen := make(map[string]bool)
	for _, image := range response.Images {
		if image == nil || image.Name == "" || image.Target == nil || !digestPattern.MatchString(image.Target.Digest) || seen[image.Name] {
			return nil, errors.New(failureText)
		}
		seen[image.Name] = true
		result = append(result, imageRecord{Name: image.Name, Digest: image.Target.Digest})
	}
	sort.Slice(result, func(left, right int) bool { return result[left].Name < result[right].Name })
	return result, nil
}

// requireUnused scans every existing container before deletion and rejects partial or oversized inventory.
// requireUnused проверяет все существующие контейнеры перед удалением и отвергает неполный или слишком большой список.
func requireUnused(ctx context.Context, containers containersapi.ContainersClient, byName map[string]string, name, expected string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := containers.ListStream(ctx, &containersapi.ListContainersRequest{})
	if err != nil || stream == nil {
		return errors.New(failureText)
	}
	for count := 0; ; count++ {
		item, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		container := item.GetContainer()
		if err != nil || count >= maxContainerRecords || container == nil || container.Image == "" ||
			container.Image == name || byName[container.Image] == expected {
			return errors.New(failureText)
		}
	}
}

// erase requires an unused exact target, preserves foreign aliases, and sends the digest as an atomic server precondition.
// erase требует неиспользуемый exact target, сохраняет чужие aliases и передаёт digest как атомарное условие серверу.
func erase(ctx context.Context, images imagesapi.ImagesClient, containers containersapi.ContainersClient, name, expected, witness string) error {
	if !digestPattern.MatchString(expected) || witness == "" && !referencePattern.MatchString(name) {
		return errors.New(failureText)
	}
	if witness != "" && (!referencePattern.MatchString(witness) || name == witness ||
		(!digestPattern.MatchString(name) && !aliasPattern.MatchString(name))) {
		return errors.New(failureText)
	}
	if _, suffix, immutable := strings.Cut(name, "@"); immutable && suffix != expected {
		return errors.New(failureText)
	}
	records, err := inspect(ctx, images)
	if err != nil {
		return err
	}
	byName := make(map[string]string, len(records))
	for _, record := range records {
		byName[record.Name] = record.Digest
		if witness == "" && record.Digest == expected && !strings.HasPrefix(record.Name, imagePrefix) {
			return errors.New(failureText)
		}
	}
	if current, found := byName[name]; !found {
		return nil
	} else if current != expected {
		return errors.New(failureText)
	}
	if witness != "" && byName[witness] != expected {
		return errors.New(failureText)
	}
	if err := requireUnused(ctx, containers, byName, name, expected); err != nil {
		return err
	}
	_, err = images.Delete(ctx, &imagesapi.DeleteImageRequest{Name: name, Sync: true, Target: &types.Descriptor{Digest: expected}})
	if err != nil && status.Code(err) != codes.NotFound {
		return errors.New(failureText)
	}
	_, err = images.Get(ctx, &imagesapi.GetImageRequest{Name: name})
	if status.Code(err) != codes.NotFound {
		return errors.New(failureText)
	}
	return nil
}

// run connects exclusively to the local k3s Unix socket; no caller-selected endpoint or namespace is accepted.
// run подключается только к локальному Unix socket k3s; caller не выбирает endpoint или namespace.
func run(arguments []string) error {
	valid := len(arguments) == 1 && arguments[0] == "inspect" || len(arguments) == 3 && arguments[0] == "delete" || len(arguments) == 4 && arguments[0] == "alias"
	if !valid {
		return errors.New(failureText)
	}
	connection, err := grpc.NewClient("unix:///run/k3s/containerd/containerd.sock", grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return errors.New(failureText)
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "containerd-namespace", "k8s.io")
	images := imagesapi.NewImagesClient(connection)
	if arguments[0] == "inspect" {
		value, inspectErr := inspect(ctx, images)
		if inspectErr != nil {
			return inspectErr
		}
		return json.NewEncoder(os.Stdout).Encode(value)
	}
	witness := ""
	if arguments[0] == "alias" {
		witness = arguments[3]
	}
	if err := erase(ctx, images, containersapi.NewContainersClient(connection), arguments[1], arguments[2], witness); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"status": "ABSENT"})
}

// main reports a closed diagnostic and nonzero status without echoing raw RPC errors or caller input.
// main возвращает закрытую диагностику и ненулевой status, не раскрывая raw RPC errors или caller input.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, failureText)
		os.Exit(1)
	}
}
