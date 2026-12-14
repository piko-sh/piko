module testmodule

go 1.27.0

require (
	github.com/sethvargo/go-envconfig v1.4.3
	piko.sh/piko v0.0.0
	piko.sh/piko/wdk/llm/llm_provider_zoltai v0.0.0
	piko.sh/piko/wdk/markdown/markdown_provider_goldmark v0.0.0
	piko.sh/piko/wdk/validation/validation_provider_playground v0.0.0
)

require (
	github.com/ThreeDotsLabs/watermill v1.5.2 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/bojanz/currency v1.4.4 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/cockroachdb/apd/v3 v3.2.3 // indirect
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/gabriel-vasile/mimetype v1.4.16 // indirect
	github.com/go-chi/chi/v5 v5.3.1 // indirect
	github.com/go-chi/cors v1.2.2 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-playground/locales v0.14.1 // indirect
	github.com/go-playground/universal-translator v0.18.1 // indirect
	github.com/go-playground/validator/v10 v10.30.3 // indirect
	github.com/go-text/typesetting v0.3.4 // indirect
	github.com/google/btree v1.1.3 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/leodido/go-urn v1.5.0 // indirect
	github.com/lithammer/shortuuid/v3 v3.0.7 // indirect
	github.com/maypok86/otter/v2 v2.3.0 // indirect
	github.com/oklog/ulid v1.3.1 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/sony/gobreaker/v2 v2.4.0 // indirect
	github.com/stefanfritsch/goldmark-fences v1.0.0 // indirect
	github.com/stretchr/testify v1.12.1 // indirect
	github.com/tdewolff/minify/v2 v2.24.15 // indirect
	github.com/tdewolff/parse/v2 v2.8.15 // indirect
	github.com/valyala/bytebufferpool v1.0.0 // indirect
	github.com/valyala/quicktemplate v1.8.0 // indirect
	github.com/yuin/goldmark v1.8.5 // indirect
	github.com/yuin/goldmark-meta v1.1.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/image v0.44.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/tools v0.53.1-0.20261126161324-9b1bd87ef490 // indirect
	gopkg.in/yaml.v2 v2.4.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	piko.sh/goastutil v0.2.0 // indirect
	piko.sh/json v0.1.1 // indirect
	piko.sh/periwinkle v0.4.1 // indirect
	piko.sh/periwinkle/zstd v0.4.1 // indirect
	piko.sh/safeconv v0.2.0 // indirect
	piko.sh/safedisk v0.4.0 // indirect
	piko.sh/sharded v0.2.0 // indirect
	piko.sh/stablepool v0.3.0 // indirect
	piko.sh/vectormaths v0.6.0 // indirect
)

replace (
	piko.sh/piko => ../../../../
	piko.sh/piko/wdk/llm/llm_provider_zoltai => ../../../../wdk/llm/llm_provider_zoltai
	piko.sh/piko/wdk/markdown/markdown_provider_goldmark => ../../../../wdk/markdown/markdown_provider_goldmark
	piko.sh/piko/wdk/validation/validation_provider_playground => ../../../../wdk/validation/validation_provider_playground
)
