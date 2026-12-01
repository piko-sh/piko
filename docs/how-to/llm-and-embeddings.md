---
title: How to use LLMs, embeddings, and RAG
description: Register LLM and embedding providers, run completions, stream responses, and ingest documents into a vector store for retrieval.
nav:
  sidebar:
    section: "how-to"
    subsection: "services"
    order: 130
---

# How to use LLMs, embeddings, and RAG

Piko ships a Go LLM service that wraps any provider implementing the `llm.ProviderPort` interface, such as OpenAI, Anthropic, a local Ollama server or your own adapter. Embeddings, which turn text into vectors of numbers, follow the same pattern. Retrieval-augmented generation (RAG) pairs embeddings with a vector store so that a completion can draw on your own documents. This guide covers the common patterns, and the [LLM API reference](../reference/llm-api.md) lists the full API.

## Register an LLM provider

Pass each provider instance to `piko.New`, and name the default with `piko.WithDefaultLLMProvider`, because Piko does not pick one for you:

```go
import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/llm/llm_provider_openai"
    "piko.sh/piko/wdk/llm/llm_provider_anthropic"
)

openaiProvider, err := llm_provider_openai.NewOpenAIProvider(llm_provider_openai.Config{APIKey: apiKey})
if err != nil {
    panic(err)
}
anthropicProvider, err := llm_provider_anthropic.NewAnthropicProvider(llm_provider_anthropic.Config{APIKey: anthropicKey})
if err != nil {
    panic(err)
}

ssr := piko.New(
    piko.WithLLMProvider("openai", openaiProvider),
    piko.WithLLMProvider("anthropic", anthropicProvider),
    piko.WithDefaultLLMProvider("anthropic"),
)
```

For embeddings, use `piko.WithEmbeddingProvider(name, provider)` and `piko.WithDefaultEmbeddingProvider(name)`. A provider that handles both completions and embeddings, such as OpenAI, can serve as both, or you can register a separate embedding adapter, such as Voyage alongside an Anthropic completion provider.

## Run a completion

Get the default service with `llm.GetDefaultService()` and send a completion request from your action:

```go
package chat

import (
    "piko.sh/piko"
    "piko.sh/piko/wdk/llm"
)

type ChatInput struct {
    Prompt string `json:"prompt" validate:"required"`
}

type ChatResponse struct {
    Reply string `json:"reply"`
}

type ChatAction struct {
    piko.ActionMetadata
}

func (a *ChatAction) Call(input ChatInput) (ChatResponse, error) {
    svc, err := llm.GetDefaultService()
    if err != nil {
        return ChatResponse{}, piko.Errorf(
            "the assistant service is unavailable",
            "get llm service: %w", err,
        )
    }

    resp, err := svc.Complete(a.Ctx(), &llm.CompletionRequest{
        Messages: []llm.Message{
            {Role: llm.RoleUser, Content: input.Prompt},
        },
    })
    if err != nil {
        return ChatResponse{}, piko.Errorf(
            "sorry, the assistant is unavailable",
            "llm completion failed: %w", err,
        )
    }

    return ChatResponse{Reply: resp.Choices[0].Message.Content}, nil
}
```

`Complete(ctx, req)` sends the request to the default provider. To pick a specific provider, use `CompleteWithProvider(ctx, "anthropic", req)`, and to build the request step by step, use the fluent builder `svc.NewCompletion().System(...).User(...).Temperature(...).Do(ctx)`.

## Stream completions

For long responses, call `Stream` and read each token from the event channel as it arrives:

```go
events, err := svc.Stream(a.Ctx(), req)
if err != nil {
    return ChatResponse{}, err
}

for event := range events {
    if event.Type != llm.StreamEventChunk || event.Chunk == nil || event.Chunk.Delta == nil {
        continue
    }
    if event.Chunk.Delta.Content == nil {
        continue
    }
    token := *event.Chunk.Delta.Content
    _ = token
}
```

Combine this with the [streaming-action pattern](actions/streaming-with-sse.md) to send tokens straight to the browser as they arrive.

## Generate embeddings

Call `Embed` with the text to turn into a vector, and the default embedding provider handles the request:

```go
svc, err := llm.GetDefaultService()
if err != nil {
    return err
}

resp, err := svc.Embed(a.Ctx(), &llm.EmbeddingRequest{
    Input: []string{"the text to embed"},
})
if err != nil {
    return err
}

vector := resp.FirstEmbedding().Vector
```

## Ingest documents for RAG

Piko's RAG support combines an embedding provider with a vector store, which holds the vectors and searches them by similarity. Ingestion needs a vector store, so create one with `llm.NewVectorStore(...)` and attach it with `svc.SetVectorStore(store)` before you ingest anything. The [LLM API reference](../reference/llm-api.md#vector-store-options) describes its options.

Then ingest documents through the builder, which loads, optionally transforms, splits and embeds them in one pass:

```go
svc, _ := llm.GetDefaultService()

splitter, err := llm.NewMarkdownSplitter(500, 50)
if err != nil {
    return err
}

if err := svc.NewIngest("docs").
    FromDirectory("./content", "**/*.md").
    Splitter(splitter).
    Do(a.Ctx()); err != nil {
    return err
}
```

`FromDirectory` reads files from disk, while `FromFS` accepts any `fs.FS`, such as an `embed.FS`. Chain `Transform(...)` to pre-process each document, for example to strip front matter or clean up markup, and `PostSplitTransform(...)` to enrich or filter individual chunks. Piko embeds every chunk with the default embedding provider and stores it in the vector store under the namespace `"docs"`.

For one-off additions, `svc.AddText(ctx, namespace, id, content)` is shorter.

## Retrieve and augment

To answer a question from your documents, embed the user's question, search the vector store, and feed the matches into a completion. The completion builder accepts both the message helpers `User`, `System` and `Assistant` and the retrieved context:

```go
embedResp, err := svc.Embed(a.Ctx(), &llm.EmbeddingRequest{
    Input: []string{input.Prompt},
})
if err != nil {
    return ChatResponse{}, err
}

store := svc.GetVectorStore()
search, err := store.Search(a.Ctx(), &llm.VectorSearchRequest{
    Namespace: "docs",
    Vector:    embedResp.FirstEmbedding().Vector,
    TopK:      5,
})
if err != nil {
    return ChatResponse{}, err
}

resp, err := svc.NewCompletion().
    WithVectorContext(search.Results).
    User(input.Prompt).
    Do(a.Ctx())
```

`WithVectorContext` adds the retrieved chunks as system context, then `User` adds the prompt, so the completion sees both the user message and the most relevant passages from the `docs` namespace.

## Budgets, rate limits, and caching

A budget caps how much a scope may spend, and a rate limit caps how many requests and tokens it may use per minute. You set them per scope with `svc.SetBudget(scope, config)` and `svc.SetRateLimits(scope, rpm, tpm)`, and Piko checks them for every completion that names that scope. Set a budget for a scope with `SetBudget`:

```go
budget := &llm.BudgetConfig{
    MaxDailySpend: maths.NewMoneyFromString("10.00", "USD"),
    MaxTotalSpend: maths.NewMoneyFromString("100.00", "USD"),
}
svc.SetBudget("project:alpha", budget)
```

Name the scope on the completion builder with `BudgetScope`. A completion that would exceed the budget fails with `llm.ErrBudgetExceeded`, so check for it and show a friendly message:

```go
resp, err := svc.NewCompletion().
    BudgetScope("project:alpha").
    User(input.Prompt).
    Do(a.Ctx())
if errors.Is(err, llm.ErrBudgetExceeded) {
    return ChatResponse{}, piko.NewError("this feature is temporarily unavailable", err)
}
```

A plain `svc.Complete(ctx, req)` call names no scope, so no budget or rate limit applies to it. To see how much a scope has left, call `svc.GetBudgetStatus(ctx, scope)`.

To cache identical completion requests on a custom service, attach a cache manager with `svc.SetCacheManager(...)`. Cached hits do not count against the budget.

The default service keeps its response cache and budget store in each process. To share cached responses and a budget across instances, register a shared remote cache provider and select it with `piko.WithLLMCacheProvider("redis")`. The in-memory response cache holds up to 256 MiB by default, which you can change with `piko.WithLLMCacheMaxBytes`, and it never caches a response larger than 8 MiB.

## See also

- [LLM API reference: response cache](../reference/llm-api.md#response-cache) for cache keys and ownership rules.
- [Bootstrap options reference: LLM and embeddings](../reference/bootstrap-options.md#llm-and-embedding).
- [How to stream action responses with SSE](actions/streaming-with-sse.md) for forwarding token streams to the browser.
