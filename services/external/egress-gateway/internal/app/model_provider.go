package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/securefile"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
)

// loadModelProviderAccess verifies the mounted catalog bytes before enabling model routes.
// loadModelProviderAccess сверяет байты смонтированного каталога перед включением маршрутов моделей.
func loadModelProviderAccess(config Config, base *policy.Active) (*policy.ModelProviderAccess, error) {
	if config.ModelProviderConfigurationFile == "" && config.ModelProviderConfigurationSHA256 == "" {
		return nil, nil
	}
	raw, err := securefile.Read(config.ModelProviderConfigurationFile, runtimecontract.MaximumModelProviderCatalogBytes)
	if err != nil {
		return nil, errors.New("read model provider catalog")
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != config.ModelProviderConfigurationSHA256 {
		return nil, errors.New("model provider catalog digest mismatch")
	}
	catalog, err := runtimecontract.DecodeModelProviderCatalog(raw)
	if err != nil {
		return nil, errors.New("decode model provider catalog")
	}
	return policy.NewModelProviderAccess(base, &catalog)
}
