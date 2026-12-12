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

package daemon_adapters

import (
	"context"
	"errors"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/daemon/daemon_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/templater/templater_domain"
	"piko.sh/piko/internal/templater/templater_dto"
)

const (
	// logFieldCause is the structured log key for a context cancellation or timeout cause.
	logFieldCause = "cause"
)

// partialRenderParams groups the state needed to render a probed partial response.
type partialRenderParams struct {
	// Dependencies holds the shared HTTP handler dependencies.
	Dependencies *daemon_domain.HTTPHandlerDependencies

	// Entry describes the partial route being served.
	Entry templater_domain.PageEntryView

	// Config holds the website configuration.
	Config *config.WebsiteConfig

	// Probe carries the partial probe result and link headers.
	Probe *templater_dto.PageProbeResult

	// Span records tracing attributes and errors for the request.
	Span trace.Span

	// PartialDef identifies the partial template to render.
	PartialDef templater_dto.PageDefinition
}

// handlePartialRequest probes and renders a partial route. The default Cache-Control is
// private, no-cache.
//
// Takes w (http.ResponseWriter) which receives the rendered response.
// Takes request (*http.Request) which is the incoming HTTP request.
// Takes dependencies (*daemon_domain.HTTPHandlerDependencies) which provides shared
// handler dependencies.
// Takes entry (templater_domain.PageEntryView) which describes the partial route being
// served.
// Takes websiteConfig (*config.WebsiteConfig) which provides website configuration.
func handlePartialRequest(
	w http.ResponseWriter, request *http.Request, dependencies *daemon_domain.HTTPHandlerDependencies,
	_ templater_domain.ManifestStoreView, entry templater_domain.PageEntryView, websiteConfig *config.WebsiteConfig,
) {
	setDefaultCacheControl(w.Header(), headerValCachePrivateNoCache)

	ctx, span := tracer.Start(request.Context(), "handlePartialRequest")
	recordRequestSpanAttributes(span, entry.GetOriginalPath(), request)
	defer span.End()
	ctx, l := logger_domain.From(ctx, log)

	routePath := entry.GetRoutePattern()
	partialRequestCount.Add(ctx, 1, cachedAddOptions(routePath, request.Method)...)
	l.Trace(ctx, "Handling partial request")

	partialDef := templater_dto.PageDefinition{
		OriginalPath:   entry.GetOriginalPath(),
		NormalisedPath: routePath,
		TemplateHTML:   "",
	}

	recording := span.IsRecording()
	var probeDurMs, renderDurMs int64
	if recording {
		defer func() {
			span.SetAttributes(
				attribute.Int64("probeDuration", probeDurMs),
				attribute.Int64("renderDuration", renderDurMs),
			)
		}()
	}

	ctx = dependencies.Templater.PinRunner(ctx)
	probeStartTime := nowIfRecording(recording)
	partialProbe, err := dependencies.Templater.ProbePartial(ctx, partialDef, request, websiteConfig)
	probeDurMs = sinceMsIfRecording(recording, probeStartTime)
	if err != nil {
		handlePartialProbeError(ctx, w, err, entry, span)
		return
	}

	renderDurMs = renderPartialAndRespond(ctx, w, request, partialRenderParams{
		Dependencies: dependencies,
		Entry:        entry,
		Config:       websiteConfig,
		Probe:        &partialProbe,
		Span:         span,
		PartialDef:   partialDef,
	})
}

// renderPartialAndRespond writes the HTML response for a probed partial.
//
// On HTTP/2, the probe's Link headers are sent as 103 Early Hints only when the render
// wrote nothing, which matches the page path.
//
// Takes w (http.ResponseWriter) which receives the response.
// Takes request (*http.Request) which supplies the request to render.
// Takes params (partialRenderParams) which supplies the route and probe result.
//
// Returns int64 which is the elapsed render time in milliseconds, or zero when tracing is
// inactive.
func renderPartialAndRespond(
	ctx context.Context, w http.ResponseWriter, request *http.Request,
	params partialRenderParams,
) int64 {
	headers := w.Header()
	headers[headerContentType] = headerValContentTypeHTML
	headers[headerXPPResponseSupport] = headerValFragmentPatch

	tracker := getResponseTracker(w)
	defer putResponseTracker(tracker)

	recording := params.Span.IsRecording()
	renderStartTime := nowIfRecording(recording)
	err := params.Dependencies.Templater.RenderPartial(ctx, templater_domain.RenderRequest{
		Page:           params.PartialDef,
		Writer:         tracker,
		Response:       tracker,
		Request:        request,
		IsFragment:     parseFragmentParam(request),
		WebsiteConfig:  params.Config,
		ProbeData:      params.Probe.ProbeData,
		AutoLocaleHead: nil,
	})
	renderDurMs := sinceMsIfRecording(recording, renderStartTime)
	if err != nil {
		handlePartialRenderError(ctx, w, request, err, params.Entry, params.Span, tracker.started)
		return renderDurMs
	}

	if !tracker.started {
		if len(params.Probe.LinkHeaders) > 0 && request.ProtoMajor >= 2 && sendSpecificEarlyHints(w, request, params.Probe.LinkHeaders) {
			params.Span.SetStatus(codes.Ok, "Partial rendered successfully")
			return renderDurMs
		}
		w.WriteHeader(http.StatusOK)
	}

	params.Span.SetStatus(codes.Ok, "Partial rendered successfully")
	return renderDurMs
}

// handlePartialProbeError records a failed probe and sends HTTP 500.
//
// Takes w (http.ResponseWriter) which receives the error response.
// Takes err (error) which is the error to handle.
// Takes entry (templater_domain.PageEntryView) which provides the path for logging.
// Takes span (trace.Span) which records the error for tracing.
func handlePartialProbeError(
	ctx context.Context, w http.ResponseWriter, err error,
	entry templater_domain.PageEntryView, span trace.Span,
) {
	ctx, l := logger_domain.From(ctx, log)

	l.Error(ctx, "Error probing partial", logger_domain.String(logFieldError, err.Error()),
		logger_domain.String(logFieldOriginalPath, entry.GetOriginalPath()))
	span.RecordError(err)
	span.SetStatus(codes.Error, "Error probing partial")
	requestErrorCount.Add(ctx, 1)
	http.Error(w, errMessageInternalServer, http.StatusInternalServerError)
}

// handlePartialRenderError handles redirects first and logs cancellations without sending
// an error response. Other errors are recorded and sent only if the response has not
// started.
//
// Takes w (http.ResponseWriter) which receives the error or redirect response.
// Takes request (*http.Request) which holds the incoming HTTP request.
// Takes err (error) which is the error that occurred during rendering.
// Takes entry (templater_domain.PageEntryView) which provides page context for logging.
// Takes span (trace.Span) which records the error for tracing.
// Takes responseStarted (bool) which reports whether headers or body bytes were already
// committed to the client.
func handlePartialRenderError(
	ctx context.Context, w http.ResponseWriter, request *http.Request,
	err error, entry templater_domain.PageEntryView, span trace.Span, responseStarted bool,
) {
	ctx, l := logger_domain.From(ctx, log)

	if redirectErr, isRedirect := templater_dto.IsRedirect(err); isRedirect {
		handleRedirect(ctx, w, request, &redirectErr.Metadata, span)
		return
	}

	if handleRenderCancellation(ctx, err, "Partial", entry.GetOriginalPath()) {
		return
	}

	l.Error(ctx, "Error during partial stream rendering", logger_domain.String(logFieldError, err.Error()),
		logger_domain.String(logFieldOriginalPath, entry.GetOriginalPath()))
	span.RecordError(err)
	span.SetStatus(codes.Error, "Error during partial stream")
	requestErrorCount.Add(ctx, 1)

	if responseStarted || w == nil {
		return
	}

	statusCode := extractErrorStatusCode(err)
	if writeDevErrorFallback(ctx, w, statusCode, err.Error()) {
		return
	}
	http.Error(w, http.StatusText(statusCode), statusCode)
}

// handleRenderCancellation logs rendering cancellations and timeouts.
//
// Takes err (error) which is the render error to inspect.
// Takes kind (string) which labels the render target ("Page" or "Partial").
// Takes originalPath (string) which identifies the template path for logging.
//
// Returns bool which is true when err was a cancellation or deadline error and was
// handled.
func handleRenderCancellation(ctx context.Context, err error, kind, originalPath string) bool {
	ctx, l := logger_domain.From(ctx, log)
	switch {
	case errors.Is(err, context.Canceled):
		cause := context.Cause(ctx)
		if cause == nil {
			cause = err
		}
		l.Trace(ctx, kind+" rendering cancelled (client disconnected)",
			logger_domain.String(logFieldOriginalPath, originalPath),
			logger_domain.String(logFieldCause, cause.Error()))
		return true
	case errors.Is(err, context.DeadlineExceeded):
		cause := context.Cause(ctx)
		if cause == nil {
			cause = err
		}
		l.Warn(ctx, kind+" rendering timed out",
			logger_domain.String(logFieldOriginalPath, originalPath),
			logger_domain.String(logFieldCause, cause.Error()))
		return true
	default:
		return false
	}
}
