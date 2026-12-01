---
title: LLM API
description: Completion, embedding, memory, RAG, cost, budget, and rate-limit APIs for language-model providers.
nav:
  sidebar:
    section: "reference"
    subsection: "services"
    order: 140
---

# LLM API

Piko's LLM service gives one interface over Anthropic, OpenAI, Gemini, Grok, Mistral, Ollama, Voyage and Zolt.ai. It supports plain completions, streaming, tool calling, structured JSON, embeddings, retrieval-augmented generation (RAG), cost tracking, budgets, rate limits and response caching. For task recipes, see [how to use LLMs, embeddings and RAG](../how-to/llm-and-embeddings.md).

## Service

The service is the entry point for every request, and the package provides two ways to obtain one:

| Function | Returns |
|---|---|
| `llm.NewService(defaultProviderName string, opts ...ServiceOption) Service` | Constructs a new service. |
| `llm.GetDefaultService() (Service, error)` | Returns the bootstrap-configured service. |

## Builders

Requests are built with fluent builders, which the package constructs from an explicit service or from the default one:

```go
func NewCompletionBuilder(service Service) *CompletionBuilder
func NewCompletionBuilderFromDefault() (*CompletionBuilder, error)
func NewEmbeddingBuilder(service Service) *EmbeddingBuilder
func NewEmbeddingBuilderFromDefault() (*EmbeddingBuilder, error)
```

Fluent setters on `CompletionBuilder` include `.Model(...)`, `.Messages(...)`, `.Tools(...)`, `.ResponseFormat(...)`, `.Temperature(...)` and `.MaxTokens(...)`. Two terminal methods run the request, where `.Do(ctx)` returns a `*CompletionResponse` and `.Stream(ctx)` returns a channel of `StreamEvent` values. `.RAG(namespace, topK, opts...)` attaches retrieval, and `.WithVectorContext(results)` supplies context that you have already fetched. Further setters cover tool choice, top-p, stop sequences, seeds, retries, fallback providers, caching and per-call cost limits (`.BudgetScope(...)` and `.MaxCost(...)`), and [`wdk/llm/facade.go`](https://github.com/piko-sh/piko/blob/master/wdk/llm/facade.go) holds the complete list.

## Message helpers

```go
NewSystemMessage(content string) Message
NewUserMessage(content string) Message
NewAssistantMessage(content string) Message
NewToolResultMessage(toolCallID, content string) Message
NewUserMessageWithImages(content string, images ...ContentPart) Message
NewUserMessageWithImageURL(content string, url, detail string) Message
NewUserMessageWithImageData(content string, data []byte, mimeType, detail string) Message
```

## Tools and structured output

Tool definitions and tool-choice values come from the following constructors:

```go
NewFunctionTool(name, description string, params JSONSchema) ToolDefinition
NewStrictFunctionTool(name, description string, params JSONSchema) ToolDefinition
ToolChoiceAuto() ToolChoice
ToolChoiceNone() ToolChoice
ToolChoiceRequired() ToolChoice
ToolChoiceSpecific(name string) ToolChoice
```

`JSONSchemaDefinition` and `JSONSchema` describe response formats. A `ResponseFormat` whose `Type` is `ResponseFormatJSONSchema` and whose `JSONSchema` field holds a schema forces a structured output.

## Cost and budget

| Function | Purpose |
|---|---|
| `NewCostCalculator()` | Cost calculator with the default pricing table. |
| `NewCostCalculatorWithPricing(table *PricingTable)` | Cost calculator with a custom pricing table. |
| `NewBudgetManager(store, calculator)` | Enforces spending limits. |
| `DefaultPricingTable` | The shipped pricing table. |

`BudgetStorePort` persists spending counters, and a `cache.Cache` or a custom store can back it.

## Rate limiting

| Function | Purpose |
|---|---|
| `NewRateLimiter(store, opts...)` | Per-model, per-user or global rate limit. |
| `RateLimiterStorePort` | Interface that stores the rate limiter's counters. |
| `WithRateLimiterClock(clk)` | Injects a test clock. |

## Response cache

`NewCacheManager(store, defaultTTL)` returns a manager that short-circuits completions whose inputs match a previously cached request.

`CacheStorePort.Get` returns a copy of the entry and `Set` stores a copy. Metadata maps are copied one level deep, so nested values can stay shared. An in-memory entry's `HitCount` counts reads within its process, although concurrent readers may see an earlier count. Remote providers decode a new entry on each read, so their count does not carry over.

To read or remove an entry stored with a custom `CacheConfig.Key`, pass `manager.CustomKey(provider, model, key)` to `CacheManager.Get` or `CacheManager.Delete`. The key includes the provider and model.

## Memory

Conversation memory keeps earlier messages available to later requests, and the package provides three strategies for it.

| Function | Purpose |
|---|---|
| `NewBufferMemory(store, opts...)` | Fixed-size conversation buffer. |
| `NewWindowMemory(store, opts...)` | Token-window buffer. |
| `NewSummaryMemory(store, service, config)` | LLM-summarised long history. |

## Retrieval-augmented generation

| Function | Purpose |
|---|---|
| `NewVectorStore(factory, opts...)` | Creates a [cache-backed vector store](#vector-store-options). |
| `Service.NewIngest(namespace) *IngestBuilder` | Method on `Service`, not a top-level function. Returns a fluent builder that loads, splits, transforms and vectorises documents into `namespace`. |
| `NewRecursiveFSLoader(fsys, patterns...)` | Filesystem document loader. |
| `NewRecursiveCharacterSplitter(chunkSize, overlap) (SplitterPort, error)` | Token-agnostic chunker. Returns an error when `chunkSize` or `overlap` are invalid. |
| `NewMarkdownSplitter(chunkSize, overlap, opts...) (SplitterPort, error)` | Markdown-aware chunker. Returns an error when configuration is invalid. |
| `StripFrontmatter()`, `ExtractFrontmatter(opts...)` | Frontmatter transforms. |
| `PrependChunkContext()` | Attaches chunk position metadata. |
| `LLMQueryRewriter(opts...)` | Multi-query expansion. |

`CompletionBuilder.RAG(namespace, topK, opts...)` attaches RAG to a completion, and it accepts the `WithRAGQuery`, `WithRAGMinScore`, `WithRAGFilter`, `WithRAGEmbeddingProvider`, `WithRAGEmbeddingModel`, `WithRAGQueryRewriter` and `WithRAGHybridSearch` options.

### Vector store options

`NewVectorStore` takes a `CacheFactory`, which creates the backing cache when a namespace is created or first used. Concurrent requests for the same namespace share one creation.

`WithVectorStoreMaxFilteredCandidates(n)` caps how many ranked candidates a filtered or thresholded search inspects, and the default is 10,000.

A vector must be non-empty, with finite values and a representable magnitude. When a namespace declares a dimension, the vector must also have that length.

## Errors

The package exports the following sentinel errors, which callers can match with `errors.Is`:

`ErrProviderNotFound`, `ErrNoDefaultProvider`, `ErrProviderAlreadyExists`, `ErrStreamingNotSupported`, `ErrToolsNotSupported`, `ErrStructuredOutputNotSupported`, `ErrEmptyMessages`, `ErrEmptyModel`, `ErrInvalidTemperature`, `ErrInvalidTopP`, `ErrInvalidMaxTokens`, `ErrBudgetExceeded`, `ErrRateLimited`, `ErrMaxCostExceeded`, `ErrUnknownModelPrice`, `ErrProviderOverloaded`, `ErrProviderTimeout`, `ErrConversationNotFound`.

## Providers

Each backend lives in its own sub-package, as the following table shows.

| Sub-package | Backend |
|---|---|
| `llm_provider_anthropic` | Claude models. |
| `llm_provider_openai` | OpenAI GPT and o-series. |
| `llm_provider_gemini` | Google Gemini. |
| `llm_provider_grok` | xAI Grok. |
| `llm_provider_mistral` | Mistral. |
| `llm_provider_ollama` | Local Ollama. |
| `llm_provider_voyage` | Voyage AI embeddings. |
| `llm_provider_zoltai` | Zolt.ai. |

### Ollama

`llm_provider_ollama.NewOllamaProvider(config)` performs no network requests or process startup. The first request connects to the server, starting `ollama serve` if `AutoStart` permits it. `Start(ctx)` and `EnsureModels(ctx)` allow explicit initialisation before requests arrive.

`Config` contains the following lifecycle limits.

| Field | Default | Purpose |
|---|---|---|
| `StartupTimeout` | 30 seconds | Wait for a spawned server to answer health checks. |
| `ProbeTimeout` | 2 seconds | Each health or reachability request. |
| `StopGracePeriod` | 5 seconds | Time allowed for a managed server to exit after an interrupt, before Piko terminates it. |

#### Image fetching

A non-nil `Config.ImageFetch` enables fetching image URLs from messages. Destinations must have publicly routable addresses, so the provider rejects loopback, private, link-local and cloud metadata destinations. Inline image data does not need URL fetching, and the following fields limit each fetch.

| `ImageFetchConfig` field | Default | Purpose |
|---|---|---|
| `MaxImages` | 8 | Maximum image URLs per request. The provider rejects excess URLs before downloading any image. |
| `MaxBytes` | 20 MiB | Maximum bytes per image. |
| `Timeout` | 30 seconds | Time limit for each image fetch. |
| `MaxRedirects` | 5 | Maximum redirects per fetch. A negative value rejects all redirects. |

## Bootstrap options

| Option | Purpose |
|---|---|
| `piko.WithLLMProvider(name, provider)` | Registers a completion provider. |
| `piko.WithDefaultLLMProvider(name)` | Marks the default completion provider. |
| `piko.WithEmbeddingProvider(name, provider)` | Registers an embedding provider. |
| `piko.WithDefaultEmbeddingProvider(name)` | Marks the default embedding provider. |
| `piko.WithLLMService(service)` | Registers a fully configured service. |

## See also

- [How to use LLMs, embeddings and RAG](../how-to/llm-and-embeddings.md) for RAG and streaming recipes.
- [Scenario 020: M3E recipe app](../../examples/scenarios/020_m3e_recipe_app/) uses completions.
