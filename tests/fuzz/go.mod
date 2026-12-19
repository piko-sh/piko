module piko.sh/piko/tests/fuzz

go 1.27.0

require (
	github.com/go-chi/chi/v5 v5.3.1
	github.com/stretchr/testify v1.12.1
	github.com/tdewolff/minify/v2 v2.24.15
	golang.org/x/mod v0.43.0
	golang.org/x/net v0.63.0
	golang.org/x/sync v0.25.0
	golang.org/x/sys v0.50.0
	piko.sh/fuzzkit v0.1.0
	piko.sh/json v0.1.1
	piko.sh/piko v0.0.0
	piko.sh/piko/wdk/browser v0.0.0
	piko.sh/piko/wdk/captcha/captcha_provider_hcaptcha v0.0.0
	piko.sh/piko/wdk/captcha/captcha_provider_recaptcha_v3 v0.0.0
	piko.sh/piko/wdk/captcha/captcha_provider_turnstile v0.0.0
	piko.sh/piko/wdk/interp/interp_piko_symbols v0.0.0
	piko.sh/piko/wdk/interp/interp_provider_pipit v0.0.0
	piko.sh/piko/wdk/markdown/markdown_provider_goldmark v0.0.0
	piko.sh/safeconv v0.2.0
	piko.sh/safedisk v0.4.0
)

require (
	charm.land/bubbletea/v2 v2.0.8 // indirect
	charm.land/lipgloss/v2 v2.0.5 // indirect
	github.com/ThreeDotsLabs/watermill v1.5.2 // indirect
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/bojanz/currency v1.4.4 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/charmbracelet/colorprofile v0.4.3 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20260803092147-8b693049ce2a // indirect
	github.com/charmbracelet/x/ansi v0.11.7 // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/chromedp/cdproto v0.0.0-20260804232424-e85f50dbfd32 // indirect
	github.com/chromedp/chromedp v0.16.0 // indirect
	github.com/chromedp/sysutil v1.1.0 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/cockroachdb/apd/v3 v3.2.3 // indirect
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/go-chi/cors v1.2.2 // indirect
	github.com/go-json-experiment/json v0.0.0-20260623181947-01eb4420fa68 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/go-text/typesetting v0.3.4 // indirect
	github.com/gobwas/httphead v0.1.0 // indirect
	github.com/gobwas/pool v0.2.1 // indirect
	github.com/gobwas/ws v1.4.0 // indirect
	github.com/google/btree v1.1.3 // indirect
	github.com/google/flatbuffers v25.12.19+incompatible // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/klauspost/compress v1.20.4 // indirect
	github.com/lithammer/shortuuid/v3 v3.0.7 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-runewidth v0.0.27 // indirect
	github.com/maypok86/otter/v2 v2.3.0 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/oklog/ulid v1.3.1 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/sony/gobreaker/v2 v2.4.0 // indirect
	github.com/stefanfritsch/goldmark-fences v1.0.0 // indirect
	github.com/tdewolff/parse/v2 v2.8.15 // indirect
	github.com/valyala/bytebufferpool v1.0.0 // indirect
	github.com/valyala/quicktemplate v1.8.0 // indirect
	github.com/xo/terminfo v0.0.0-20220910002029-abceb7e1c41e // indirect
	github.com/yuin/goldmark v1.8.5 // indirect
	github.com/yuin/goldmark-meta v1.1.0 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.47.0 // indirect
	go.opentelemetry.io/otel/log v1.47.0 // indirect
	go.opentelemetry.io/otel/metric v1.47.0 // indirect
	go.opentelemetry.io/otel/trace v1.47.0 // indirect
	go.uber.org/goleak v1.3.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/image v0.44.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/tools v0.53.1-0.20261126161324-9b1bd87ef490 // indirect
	gopkg.in/yaml.v2 v2.4.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	piko.sh/asmgen v0.7.0 // indirect
	piko.sh/goastutil v0.2.0 // indirect
	piko.sh/periwinkle v0.4.1 // indirect
	piko.sh/periwinkle/zstd v0.4.1 // indirect
	piko.sh/sharded v0.2.0 // indirect
	piko.sh/stablepool v0.3.0 // indirect
	piko.sh/vectormaths v0.6.0 // indirect
	pipit.sh/pipit v0.0.0-alpha.11 // indirect
	pipit.sh/pipit/sdk/link v0.0.0-alpha.11 // indirect
	pipit.sh/pipit/sdk/stdlib v0.0.0-alpha.11 // indirect
)

replace (
	piko.sh/piko => ../..
	piko.sh/piko/wdk/browser => ../../wdk/browser
	piko.sh/piko/wdk/captcha/captcha_provider_hcaptcha => ../../wdk/captcha/captcha_provider_hcaptcha
	piko.sh/piko/wdk/captcha/captcha_provider_recaptcha_v3 => ../../wdk/captcha/captcha_provider_recaptcha_v3
	piko.sh/piko/wdk/captcha/captcha_provider_turnstile => ../../wdk/captcha/captcha_provider_turnstile
	piko.sh/piko/wdk/interp/interp_piko_symbols => ../../wdk/interp/interp_piko_symbols
	piko.sh/piko/wdk/interp/interp_provider_pipit => ../../wdk/interp/interp_provider_pipit
	piko.sh/piko/wdk/markdown/markdown_provider_goldmark => ../../wdk/markdown/markdown_provider_goldmark
)
