// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package bootstrap

import (
	"context"
	"fmt"
	"net/http"

	cache_provider_mock "piko.sh/piko/internal/cache/cache_adapters/provider_mock"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/image/image_domain"
	"piko.sh/piko/internal/image/image_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_adapters"
	"piko.sh/piko/internal/premailer"
	"piko.sh/piko/internal/registry/registry_adapters"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/shutdown"
	storage_mock "piko.sh/piko/internal/storage/storage_adapters/provider_mock"
	"piko.sh/piko/internal/storage/storage_dto"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/wdk/events/events_provider_gochannel"
	"piko.sh/piko/wdk/media/image_provider_mock"
)

const (
	// mockProviderName is the name used to register mock providers in tests.
	mockProviderName = "mock"
)

// mockEmailTemplateService implements EmailTemplateService for testing. It returns empty
// content for tests that need a working email system without rendering real templates.
type mockEmailTemplateService struct{}

var (
	_ templater_domain.EmailTemplateService = (*mockEmailTemplateService)(nil)
)

// Render implements templater_domain.EmailTemplateService.
//
// Returns *templater_dto.RenderedEmailContent which contains simple mock content with
// basic HTML, suitable for testing.
// Returns error which is always nil in this mock.
func (*mockEmailTemplateService) Render(
	_ context.Context,
	_ *http.Request,
	_ string,
	_ any,
	_ *premailer.Options,
	_ bool,
) (*templater_dto.RenderedEmailContent, error) {
	return &templater_dto.RenderedEmailContent{
		HTML:               "<html><body>Mock Email</body></html>",
		PlainText:          "Mock Email",
		CSS:                "",
		AttachmentRequests: nil,
	}, nil
}

// InitialiseForTesting initialises Piko's global services with minimal dependencies
// suitable for unit and integration tests.
//
// Creates a fully mocked Piko environment with:
//   - In-memory cache provider (no Redis/external cache)
//   - In-memory storage provider (no S3/disk writes)
//   - In-memory registry (no metadata.db SQLite file)
//   - Mock email provider
//   - Mock email template service
//   - Mock image transformer
//   - In-memory event bus (Watermill GoChannel)
//
// This keeps tests fast, isolated, and free of any persistent state.
//
// Takes mockEmailProvider (EmailProviderPort) which provides a mock email sending
// implementation.
// Takes emailProviderName (string) which identifies the email provider for logging and
// debugging.
// Takes opts (...Option) which configure the container as the application does. Pass
// WithValidator here to enforce the same `validate:"..."` tags the served application
// enforces; without it a test accepts input production rejects.
//
// Returns *Container which provides access to services and cleanup methods. When the
// in-memory event provider fails to initialise the container is returned in a degraded
// state and subsequent calls to GetEventBus surface the underlying error.
func InitialiseForTesting(
	mockEmailProvider email_domain.EmailProviderPort,
	emailProviderName string,
	opts ...Option,
) *Container {
	container := NewContainer(opts...)
	ctx := container.GetAppContext()

	initialiseTestingRegistryService(ctx, container)
	initialiseTestingEmailService(container, mockEmailProvider, emailProviderName)
	initialiseTestingCacheService(ctx, container)
	initialiseTestingStorageService(container)
	initialiseTestingImageService(ctx, container)
	initialiseGlobalServices(container)

	return container
}

// initialiseTestingRegistryService sets up the registry service with in-memory mocks for
// testing.
//
// On failure to create or start the GoChannel provider, the container's eventBusErr is
// populated so callers of GetEventBus surface the cause; the container is returned in a
// degraded state rather than panicking.
//
// Takes container (*Container) which receives the mock registry service.
func initialiseTestingRegistryService(ctx context.Context, container *Container) {
	ctx, l := logger_domain.From(ctx, log)

	mockMetadataStore := registry_adapters.NewMockMetadataStore()
	mockBlobStore := registry_adapters.NewMockBlobStore()
	mockMetadataCache := registry_adapters.NewNoOpMetadataCache()

	goChannelConfig := events_provider_gochannel.DefaultConfig()
	goChannelProvider, err := events_provider_gochannel.NewGoChannelProvider(goChannelConfig)
	if err != nil {
		wrapped := fmt.Errorf("creating GoChannel provider for testing: %w", err)
		l.Error(ctx, "Failed to create GoChannel provider for testing", logger_domain.Error(err))
		container.eventBusErr = wrapped
		container.eventsProviderErr = wrapped
		container.eventBusOnce.Do(func() {})
		container.eventsProviderOnce.Do(func() {})
		return
	}

	if err := goChannelProvider.Start(ctx); err != nil {
		wrapped := fmt.Errorf("starting GoChannel provider for testing: %w", err)
		l.Error(ctx, "Failed to start GoChannel provider for testing", logger_domain.Error(err))
		container.eventBusErr = wrapped
		container.eventsProviderErr = wrapped
		container.eventBusOnce.Do(func() {})
		container.eventsProviderOnce.Do(func() {})
		return
	}

	mockEventBus := orchestrator_adapters.NewWatermillEventBus(
		goChannelProvider.Publisher(),
		goChannelProvider.Subscriber(),
		goChannelProvider.Router(),
	)

	shutdown.Register(ctx, "TestingEventsProvider", func(_ context.Context) error {
		return goChannelProvider.Close()
	})

	blobStores := map[string]registry_domain.BlobStore{
		mockProviderName: mockBlobStore,
	}

	mockRegistryService := registry_domain.NewRegistryService(
		mockMetadataStore,
		blobStores,
		mockEventBus,
		mockMetadataCache,
	)
	container.registryServiceOverride = mockRegistryService
}

// initialiseTestingEmailService sets up the email service with a mock provider for
// testing.
//
// Takes container (*Container) which holds the service dependencies.
// Takes mockEmailProvider (EmailProviderPort) which provides the mock email sender.
// Takes emailProviderName (string) which names the provider.
func initialiseTestingEmailService(container *Container, mockEmailProvider email_domain.EmailProviderPort, emailProviderName string) {
	if mockEmailProvider != nil {
		container.AddEmailProvider(emailProviderName, mockEmailProvider)
		container.SetEmailDefaultProvider(emailProviderName)
	}
	container.SetEmailTemplateService(&mockEmailTemplateService{})
}

// initialiseTestingCacheService sets up the cache service with a mock provider for
// testing.
//
// Takes container (*Container) which holds the application services.
func initialiseTestingCacheService(ctx context.Context, container *Container) {
	ctx, l := logger_domain.From(ctx, log)

	cacheService := cache_domain.NewService(mockProviderName)
	mockCacheProvider := cache_provider_mock.NewMockProvider()
	if err := cacheService.RegisterProvider(ctx, mockProviderName, mockCacheProvider); err != nil {
		l.Error(ctx, "Failed to register mock cache provider during testing initialisation", logger_domain.Error(err))
		_ = mockCacheProvider.Close()
		_ = cacheService.Close(ctx)
		return
	}

	container.SetCacheService(cacheService)
	shutdown.Register(ctx, "TestingCacheService", func(ctx context.Context) error {
		return cacheService.Close(ctx)
	})
}

// initialiseTestingStorageService sets up the storage service with a mock provider that
// stores data in memory.
//
// Takes container (*Container) which holds the service dependencies.
func initialiseTestingStorageService(container *Container) {
	mockStorageProvider := storage_mock.NewMockStorageProvider()
	container.AddStorageProvider(storage_dto.StorageProviderDefault, mockStorageProvider)
	container.SetStorageDefaultProvider(storage_dto.StorageProviderDefault)
}

// initialiseTestingImageService sets up the image service with a mock transformer for use
// in tests.
//
// Takes container (*Container) which holds the dependencies to set up.
func initialiseTestingImageService(ctx context.Context, container *Container) {
	_, l := logger_domain.From(ctx, log)

	mockImageTransformer := image_provider_mock.NewProvider()
	transformers := map[string]image_domain.TransformerPort{
		image_dto.ImageNameDefault: mockImageTransformer,
		mockProviderName:           mockImageTransformer,
	}
	mockImageService, err := image_domain.NewService(transformers, image_dto.ImageNameDefault, image_domain.DefaultServiceConfig())
	if err != nil {
		l.Error(ctx, "Failed to create mock image service during testing initialisation", logger_domain.Error(err))
		return
	}
	container.SetImageService(mockImageService)
}
