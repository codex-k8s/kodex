package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"strings"

	"github.com/caarlos0/env/v11"
)

// Config maps deployment inputs to the exact policy files and listener addresses.
// Config связывает параметры установки с точными файлами policy и адресами слушателей.
type Config struct {
	Mode                             string `env:"EGRESS_GATEWAY_MODE"`
	ModelProviderConfigurationFile   string `env:"EGRESS_GATEWAY_MODEL_PROVIDER_CONFIGURATION_FILE"`
	ModelProviderConfigurationSHA256 string `env:"EGRESS_GATEWAY_MODEL_PROVIDER_CONFIGURATION_SHA256"`
	PolicyFile                       string `env:"EGRESS_GATEWAY_POLICY_FILE,required"`
	ExpectedRevision                 string `env:"EGRESS_GATEWAY_EXPECTED_POLICY_REVISION,required"`
	ExpectedDigest                   string `env:"EGRESS_GATEWAY_EXPECTED_POLICY_DIGEST,required"`
	ConnectAddress                   string `env:"EGRESS_GATEWAY_CONNECT_LISTEN,required"`
	STTConnectAddress                string `env:"EGRESS_GATEWAY_STT_CONNECT_LISTEN"`
	TelegramConnectAddress           string `env:"EGRESS_GATEWAY_TELEGRAM_CONNECT_LISTEN"`
	TelegramPolicyFile               string `env:"EGRESS_GATEWAY_TELEGRAM_POLICY_FILE"`
	TelegramExpectedRevision         string `env:"EGRESS_GATEWAY_TELEGRAM_POLICY_REVISION"`
	TelegramExpectedDigest           string `env:"EGRESS_GATEWAY_TELEGRAM_POLICY_DIGEST"`
	MailConnectAddress               string `env:"EGRESS_GATEWAY_MAIL_CONNECT_LISTEN"`
	MailPolicyFile                   string `env:"EGRESS_GATEWAY_MAIL_POLICY_FILE"`
	MailExpectedDigest               string `env:"EGRESS_GATEWAY_MAIL_POLICY_DIGEST"`
	IntegrationConnectAddress        string `env:"EGRESS_GATEWAY_INTEGRATION_CONNECT_LISTEN"`
	InteractionConnectAddress        string `env:"EGRESS_GATEWAY_INTERACTION_CONNECT_LISTEN"`
	RuntimeConnectAddress            string `env:"EGRESS_GATEWAY_RUNTIME_CONNECT_LISTEN"`
	RuntimeSigningKeyFile            string `env:"EGRESS_GATEWAY_RUNTIME_SIGNING_KEY_FILE"`
	RuntimeProxyCACertificate        string `env:"EGRESS_GATEWAY_RUNTIME_PROXY_CA_CERTIFICATE_FILE"`
	RuntimeProxyCAPrivateKey         string `env:"EGRESS_GATEWAY_RUNTIME_PROXY_CA_PRIVATE_KEY_FILE"`
	IntegrationPolicyFile            string `env:"EGRESS_GATEWAY_INTEGRATION_POLICY_FILE"`
	IntegrationExpectedDigest        string `env:"EGRESS_GATEWAY_INTEGRATION_POLICY_DIGEST"`
	NativeConnectAddress             string `env:"EGRESS_GATEWAY_NATIVE_CONNECT_LISTEN"`
	NativePolicyFile                 string `env:"EGRESS_GATEWAY_NATIVE_POLICY_FILE"`
	NativeExpectedDigest             string `env:"EGRESS_GATEWAY_NATIVE_POLICY_DIGEST"`
	TechnicalAddress                 string `env:"EGRESS_GATEWAY_TECHNICAL_LISTEN,required"`
	ResolverConfig                   string `env:"EGRESS_GATEWAY_RESOLV_CONF,required"`
}

// loadConfig parses the process environment once and rejects invalid combinations.
// loadConfig один раз разбирает окружение процесса и отвергает неверные сочетания.
func loadConfig() (Config, error) {
	var config Config
	if err := env.ParseWithOptions(&config, env.Options{}); err != nil {
		return Config{}, errors.New("egress gateway environment configuration is invalid")
	}
	if err := config.validate(); err != nil {
		return Config{}, err
	}
	return config, nil
}

// validate enforces mode-specific paths, fixed listener ports, and canonical digests.
// validate проверяет пути режима, фиксированные порты и канонические дайджесты.
func (config Config) validate() error {
	if config.Mode != "" && config.Mode != "clamav" {
		return errors.New("egress gateway mode is invalid")
	}
	paths := []string{config.PolicyFile, config.ResolverConfig}
	hasModelCatalog := config.ModelProviderConfigurationFile != "" || config.ModelProviderConfigurationSHA256 != ""
	if hasModelCatalog {
		if config.Mode != "" || config.ModelProviderConfigurationFile == "" || config.ModelProviderConfigurationSHA256 == "" {
			return errors.New("egress gateway model provider catalog configuration is incomplete")
		}
		paths = append(paths, config.ModelProviderConfigurationFile)
	}
	if config.NativeConnectAddress != "" || config.NativePolicyFile != "" || config.NativeExpectedDigest != "" {
		if config.Mode != "" || config.NativeConnectAddress == "" || config.NativePolicyFile == "" || config.NativeExpectedDigest == "" {
			return errors.New("egress gateway native configuration is incomplete")
		}
		paths = append(paths, config.NativePolicyFile)
	}
	if config.TelegramConnectAddress != "" || config.TelegramPolicyFile != "" || config.TelegramExpectedRevision != "" || config.TelegramExpectedDigest != "" {
		if config.Mode != "" || config.TelegramConnectAddress == "" || config.TelegramPolicyFile == "" || config.TelegramExpectedRevision == "" || config.TelegramExpectedDigest == "" {
			return errors.New("egress gateway Telegram configuration is incomplete")
		}
		if len(config.TelegramExpectedRevision) < 3 || len(config.TelegramExpectedRevision) > 64 || strings.TrimSpace(config.TelegramExpectedRevision) != config.TelegramExpectedRevision {
			return errors.New("egress gateway Telegram policy revision is invalid")
		}
		paths = append(paths, config.TelegramPolicyFile)
	}
	if config.Mode == "" {
		paths = append(paths, config.MailPolicyFile, config.IntegrationPolicyFile, config.RuntimeSigningKeyFile,
			config.RuntimeProxyCACertificate, config.RuntimeProxyCAPrivateKey)
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return errors.New("egress gateway configuration path is invalid")
		}
	}
	listeners := []struct{ address, port string }{{config.ConnectAddress, "8080"}, {config.TechnicalAddress, "9090"}}
	if config.Mode == "" {
		listeners = append(listeners,
			struct{ address, port string }{config.STTConnectAddress, "8081"},
			struct{ address, port string }{config.MailConnectAddress, "8082"},
			struct{ address, port string }{config.IntegrationConnectAddress, "8083"},
			struct{ address, port string }{config.InteractionConnectAddress, "8088"},
			struct{ address, port string }{config.RuntimeConnectAddress, "8084"})
	}
	if config.TelegramConnectAddress != "" {
		listeners = append(listeners, struct{ address, port string }{config.TelegramConnectAddress, "8086"})
	}
	if config.NativeConnectAddress != "" {
		listeners = append(listeners, struct{ address, port string }{config.NativeConnectAddress, "8085"})
	}
	for _, listener := range listeners {
		if _, port, err := net.SplitHostPort(listener.address); err != nil || port != listener.port {
			return errors.New("egress gateway listen address is invalid")
		}
	}
	if config.ConnectAddress == config.TechnicalAddress || len(config.ExpectedRevision) < 3 || len(config.ExpectedRevision) > 64 ||
		strings.TrimSpace(config.ExpectedRevision) != config.ExpectedRevision {
		return errors.New("egress gateway deployment expectation is invalid")
	}
	if config.Mode == "" && (config.STTConnectAddress == config.ConnectAddress || config.STTConnectAddress == config.TechnicalAddress) {
		return errors.New("egress gateway deployment expectation is invalid")
	}
	digests := []string{config.ExpectedDigest}
	if hasModelCatalog {
		digests = append(digests, config.ModelProviderConfigurationSHA256)
	}
	if config.TelegramConnectAddress != "" {
		digests = append(digests, config.TelegramExpectedDigest)
	}
	if config.NativeConnectAddress != "" {
		digests = append(digests, config.NativeExpectedDigest)
	}
	if config.Mode == "" {
		digests = append(digests, config.MailExpectedDigest, config.IntegrationExpectedDigest)
	}
	for _, digest := range digests {
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != sha256.Size || digest != strings.ToLower(digest) {
			return errors.New("egress gateway expected policy digest is invalid")
		}
	}
	return nil
}
