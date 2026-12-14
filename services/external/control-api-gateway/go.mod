module github.com/codex-k8s/kodex/services/external/control-api-gateway

go 1.26.12

require (
	github.com/caarlos0/env/v11 v11.4.1
	github.com/coder/websocket v1.8.14
	github.com/codex-k8s/kodex/libs/go/controlplaneapi v0.0.0
	github.com/codex-k8s/kodex/libs/go/controlplaneclient v0.0.0
	github.com/codex-k8s/kodex/libs/go/emailbridgeapi v0.0.0
	github.com/codex-k8s/kodex/libs/go/eventing v0.0.0
	github.com/codex-k8s/kodex/libs/go/httpserver v0.0.0
	github.com/codex-k8s/kodex/libs/go/i18n v0.0.0
	github.com/codex-k8s/kodex/libs/go/internalrpcauth v0.0.0
	github.com/codex-k8s/kodex/libs/go/managedkubernetes v0.0.0
	github.com/codex-k8s/kodex/libs/go/modelmeasurementwire v0.0.0
	github.com/codex-k8s/kodex/libs/go/observability v0.0.0
	github.com/codex-k8s/kodex/libs/go/oidcverifier v0.0.0
	github.com/codex-k8s/kodex/libs/go/repositorybundle v0.0.0
	github.com/codex-k8s/kodex/libs/go/runtimecontract v0.0.0
	github.com/codex-k8s/kodex/libs/go/secretbrokerapi v0.0.0
	github.com/codex-k8s/kodex/libs/go/securefile v0.0.0
	github.com/codex-k8s/kodex/libs/go/serviceruntime v0.0.0
	github.com/codex-k8s/kodex/libs/go/sshcompose v0.0.0
	github.com/codex-k8s/kodex/libs/go/sttapi v0.0.0
	github.com/getkin/kin-openapi v0.149.0
	github.com/google/uuid v1.6.0
	github.com/nats-io/jwt/v2 v2.8.1
	github.com/nats-io/nats.go v1.52.0
	github.com/oapi-codegen/runtime v1.7.0
	github.com/prometheus/client_golang v1.23.2
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260803160001-6ac0973c030d
	google.golang.org/grpc v1.83.2
	google.golang.org/protobuf v1.36.12-0.20260120151049-f2248ac996af
	k8s.io/apimachinery v0.36.3
)

require (
	github.com/BurntSushi/toml v1.6.0 // indirect
	github.com/decred/dcrd/dcrec/secp256k1/v4 v4.4.1 // indirect
	github.com/go-openapi/jsonpointer v0.22.5 // indirect
	github.com/go-openapi/swag/jsonname v0.25.5 // indirect
	github.com/goccy/go-json v0.10.6 // indirect
	github.com/gowebpki/jcs v1.0.1 // indirect
	github.com/lestrrat-go/blackmagic v1.0.4 // indirect
	github.com/lestrrat-go/dsig v1.3.0 // indirect
	github.com/lestrrat-go/dsig-secp256k1 v1.0.0 // indirect
	github.com/lestrrat-go/httpcc v1.0.1 // indirect
	github.com/lestrrat-go/httprc/v3 v3.0.6 // indirect
	github.com/lestrrat-go/jwx/v3 v3.2.0 // indirect
	github.com/lestrrat-go/option/v2 v2.0.0 // indirect
	github.com/oasdiff/yaml v0.1.1 // indirect
	github.com/oasdiff/yaml3 v0.0.14 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 // indirect
	github.com/segmentio/asm v1.2.1 // indirect
	github.com/valyala/fastjson v1.6.10 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	k8s.io/klog/v2 v2.140.0 // indirect
	k8s.io/utils v0.0.0-20260210185600-b8788abfbbc2 // indirect
)

require (
	github.com/apapsch/go-jsonmerge/v2 v2.0.0 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/cenkalti/backoff/v5 v5.0.3 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/codex-k8s/kodex/libs/go/grpcserver v0.0.0 // indirect
	github.com/codex-k8s/kodex/libs/go/integrationpackage v0.0.0
	github.com/codex-k8s/kodex/libs/go/managedssh v0.0.0
	github.com/codex-k8s/kodex/libs/go/oidcidentity v0.0.0 // indirect
	github.com/coreos/go-oidc/v3 v3.20.0 // indirect
	github.com/getsentry/sentry-go v0.48.0 // indirect
	github.com/go-jose/go-jose/v4 v4.1.6 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.29.0 // indirect
	github.com/klauspost/compress v1.20.2 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/nats-io/nkeys v0.4.15
	github.com/nats-io/nuid v1.0.1 // indirect
	github.com/nicksnyder/go-i18n/v2 v2.6.1 // indirect
	github.com/prometheus/client_model v0.6.2 // indirect
	github.com/prometheus/common v0.66.1 // indirect
	github.com/prometheus/procfs v0.16.1 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace v1.45.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc v1.45.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/sdk v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0
	go.opentelemetry.io/proto/otlp v1.11.0 // indirect
	go.yaml.in/yaml/v2 v2.4.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/oauth2 v0.36.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20260803160001-6ac0973c030d // indirect
)

replace github.com/codex-k8s/kodex/libs/go/controlplaneapi => ../../../libs/go/controlplaneapi

replace github.com/codex-k8s/kodex/libs/go/controlplaneclient => ../../../libs/go/controlplaneclient

replace github.com/codex-k8s/kodex/libs/go/eventing => ../../../libs/go/eventing

replace github.com/codex-k8s/kodex/libs/go/internalrpcauth => ../../../libs/go/internalrpcauth

replace github.com/codex-k8s/kodex/libs/go/i18n => ../../../libs/go/i18n

replace github.com/codex-k8s/kodex/libs/go/oidcidentity => ../../../libs/go/oidcidentity

replace github.com/codex-k8s/kodex/libs/go/oidcverifier => ../../../libs/go/oidcverifier

replace github.com/codex-k8s/kodex/libs/go/observability => ../../../libs/go/observability

replace github.com/codex-k8s/kodex/libs/go/serviceruntime => ../../../libs/go/serviceruntime

replace github.com/codex-k8s/kodex/libs/go/sttapi => ../../../libs/go/sttapi

replace github.com/codex-k8s/kodex/libs/go/securefile => ../../../libs/go/securefile

replace github.com/codex-k8s/kodex/libs/go/secretbrokerapi => ../../../libs/go/secretbrokerapi

replace github.com/codex-k8s/kodex/libs/go/grpcserver => ../../../libs/go/grpcserver

replace github.com/codex-k8s/kodex/libs/go/integrationpackage => ../../../libs/go/integrationpackage

replace github.com/codex-k8s/kodex/libs/go/emailbridgeapi => ../../../libs/go/emailbridgeapi

replace github.com/codex-k8s/kodex/libs/go/repositorybundle => ../../../libs/go/repositorybundle

replace github.com/codex-k8s/kodex/libs/go/runtimecontract => ../../../libs/go/runtimecontract

replace github.com/codex-k8s/kodex/libs/go/httpserver => ../../../libs/go/httpserver

replace github.com/codex-k8s/kodex/libs/go/sshcompose => ../../../libs/go/sshcompose

replace github.com/codex-k8s/kodex/libs/go/modelmeasurementwire => ../../../libs/go/modelmeasurementwire

replace github.com/codex-k8s/kodex/libs/go/managedkubernetes => ../../../libs/go/managedkubernetes

replace github.com/codex-k8s/kodex/libs/go/managedssh => ../../../libs/go/managedssh
