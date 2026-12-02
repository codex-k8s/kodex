package integration

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/google/go-github/v74/github"
)

// GitHubSharedConnectionTestObservation carries only successful read-verified selection and discovery coordinates.
// GitHubSharedConnectionTestObservation содержит только координаты выбора и discovery после успешного чтения.
type GitHubSharedConnectionTestObservation struct {
	SelectionDigest string
	Discovery       *integrationpackage.GitHubDiscoveryPage
}

// TestSharedGitHubConnection records optional selection evidence on the regular bounded shared connection test.
// TestSharedGitHubConnection собирает необязательное подтверждение выбора в штатной ограниченной проверке общего подключения.
func (adapter *Adapter) TestSharedGitHubConnection(ctx context.Context, request Request) (string, GitHubSharedConnectionTestObservation, error) {
	var observation GitHubSharedConnectionTestObservation
	request.sharedGitHubHealth = &observation
	summary, err := adapter.Test(ctx, request)
	if err != nil {
		return summary, GitHubSharedConnectionTestObservation{}, err
	}
	return summary, observation, nil
}

// observeSharedGitHubConnection uses only the authenticated repository catalog and publishes evidence after all selected coordinates match.
// observeSharedGitHubConnection использует только каталог репозиториев ключа и формирует подтверждение после совпадения всех выбранных координат.
func observeSharedGitHubConnection(ctx context.Context, client *github.Client, capability integrationpackage.Capability, configuration map[string]string, identity githubScopedIdentity, page int, result *GitHubSharedConnectionTestObservation) error {
	scope, err := integrationpackage.ParseGitHubResourceScope(configuration)
	if err != nil {
		return &SafeError{Code: "INTEGRATION_CONFIGURATION_INVALID"}
	}
	if page < 0 || page > 10000 || (page > 0 || scope.Kind == "SELECTED") && configuration["service_identity"] != identity.Login {
		return &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	if scope.Kind == "SELECTED" {
		if err := requireGitHubSharedSelection(ctx, client, capability, scope.Repositories); err != nil {
			return err
		}
		result.SelectionDigest = scope.SelectionDigest()
	}
	if page > 0 {
		result.Discovery, err = githubDiscoveryPage(ctx, client, capability, identity, page)
	}
	return err
}

// requireGitHubSharedSelection checks all selected coordinates in one bounded traversal of explicit authenticated membership.
// requireGitHubSharedSelection проверяет все выбранные координаты за один ограниченный обход каталога явного доступа ключа.
func requireGitHubSharedSelection(ctx context.Context, client *github.Client, capability integrationpackage.Capability, selected []integrationpackage.GitHubRepositorySelection) error {
	remaining := make(map[int64]string, len(selected))
	for _, repository := range selected {
		remaining[repository.ID] = repository.FullName
	}
	for page := 1; page <= 100; page++ {
		items, next, err := listGitHubAuthenticatedRepositories(ctx, client, capability, page, 100)
		if err != nil {
			return err
		}
		for _, item := range items {
			observed, valid := projectGitHubScopedRepository(item)
			if !valid {
				return &SafeError{Code: "INTEGRATION_RESPONSE_INVALID"}
			}
			if remaining[observed.ID] == observed.FullName {
				delete(remaining, observed.ID)
			}
		}
		if len(remaining) == 0 {
			return nil
		}
		if next == 0 {
			break
		}
	}
	return &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
}
