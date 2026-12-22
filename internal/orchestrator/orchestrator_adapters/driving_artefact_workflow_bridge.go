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

package orchestrator_adapters

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	// bridgeEventMaxAttempts limits retries for artefact events that cannot be read or
	// dispatched.
	bridgeEventMaxAttempts = 5

	// bridgeEventRetryDelay is the delay before the first retry of a failed artefact event;
	// each later retry waits twice as long.
	bridgeEventRetryDelay = 100 * time.Millisecond

	// logKeyArtefactID is the log field key for artefact identifiers.
	logKeyArtefactID = "artefactID"

	// logKeyEventType is the structured log key for the event type field.
	logKeyEventType = "eventType"

	// logKeyTopicCount is the log field key for the number of topics.
	logKeyTopicCount = "topicCount"

	// logKeyReference is the log field key for the related component name.
	logKeyReference = "reference"

	// reconcileBatchSize is how many artefacts ReconcileArtefacts reads from the registry in
	// one query.
	reconcileBatchSize = 256
)

// ArtefactWorkflowBridge is a driving adapter that listens for artefact events from the
// registry and dispatches compilation tasks to the orchestrator. It implements
// BridgeWithCounter and bridges the registry hexagon's domain events to the
// orchestrator's task system.
//
// Deduplication: Tasks are deduplicated at the database level using DeduplicationKey
// (artefactID:profileName). This limits to one active task exists per profile across all
// instances, supporting distributed deployments.
type ArtefactWorkflowBridge struct {
	// registryService provides access to the artefact registry for lookups.
	registryService registry_domain.RegistryService

	// orchestratorService manages the running of multi-step workflows.
	orchestratorService orchestrator_domain.OrchestratorService

	// taskDispatcher sends tasks to priority queues for processing at the same time.
	taskDispatcher orchestrator_domain.TaskDispatcher

	// eventBus sends events to handlers that have registered to receive them.
	eventBus orchestrator_domain.EventBus

	// eventGroup prevents duplicate processing of events for the same artefact.
	eventGroup singleflight.Group

	// emptyOutputs records profiles successfully built without variants; nil disables this
	// tracking.
	emptyOutputs *EmptyOutputs

	// refreshReadyVariant optionally reports whether a READY variant should be rebuilt
	// because generation metadata for it is missing; nil never rebuilds.
	refreshReadyVariant func(*registry_dto.ArtefactMeta, string) bool

	// refreshed records the variants already rebuilt at the request of
	// refreshReadyVariant.
	refreshed refreshedVariants

	// artefactEventsProcessed counts the number of artefact events fully handled. The daemon
	// uses this for flush detection: it waits until this count matches the registry's
	// published count before checking if the dispatcher is idle.
	artefactEventsProcessed atomic.Int64
}

// NewArtefactWorkflowBridge creates a new ArtefactWorkflowBridge with the given
// dependencies.
//
// Takes registry (RegistryService) which provides artefact registry access.
// Takes orchestrator (OrchestratorService) which manages workflow execution.
// Takes taskDispatcher (TaskDispatcher) which dispatches tasks to workers.
// Takes eventBus (EventBus) which handles event distribution.
//
// Takes opts (...BridgeOption) which configure optional behaviour.
//
// Returns *ArtefactWorkflowBridge which is ready for use.
func NewArtefactWorkflowBridge(
	registry registry_domain.RegistryService,
	orchestrator orchestrator_domain.OrchestratorService,
	taskDispatcher orchestrator_domain.TaskDispatcher,
	eventBus orchestrator_domain.EventBus,
	opts ...BridgeOption,
) *ArtefactWorkflowBridge {
	bridge := &ArtefactWorkflowBridge{
		registryService:         registry,
		orchestratorService:     orchestrator,
		taskDispatcher:          taskDispatcher,
		eventBus:                eventBus,
		emptyOutputs:            nil,
		refreshReadyVariant:     nil,
		refreshed:               refreshedVariants{},
		eventGroup:              singleflight.Group{},
		artefactEventsProcessed: atomic.Int64{},
	}
	for _, opt := range opts {
		opt(bridge)
	}
	if registry, ok := taskDispatcher.(orchestrator_domain.RequirementRegistry); ok {
		registry.RegisterRequirementFactory(ExecutorNameArtefactCompiler, bridge.compileRequirement)
	}
	return bridge
}

// Listen starts listening for artefact events from the provided EventBus, automatically
// detecting handler-based subscription support for efficient Ack/Nack semantics.
//
// Behaviour: blocks until the context is cancelled. For proper initialisation ordering,
// use StartListening() instead which sets up subscriptions synchronously and returns
// immediately.
//
// When using handler-based subscription:
//   - Messages are processed by Watermill's router
//   - Returning nil from the handler Acks the message
//   - Returning error from the handler Nacks the message
//   - Singleflight provides idempotent processing per artefact
//
// Takes bus (orchestrator_domain.EventBus) which provides the event source to subscribe
// to.
func (b *ArtefactWorkflowBridge) Listen(ctx context.Context, bus orchestrator_domain.EventBus) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.Listen",
		logger_domain.String(logKeyReference, "eventBus"),
	)
	defer span.End()

	b.listenWithHandler(ctx, bus)
}

// StartListening sets up subscriptions synchronously and returns immediately, providing a
// wait function that blocks until the context is cancelled so that subscriptions are
// established before any events are published.
//
// Usage: wait, err := bridge.StartListening(ctx, bus)
//
//	if err != nil {
//	    return err
//	}
//
// go wait() // Block in goroutine until shutdown This is the preferred method over
// Listen() for proper initialisation ordering.
//
// Takes bus (orchestrator_domain.EventBus) which provides the event source to subscribe
// to.
//
// Returns wait (func()) which blocks until the context is cancelled.
// Returns err (error) when subscription setup fails.
func (b *ArtefactWorkflowBridge) StartListening(ctx context.Context, bus orchestrator_domain.EventBus) (wait func(), err error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.StartListening",
		logger_domain.String(logKeyReference, "eventBus"),
	)
	defer span.End()

	return b.setupHandlerSubscriptions(ctx, bus)
}

// ArtefactEventsProcessed returns the number of artefact events fully processed. Used for
// pipeline flush detection - the daemon waits until this equals the registry's published
// count before checking if the dispatcher is idle.
//
// Returns int64 which is the count of fully processed artefact events.
func (b *ArtefactWorkflowBridge) ArtefactEventsProcessed() int64 {
	return b.artefactEventsProcessed.Load()
}

// ReconcileArtefacts dispatches the work required by the given artefacts, reading them
// from the registry reconcileBatchSize at a time so a large registry costs few queries.
// An artefact that no longer exists is skipped.
//
// Takes artefactIDs ([]string) which identifies the artefacts to re-check.
//
// Returns int which is the number of tasks dispatched.
// Returns error which joins the batches that could not be read and the artefacts whose
// work could not be dispatched.
func (b *ArtefactWorkflowBridge) ReconcileArtefacts(ctx context.Context, artefactIDs []string) (int, error) {
	dispatched := 0
	var failures []error
	for batch := range slices.Chunk(artefactIDs, reconcileBatchSize) {
		if err := ctx.Err(); err != nil {
			return dispatched, err
		}
		artefacts, err := b.registryService.GetMultipleArtefacts(ctx, batch)
		if err != nil {
			failures = append(failures, fmt.Errorf("reading %d artefacts from %q: %w", len(batch), batch[0], err))
			continue
		}
		for _, artefact := range artefacts {
			count, err := b.evaluateAndDispatchProfiles(ctx, artefact, buildVariantStatusMap(artefact.ActualVariants))
			dispatched += count
			if err != nil {
				failures = append(failures, err)
			}
		}
	}
	return dispatched, errors.Join(failures...)
}

// UnbuiltProfiles reports desired profiles with no ready variant whose dependencies are
// all ready.
//
// Takes artefactIDs ([]string) which identifies the artefacts to inspect.
//
// Returns map[string][]string which maps each artefact ID to its unbuilt profile names.
// Returns error which joins the artefacts that could not be read.
func (b *ArtefactWorkflowBridge) UnbuiltProfiles(ctx context.Context, artefactIDs []string) (map[string][]string, error) {
	unbuilt := make(map[string][]string)
	var failures []error
	for _, artefactID := range artefactIDs {
		artefact, err := b.registryService.GetArtefact(ctx, artefactID)
		if errors.Is(err, registry_domain.ErrArtefactNotFound) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("reading artefact %q: %w", artefactID, err))
			continue
		}
		variantStatus := buildVariantStatusMap(artefact.ActualVariants)
		for i := range artefact.DesiredProfiles {
			profile := &artefact.DesiredProfiles[i]
			if b.profileAlreadyReady(artefact, variantStatus, profile.Name) ||
				b.emptyOutputs.BuiltEmpty(artefact, profile.Name, profile.Profile.DependsOn.First()) {
				continue
			}
			if len(findMissingDependencies(&profile.Profile.DependsOn, variantStatus)) > 0 {
				continue
			}
			unbuilt[artefactID] = append(unbuilt[artefactID], profile.Name)
		}
	}
	return unbuilt, errors.Join(failures...)
}

// compileRequirement rebuilds the requirement check of a compile task from its payload,
// for a compile task dispatched without one, such as a rerun created when the task
// holding its key settled.
//
// Takes task (*orchestrator_domain.Task) which is the compile task.
//
// Returns orchestrator_domain.DispatchRequirement which reports whether its profile still
// needs building, or nil when the payload does not name one.
func (b *ArtefactWorkflowBridge) compileRequirement(task *orchestrator_domain.Task) orchestrator_domain.DispatchRequirement {
	artefactID := payloadString(task.Payload, "artefactID")
	profileName := payloadString(task.Payload, "desiredProfileName")
	if artefactID == "" || profileName == "" {
		return nil
	}
	return b.profileDispatchRequirement(artefactID, profileName)
}

// setupHandlerSubscriptions establishes handler-based subscriptions synchronously and
// returns a wait function that blocks until context cancellation.
//
// Cancelling ctx ends the subscription.
//
// Takes bus (orchestrator_domain.EventBus) which provides handler-based event
// subscription.
//
// Returns func() which blocks until the context is cancelled.
// Returns error when subscribing to any artefact topic fails.
func (b *ArtefactWorkflowBridge) setupHandlerSubscriptions(ctx context.Context, bus orchestrator_domain.EventBus) (func(), error) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.setupHandlerSubscriptions")
	defer span.End()

	l.Trace(ctx, "Subscribing to artefact events with handler",
		logger_domain.Int(logKeyTopicCount, len(registry_domain.ArtefactTopics)))

	for _, topic := range registry_domain.ArtefactTopics {
		topicCopy := topic
		err := bus.SubscribeWithHandler(ctx, topicCopy, func(eventCtx context.Context, event orchestrator_domain.Event) error {
			l.Trace(ctx, "Received artefact event",
				logger_domain.String(logKeyTopic, topicCopy),
				logger_domain.String(logKeyEventType, string(event.Type)),
				logger_domain.Int("payloadSize", len(event.Payload)))

			BridgeEventsProcessedCount.Add(eventCtx, 1)

			return b.handleEventWithAck(eventCtx, event)
		})

		if err != nil {
			l.ReportError(ctx, span, err, "Failed to subscribe with handler",
				logger_domain.String(logKeyTopic, topicCopy))
			BridgeEventHandlingErrorCount.Add(ctx, 1)
			return nil, fmt.Errorf("subscribing to topic %q: %w", topicCopy, err)
		}

		l.Trace(ctx, "Subscribed to topic", logger_domain.String(logKeyTopic, topicCopy))
	}

	l.Internal(ctx, "Handler subscriptions established",
		logger_domain.Int(logKeyTopicCount, len(registry_domain.ArtefactTopics)),
		logger_domain.Strings("topics", registry_domain.ArtefactTopics))

	return func() {
		<-ctx.Done()
		l.Trace(ctx, "Context cancelled, handler subscriptions will be cleaned up by EventBus")
	}, nil
}

// listenWithHandler subscribes to artefact events using handler-based semantics for
// proper Ack/Nack support.
//
// Preferred when using a Watermill-backed event bus. Unlike channel-based subscription,
// Watermill's GoChannel does not support wildcard patterns. Subscribes to each topic in
// registry_domain.ArtefactTopics explicitly.
//
// Takes bus (orchestrator_domain.EventBus) which provides the event bus with
// handler-based subscription support.
func (b *ArtefactWorkflowBridge) listenWithHandler(ctx context.Context, bus orchestrator_domain.EventBus) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.listenWithHandler")
	defer span.End()

	l.Trace(ctx, "Subscribing to artefact events with handler",
		logger_domain.Int(logKeyTopicCount, len(registry_domain.ArtefactTopics)))

	for _, topic := range registry_domain.ArtefactTopics {
		topicCopy := topic
		err := bus.SubscribeWithHandler(ctx, topicCopy, func(eventCtx context.Context, event orchestrator_domain.Event) error {
			l.Trace(ctx, "Received event via handler",
				logger_domain.String(logKeyTopic, topicCopy),
				logger_domain.String(logKeyEventType, string(event.Type)),
				logger_domain.Int("payloadSize", len(event.Payload)))

			BridgeEventsProcessedCount.Add(eventCtx, 1)

			return b.handleEventWithAck(eventCtx, event)
		})

		if err != nil {
			l.ReportError(ctx, span, err, "Failed to subscribe with handler",
				logger_domain.String(logKeyTopic, topicCopy))
			BridgeEventHandlingErrorCount.Add(ctx, 1)
			return
		}

		l.Trace(ctx, "Subscribed to topic", logger_domain.String(logKeyTopic, topicCopy))
	}

	l.Internal(ctx, "Handler subscriptions established",
		logger_domain.Int(logKeyTopicCount, len(registry_domain.ArtefactTopics)),
		logger_domain.Strings("topics", registry_domain.ArtefactTopics))

	<-ctx.Done()
	l.Trace(ctx, "Context cancelled, handler subscriptions will be cleaned up by EventBus")
}

// handleEventWithAck wraps handleEvent to return Ack or Nack signals.
//
// Takes event (orchestrator_domain.Event) which contains the event to process.
//
// Returns error when the message should be Nacked for redelivery; returns nil to Ack when
// the message was processed or is not valid.
func (b *ArtefactWorkflowBridge) handleEventWithAck(ctx context.Context, event orchestrator_domain.Event) error {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.handleEventWithAck",
		logger_domain.String(logKeyEventType, string(event.Type)),
	)
	defer span.End()

	artefactID, ok := event.Payload[logKeyArtefactID].(string)
	if !ok || artefactID == "" {
		l.Warn(ctx, "Received event with missing or invalid artefactID, Acking to prevent redelivery")
		BridgeEventHandlingErrorCount.Add(ctx, 1)
		return nil
	}

	b.handleEvent(ctx, event)

	return nil
}

// handleEvent processes an artefact workflow event.
//
// Takes event (orchestrator_domain.Event) which contains the event type and payload with
// artefact details.
func (b *ArtefactWorkflowBridge) handleEvent(ctx context.Context, event orchestrator_domain.Event) {
	b.handleEventAttempt(ctx, event, 1)
}

// handleEventAttempt processes an artefact event with delayed retries for transient
// failures.
//
// The event is counted as processed only after success or exhausted retries.
//
// Takes event (orchestrator_domain.Event) which contains the event type and payload with
// artefact details.
// Takes attempt (int) which is the attempt number, starting at 1.
func (b *ArtefactWorkflowBridge) handleEventAttempt(ctx context.Context, event orchestrator_domain.Event, attempt int) {
	ctx, l := logger_domain.From(ctx, log)
	ctx, span, l := l.Span(ctx, "ArtefactWorkflowBridge.handleEvent",
		logger_domain.String(logKeyReference, "artefactEvent"),
		logger_domain.String(logKeyEventType, string(event.Type)),
		logger_domain.Int("payloadSize", len(event.Payload)),
	)
	defer span.End()

	l.Trace(ctx, "Processing artefact event",
		logger_domain.String(logKeyEventType, string(event.Type)),
		logger_domain.Field("payload", event.Payload))

	startTime := time.Now()

	artefactID, ok := event.Payload[logKeyArtefactID].(string)
	if !ok || artefactID == "" {
		l.Warn(ctx, "Received event with missing or invalid artefactID",
			logger_domain.Field("payload", event.Payload))
		l.ReportError(ctx, span, errors.New("missing or invalid artefactID"), "Missing or invalid artefactID")
		BridgeEventHandlingErrorCount.Add(ctx, 1)
		return
	}

	l = l.With(logger_domain.String(logKeyArtefactID, artefactID))
	sfKey := string(event.Type) + ":" + artefactID

	_, err, _ := b.eventGroup.Do(sfKey, func() (any, error) {
		return b.processArtefactEvent(ctx, span, event, artefactID)
	})

	if err != nil && attempt < bridgeEventMaxAttempts && isRetryableBridgeError(err) && ctx.Err() == nil {
		delay := bridgeEventRetryDelay << (attempt - 1)
		l.Warn(ctx, "Artefact event failed; handling it again",
			logger_domain.Error(err),
			logger_domain.Int("attempt", attempt),
			logger_domain.Duration("retryIn", delay))
		BridgeEventRetryCount.Add(ctx, 1)
		time.AfterFunc(delay, func() {
			b.handleEventAttempt(context.WithoutCancel(ctx), event, attempt+1)
		})
		return
	}

	b.finaliseEventHandling(ctx, span, err, artefactID, startTime)
}

// isRetryableBridgeError reports whether handling an artefact event again may succeed.
//
// Takes err (error) which is the failure.
//
// Returns bool which is false for a deleted artefact or a stopped dispatcher, which no
// retry can change, and true otherwise.
func isRetryableBridgeError(err error) bool {
	return !errors.Is(err, registry_domain.ErrArtefactNotFound) &&
		!errors.Is(err, orchestrator_domain.ErrDispatcherStopped)
}

// processArtefactEvent handles the main logic for processing an artefact event within
// singleflight.
//
// Takes span (trace.Span) which records tracing data for this operation.
// Takes event (orchestrator_domain.Event) which contains the event to process.
// Takes artefactID (string) which identifies the artefact to process.
//
// Returns any which is always nil.
// Returns error when fetching the artefact fails or a profile's task could not be
// dispatched for a reason that may pass.
func (b *ArtefactWorkflowBridge) processArtefactEvent(
	ctx context.Context,
	span trace.Span,
	event orchestrator_domain.Event,
	artefactID string,
) (any, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Singleflight: Processing unique artefact event",
		logger_domain.String("key", string(event.Type)+":"+artefactID))

	if event.Type == registry_domain.EventArtefactDeleted {
		l.Trace(ctx, "Artefact deleted, no further processing needed")
		span.SetStatus(codes.Ok, "Artefact deleted, no further processing needed")
		return nil, nil
	}

	artefact, err := b.fetchArtefact(ctx, artefactID)
	if err != nil {
		l.ReportError(ctx, span, err, "Failed to get artefact after receiving event")
		BridgeArtefactFetchErrorCount.Add(ctx, 1)
		BridgeEventHandlingErrorCount.Add(ctx, 1)
		return nil, fmt.Errorf("fetching artefact %q: %w", artefactID, err)
	}

	variantStatus := buildVariantStatusMap(artefact.ActualVariants)

	l.Trace(ctx, "Evaluating desired profiles",
		logger_domain.Int("profileCount", len(artefact.DesiredProfiles)),
		logger_domain.Int("existingVariantCount", len(artefact.ActualVariants)),
	)
	span.SetAttributes(
		attribute.Int("variantCount", len(artefact.ActualVariants)),
		attribute.Int("profileCount", len(artefact.DesiredProfiles)),
	)

	tasksDispatched, err := b.evaluateAndDispatchProfiles(ctx, artefact, variantStatus)
	span.SetAttributes(attribute.Int("tasksDispatched", tasksDispatched))

	return nil, err
}

// fetchArtefact retrieves artefact details from the registry and records fetch timing
// metrics.
//
// Takes artefactID (string) which identifies the artefact to fetch.
//
// Returns *registry_dto.ArtefactMeta which contains the artefact details.
// Returns error when the registry service fails to retrieve the artefact.
func (b *ArtefactWorkflowBridge) fetchArtefact(
	ctx context.Context,
	artefactID string,
) (*registry_dto.ArtefactMeta, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "Fetching artefact details from registry")

	var artefact *registry_dto.ArtefactMeta
	var fetchErr error

	err := l.RunInSpan(ctx, "FetchArtefact", func(ctx context.Context) error {
		fetchStartTime := time.Now()
		artefact, fetchErr = b.registryService.GetArtefact(ctx, artefactID)
		BridgeArtefactFetchDuration.Record(ctx, float64(time.Since(fetchStartTime).Milliseconds()))
		if fetchErr != nil {
			return fmt.Errorf("fetching artefact %q from registry: %w", artefactID, fetchErr)
		}
		return nil
	})

	return artefact, err
}

// evaluateAndDispatchProfiles iterates over all desired profiles and dispatches tasks for
// eligible ones.
//
// Takes artefact (*registry_dto.ArtefactMeta) which provides the artefact metadata
// containing the desired profiles to evaluate.
// Takes variantStatus (map[string]registry_dto.VariantStatus) which maps variant names to
// their current status.
//
// Returns int which is the number of tasks successfully dispatched.
// Returns error which joins the dispatch failures that may pass, so the event is handled
// again; profiles already dispatched are deduplicated on the next attempt.
func (b *ArtefactWorkflowBridge) evaluateAndDispatchProfiles(
	ctx context.Context,
	artefact *registry_dto.ArtefactMeta,
	variantStatus map[string]registry_dto.VariantStatus,
) (int, error) {
	tasksDispatched := 0
	var failures []error

	for i := range artefact.DesiredProfiles {
		np := &artefact.DesiredProfiles[i]
		dispatched, err := b.evaluateAndDispatchProfile(ctx, artefact, np.Name, &np.Profile, variantStatus)
		if dispatched {
			tasksDispatched++
		}
		if err != nil {
			failures = append(failures, err)
		}
	}

	return tasksDispatched, errors.Join(failures...)
}

// evaluateAndDispatchProfile evaluates a single profile and dispatches a task if
// dependencies are met.
//
// Takes artefact (*registry_dto.ArtefactMeta) which provides the artefact metadata to
// evaluate.
// Takes profileName (string) which identifies the profile to evaluate.
// Takes profile (registry_dto.DesiredProfile) which specifies the desired profile
// configuration.
// Takes variantStatus (map[string]registry_dto.VariantStatus) which provides the current
// status of all variants.
//
// Returns bool which is true if a task was successfully dispatched.
// Returns error when the task could not be dispatched for a reason that may pass.
func (b *ArtefactWorkflowBridge) evaluateAndDispatchProfile(
	ctx context.Context,
	artefact *registry_dto.ArtefactMeta,
	profileName string,
	profile *registry_dto.DesiredProfile,
	variantStatus map[string]registry_dto.VariantStatus,
) (bool, error) {
	ctx, l := logger_domain.From(ctx, log)
	profileCtx, profileSpan, profileLogger := l.Span(ctx, "EvaluateProfile",
		logger_domain.String("profile", profileName),
		logger_domain.String("capability", profile.CapabilityName),
	)
	defer profileSpan.End()

	dedupKey := artefact.ID + ":" + profileName

	if b.profileAlreadyReady(artefact, variantStatus, profileName) ||
		b.emptyOutputs.BuiltEmpty(artefact, profileName, profile.DependsOn.First()) {
		profileLogger.Trace(profileCtx, "Profile already built, skipping",
			logger_domain.String("payloadKeyDeduplicationKey", dedupKey))
		return false, nil
	}

	missingDependencies := findMissingDependencies(&profile.DependsOn, variantStatus)
	if len(missingDependencies) > 0 {
		profileLogger.Trace(profileCtx, "Dependencies not met, skipping",
			logger_domain.String("payloadKeyDeduplicationKey", dedupKey),
			logger_domain.Field("missing", missingDependencies))
		profileSpan.SetAttributes(attribute.StringSlice("missingDependencies", missingDependencies))
		return false, nil
	}

	return b.dispatchProfileTask(profileCtx, profileSpan, artefact, profileName, profile, dedupKey)
}

// dispatchProfileTask creates and sends a compilation task for the given profile.
//
// Takes span (trace.Span) which records tracing data.
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact to compile.
// Takes profileName (string) which identifies the target profile.
// Takes profile (registry_dto.DesiredProfile) which defines the compilation settings.
// Takes dedupKey (string) which prevents duplicate tasks.
//
// Returns bool which is true when the task was sent, or false when the task already
// exists, is no longer required, or sending failed.
// Returns error when sending failed for a reason that may pass, such as a full backlog or
// a failed store write.
func (b *ArtefactWorkflowBridge) dispatchProfileTask(
	ctx context.Context,
	span trace.Span,
	artefact *registry_dto.ArtefactMeta,
	profileName string,
	profile *registry_dto.DesiredProfile,
	dedupKey string,
) (bool, error) {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace(ctx, "All dependencies met, dispatching task",
		logger_domain.String("payloadKeyDeduplicationKey", dedupKey),
		logger_domain.String("artefactID", artefact.ID),
		logger_domain.String("profileName", profileName))

	task := orchestrator_domain.NewTask("artefact.compiler", map[string]any{
		"artefactID":         artefact.ID,
		"sourceVariantID":    profile.DependsOn.First(),
		"desiredProfileName": profileName,
		"capabilityToRun":    profile.CapabilityName,
		"capabilityParams":   profile.Params.ToMap(),
	})
	task.WorkflowID = artefact.ID
	task.Config.Priority = b.mapPriority(profile.Priority)
	task.DeduplicationKey = dedupKey
	task.Payload[payloadKeyTaskID] = task.ID

	required := b.profileDispatchRequirement(artefact.ID, profileName)
	if err := b.taskDispatcher.DispatchIfRequired(ctx, task, required); err != nil {
		if errors.Is(err, orchestrator_domain.ErrDuplicateTask) {
			l.Trace(ctx, "Task already exists for profile, skipping duplicate",
				logger_domain.String(payloadKeyDeduplicationKey, dedupKey))
			orchestrator_domain.TaskDeduplicationBlockedCount.Add(ctx, 1)
			return false, nil
		}
		if errors.Is(err, orchestrator_domain.ErrTaskNotRequired) {
			l.Trace(ctx, "Profile was built after it was evaluated, skipping dispatch",
				logger_domain.String(payloadKeyDeduplicationKey, dedupKey))
			return false, nil
		}
		l.ReportError(ctx, span, err, "Failed to dispatch task to priority topic")
		BridgeTaskDispatchErrorCount.Add(ctx, 1)
		return false, fmt.Errorf("dispatching profile %q of artefact %q: %w", profileName, artefact.ID, err)
	}

	l.Trace(ctx, "Task dispatched successfully",
		logger_domain.String("taskID", task.ID),
		logger_domain.String(payloadKeyDeduplicationKey, dedupKey))
	BridgeTasksDispatchedCount.Add(ctx, 1)
	return true, nil
}

// profileDispatchRequirement returns the check the dispatcher runs once the profile's
// deduplication key is claimed.
//
// The decision to dispatch was taken from an artefact snapshot read when the event
// arrived. A task for the same profile may have finished since then, freeing the key, in
// which case the snapshot is stale and dispatching would build the profile twice. The
// check re-reads the artefact so the decision is confirmed against state that no other
// task for the profile can change any more.
//
// Takes artefactID (string) which identifies the artefact to re-read.
// Takes profileName (string) which names the profile to confirm.
//
// Returns orchestrator_domain.DispatchRequirement which reports whether the profile still
// needs building.
func (b *ArtefactWorkflowBridge) profileDispatchRequirement(artefactID, profileName string) orchestrator_domain.DispatchRequirement {
	return func(ctx context.Context) (bool, error) {
		current, err := b.registryService.GetArtefact(ctx, artefactID)
		if errors.Is(err, registry_domain.ErrArtefactNotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("re-reading artefact %q before dispatch: %w", artefactID, err)
		}
		return b.shouldBuildProfile(current, profileName) && !b.profileBuiltEmpty(current, profileName), nil
	}
}

// profileBuiltEmpty reports whether a desired profile was built from the artefact's
// current source and produced no output.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the artefact's current state.
// Takes profileName (string) which names the profile.
//
// Returns bool which is true when the profile is complete although it has no variant.
func (b *ArtefactWorkflowBridge) profileBuiltEmpty(artefact *registry_dto.ArtefactMeta, profileName string) bool {
	for i := range artefact.DesiredProfiles {
		desired := &artefact.DesiredProfiles[i]
		if desired.Name == profileName {
			return b.emptyOutputs.BuiltEmpty(artefact, profileName, desired.Profile.DependsOn.First())
		}
	}
	return false
}

// finaliseEventHandling records metrics and updates span status after event processing
// completes.
//
// Takes span (trace.Span) which receives status updates and timing data.
// Takes err (error) which shows whether event handling succeeded.
// Takes artefactID (string) which identifies the artefact for logging.
// Takes startTime (time.Time) which marks when processing began for metrics.
func (b *ArtefactWorkflowBridge) finaliseEventHandling(
	ctx context.Context,
	span trace.Span,
	err error,
	artefactID string,
	startTime time.Time,
) {
	ctx, l := logger_domain.From(ctx, log)
	if err != nil {
		l.Error(ctx, "Event handling failed inside singleflight",
			logger_domain.String(logKeyArtefactID, artefactID),
			logger_domain.Error(err))
		span.SetStatus(codes.Error, "Event handling failed")
	} else {
		span.SetStatus(codes.Ok, "Event handled successfully")
	}

	duration := time.Since(startTime)
	BridgeEventHandlingDuration.Record(ctx, float64(duration.Milliseconds()))
	span.SetAttributes(attribute.Int64("totalDurationMs", duration.Milliseconds()))

	b.artefactEventsProcessed.Add(1)
}

// mapPriority converts a registry profile priority to a task priority.
//
// Takes priority (registry_dto.ProfilePriority) which is the source priority.
//
// Returns orchestrator_domain.TaskPriority which is the mapped task priority.
func (*ArtefactWorkflowBridge) mapPriority(priority registry_dto.ProfilePriority) orchestrator_domain.TaskPriority {
	switch priority {
	case registry_dto.PriorityNeed:
		return orchestrator_domain.PriorityHigh
	case registry_dto.PriorityWant:
		return orchestrator_domain.PriorityLow
	default:
		return orchestrator_domain.PriorityNormal
	}
}

// buildVariantStatusMap indexes effective statuses by variant ID (see
// effectiveVariantStatus).
//
// The variants are grouped by ID and each ID's active variant is found once, so the work
// grows in line with the number of variants.
//
// Takes variants ([]registry_dto.Variant) which provides the variants to index.
//
// Returns map[string]registry_dto.VariantStatus which maps each variant ID to its status
// value.
func buildVariantStatusMap(variants []registry_dto.Variant) map[string]registry_dto.VariantStatus {
	groups := make(map[string][]int, len(variants))
	for i := range variants {
		id := variants[i].VariantID
		groups[id] = append(groups[id], i)
	}
	active := make(map[string]*registry_dto.Variant, len(groups))
	for id, indexes := range groups {
		active[id] = activeVariantOfGroup(variants, id, indexes)
	}
	variantStatus := make(map[string]registry_dto.VariantStatus, len(groups))
	for id, indexes := range groups {
		variantStatus[id] = effectiveVariantStatus(variants, indexes, active)
	}
	return variantStatus
}

// activeVariantOfGroup returns the active variant among the variants that share one ID.
//
// Takes variants ([]registry_dto.Variant) which holds the artefact's variants.
// Takes id (string) which is the shared variant ID.
// Takes indexes ([]int) which lists, in order, where the ID's variants sit in variants.
//
// Returns *registry_dto.Variant which points into variants.
func activeVariantOfGroup(variants []registry_dto.Variant, id string, indexes []int) *registry_dto.Variant {
	if len(indexes) == 1 {
		return &variants[indexes[0]]
	}
	group := make([]registry_dto.Variant, len(indexes))
	for position, index := range indexes {
		group[position] = variants[index]
	}
	chosen := registry_dto.ActiveVariantByID(group, id)
	for position := range group {
		if &group[position] == chosen {
			return &variants[indexes[position]]
		}
	}
	return chosen
}

// effectiveVariantStatus returns the build status of one variant ID.
//
// The ID is READY when any of its variants is READY and was built from the content its
// active parent holds now, whatever release layer it belongs to. Otherwise the status is
// that of the ID's active variant (registry_dto.ActiveVariantByID, the registry's
// precedence rule), with a READY one reported STALE because its parent has moved on, for
// example when the source changed while a task building the variant was still running.
//
// Takes variants ([]registry_dto.Variant) which holds the artefact's variants.
// Takes indexes ([]int) which lists where the ID's variants sit in variants.
// Takes active (map[string]*registry_dto.Variant) which maps every variant ID of the
// artefact to its active variant.
//
// Returns registry_dto.VariantStatus which is the ID's effective status.
func effectiveVariantStatus(
	variants []registry_dto.Variant, indexes []int, active map[string]*registry_dto.Variant,
) registry_dto.VariantStatus {
	for _, index := range indexes {
		variant := &variants[index]
		if variant.Status == registry_dto.VariantStatusReady && !builtFromOutdatedParent(active, variant) {
			return registry_dto.VariantStatusReady
		}
	}
	current := active[variants[indexes[0]].VariantID]
	if current.Status == registry_dto.VariantStatusReady {
		return registry_dto.VariantStatusStale
	}
	return current.Status
}

// builtFromOutdatedParent checks a derived variant against its active parent.
//
// Takes active (map[string]*registry_dto.Variant) which maps each variant ID to its
// active variant.
// Takes variant (*registry_dto.Variant) which supplies the recorded parent ID and hash.
//
// Returns bool which is true when a derived variant was built by an older version of its
// producing capability, names a missing parent, or names a parent whose content hash has
// changed.
func builtFromOutdatedParent(active map[string]*registry_dto.Variant, variant *registry_dto.Variant) bool {
	if variant.Kind != registry_dto.KindDerived {
		return false
	}
	transform := &variant.Transform
	if transform.CapabilityVersion != capabilities_dto.Version(capabilities_dto.Capability(transform.CapabilityName)) {
		return true
	}
	parentID := transform.ParentVariantID
	if parentID == "" {
		return false
	}
	parent := active[parentID]
	return parent == nil || parent.ContentHash != variant.Transform.ParentContentHash
}

// isProfileAlreadyReady checks if a profile variant exists and is ready.
//
// Takes variantStatus (map[string]registry_dto.VariantStatus) which maps profile names to
// their current status.
// Takes profileName (string) which identifies the profile to check.
//
// Returns bool which is true when the profile exists and has ready status. Variants are
// only created with ready status after task completion. Database-level deduplication
// using DeduplicationKey handles the race window between task dispatch and variant
// creation.
func isProfileAlreadyReady(variantStatus map[string]registry_dto.VariantStatus, profileName string) bool {
	currentStatus, exists := variantStatus[profileName]
	return exists && currentStatus == registry_dto.VariantStatusReady
}

// profileNeedsBuild reports whether an artefact profile remains desired, its variant is
// not READY, and every dependency is READY.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the current artefact state.
// Takes profileName (string) which names the profile to check.
//
// Returns bool which is true when the profile should be built now.
func profileNeedsBuild(artefact *registry_dto.ArtefactMeta, profileName string) bool {
	variantStatus := buildVariantStatusMap(artefact.ActualVariants)
	return !isProfileAlreadyReady(variantStatus, profileName) &&
		desiredProfileBuildable(artefact, variantStatus, profileName)
}

// desiredProfileBuildable reports whether a profile is still desired and every one of its
// dependencies is READY.
//
// Takes artefact (*registry_dto.ArtefactMeta) which is the current artefact state.
// Takes variantStatus (map[string]registry_dto.VariantStatus) which maps variant IDs to
// their status.
// Takes profileName (string) which names the profile to check.
//
// Returns bool which is true when the profile could be built now.
func desiredProfileBuildable(
	artefact *registry_dto.ArtefactMeta,
	variantStatus map[string]registry_dto.VariantStatus,
	profileName string,
) bool {
	for i := range artefact.DesiredProfiles {
		desired := &artefact.DesiredProfiles[i]
		if desired.Name == profileName {
			return len(findMissingDependencies(&desired.Profile.DependsOn, variantStatus)) == 0
		}
	}
	return false
}

// findMissingDependencies returns a list of dependency IDs that are not ready.
//
// Takes dependsOn (*registry_dto.Dependencies) which contains the dependencies to check.
// Takes variantStatus (map[string]registry_dto.VariantStatus) which provides the current
// status of each variant.
//
// Returns []string which contains the IDs of dependencies that do not exist or are not in
// a ready state.
func findMissingDependencies(dependsOn *registry_dto.Dependencies, variantStatus map[string]registry_dto.VariantStatus) []string {
	var missingDependencies []string
	for depID := range dependsOn.All() {
		depStatus, depExists := variantStatus[depID]
		if !depExists || depStatus != registry_dto.VariantStatusReady {
			missingDependencies = append(missingDependencies, depID)
		}
	}
	return missingDependencies
}
