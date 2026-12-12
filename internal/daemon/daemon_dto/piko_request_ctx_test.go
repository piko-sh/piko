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

package daemon_dto

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/wdk/maths"
)

func TestReleasePikoRequestCtx_ClearsRequestScopedFields(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	pctx.AnalyticsActionName = "docsearch.ask"
	pctx.AnalyticsEventName = "checkout.completed"
	pctx.UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)"
	pctx.CookieAccumulator = "cookie-acc"
	pctx.CookieAccumulatorGeneration = 7

	ReleasePikoRequestCtx(pctx)

	assert.Empty(t, pctx.AnalyticsActionName)
	assert.Empty(t, pctx.AnalyticsEventName)
	assert.Empty(t, pctx.UserAgent)
	assert.Nil(t, pctx.CookieAccumulator)
	assert.Zero(t, pctx.CookieAccumulatorGeneration)
}

func TestAcquirePikoRequestCtx_StartsFromZero(t *testing.T) {
	first := AcquirePikoRequestCtx()
	first.AnalyticsActionName = "docsearch.ask"
	first.UserAgent = "TestAgent/1.0"
	ReleasePikoRequestCtx(first)

	second := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(second)

	require.NotNil(t, second)
	assert.Empty(t, second.AnalyticsActionName)
	assert.Empty(t, second.UserAgent)
}

func TestPikoRequestCtx_ResetClearsEveryField(t *testing.T) {
	pctx := &PikoRequestCtx{}
	fillExportedFields(t, pctx)
	pctx.userAgentClassified = true

	pctx.reset()

	value := reflect.ValueOf(pctx).Elem()
	for index := range value.NumField() {
		field := value.Type().Field(index)
		if !field.IsExported() {
			continue
		}
		assert.True(t, value.Field(index).IsZero(),
			"reset left %s populated, so the next request would inherit it", field.Name)
	}
	assert.False(t, pctx.userAgentClassified,
		"a stale classification would describe the previous request's client")
}

func fillExportedFields(t *testing.T, pctx *PikoRequestCtx) {
	t.Helper()

	value := reflect.ValueOf(pctx).Elem()
	for index := range value.NumField() {
		field := value.Type().Field(index)
		if !field.IsExported() {
			continue
		}

		target := value.Field(index)
		switch field.Type.Kind() {
		case reflect.String:
			target.SetString("set")
		case reflect.Bool:
			target.SetBool(true)
		case reflect.Int:
			target.SetInt(1)
		case reflect.Uint64:
			target.SetUint(1)
		case reflect.Map:
			target.Set(reflect.ValueOf(map[string]string{"key": "value"}))
		case reflect.Interface:

			if field.Type.NumMethod() == 0 {
				target.Set(reflect.ValueOf(any("set")))

				continue
			}
			recorder := reflect.ValueOf(httptest.NewRecorder())
			require.Truef(t, recorder.Type().Implements(field.Type),
				"field %s is an interface this check cannot populate", field.Name)
			target.Set(recorder)
		case reflect.Pointer:
			target.Set(reflect.New(field.Type.Elem()))
		default:
			require.Failf(t, "unhandled field kind",
				"field %s has kind %s, which this check cannot populate", field.Name, field.Type.Kind())
		}
	}
}

func TestPikoRequestCtx_AnalyticsWritesAreConcurrencySafe(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)
	pctx.UserAgent = "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0.0.0"

	const writers = 8
	started := make(chan struct{})
	done := make(chan struct{}, writers)

	for writer := range writers {
		go func() {
			defer func() { done <- struct{}{} }()
			<-started
			pctx.SetAnalyticsProperty("key", "value", 64)
			pctx.SetAnalyticsAction("action")
			pctx.SetAnalyticsEvent("event")
			pctx.SetAnalyticsRevenue(new(maths.NewMoneyFromString("1.00", "GBP")))
			_ = pctx.UserAgentClass()
			_ = writer
		}()
	}

	close(started)
	for range writers {
		<-done
	}

	assert.Equal(t, "value", pctx.AnalyticsProperties["key"])
	assert.Equal(t, "Chrome", pctx.UserAgentClass().Browser)
}

func TestPikoRequestCtx_SetAnalyticsPropertyBoundsDistinctKeys(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)

	require.True(t, pctx.SetAnalyticsProperty("first", "1", 2))
	require.True(t, pctx.SetAnalyticsProperty("second", "2", 2))

	assert.False(t, pctx.SetAnalyticsProperty("third", "3", 2),
		"a new key past the limit is refused")
	assert.True(t, pctx.SetAnalyticsProperty("first", "updated", 2),
		"an existing key stays writable once the limit is reached")
	assert.Equal(t, "updated", pctx.AnalyticsProperties["first"])
}

func TestPikoRequestCtx_UserAgentClassIsDerivedOnce(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)
	pctx.UserAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) Version/17.0 Safari/605.1"

	first := pctx.UserAgentClass()

	pctx.UserAgent = "curl/8.0"

	assert.Equal(t, first, pctx.UserAgentClass())
}

func TestPikoRequestCtx_ResetClearsUnexportedState(t *testing.T) {
	pctx := &PikoRequestCtx{}
	pctx.StoreCachedLogger("logger")
	pctx.StorePinnedRunner("runner")
	pctx.detached = true

	pctx.reset()

	assert.Nil(t, pctx.CachedLoggerValue(), "a cached logger is bound to the previous request")
	assert.Nil(t, pctx.PinnedRunnerValue(), "a pinned runner is bound to the previous request")
	assert.False(t, pctx.hasCachedLogger.Load())
	assert.False(t, pctx.hasPinnedRunner.Load())
	assert.False(t, pctx.detached)
}

func TestPikoRequestCtx_StoreCachedLoggerKeepsTheFirstLogger(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)

	const callers = 8
	stored := make([]any, callers)
	var waitGroup sync.WaitGroup
	for caller := range callers {
		waitGroup.Go(func() {
			stored[caller] = pctx.StoreCachedLogger(caller)
		})
	}
	waitGroup.Wait()

	winner := pctx.CachedLoggerValue()
	require.NotNil(t, winner)
	for caller, value := range stored {
		assert.Equal(t, winner, value, "caller %d saw a different cached logger", caller)
	}
}

func TestPikoRequestCtx_ConcurrentAccessAndReuse(t *testing.T) {
	pctx := &PikoRequestCtx{}

	for round := range 20 {
		assert.Nil(t, pctx.CachedLoggerValue())
		assert.Nil(t, pctx.PinnedRunnerValue())
		assert.Nil(t, pctx.StoreCachedLogger(nil))
		assert.Nil(t, pctx.StorePinnedRunner(nil))
		assert.Nil(t, pctx.CachedLoggerValue())
		assert.Nil(t, pctx.PinnedRunnerValue())

		const workers = 12
		started := make(chan struct{})
		storedLoggers := make([]any, workers)
		storedRunners := make([]any, workers)
		var waitGroup sync.WaitGroup

		for worker := range workers {
			waitGroup.Go(func() {
				<-started
				_ = pctx.CachedLoggerValue()
				_ = pctx.PinnedRunnerValue()
				storedLoggers[worker] = pctx.StoreCachedLogger(round*100 + worker)
				storedRunners[worker] = pctx.StorePinnedRunner(round*100 + worker)
				assert.Equal(t, storedLoggers[worker], pctx.CachedLoggerValue())
				assert.Equal(t, storedRunners[worker], pctx.PinnedRunnerValue())
			})
		}
		close(started)
		waitGroup.Wait()

		winningLogger := pctx.CachedLoggerValue()
		winningRunner := pctx.PinnedRunnerValue()
		require.NotNil(t, winningLogger)
		require.NotNil(t, winningRunner)
		for worker := range workers {
			assert.Equal(t, winningLogger, storedLoggers[worker])
			assert.Equal(t, winningRunner, storedRunners[worker])
		}

		pctx.reset()
		assert.Nil(t, pctx.CachedLoggerValue())
		assert.Nil(t, pctx.PinnedRunnerValue())
	}
}

func TestPikoRequestCtx_AnalyticsReturnsOwnedCopies(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)

	require.True(t, pctx.SetAnalyticsProperty("plan", "pro", 8))
	pctx.SetAnalyticsAction("checkout.submit")
	pctx.SetAnalyticsEvent("checkout.completed")
	pctx.SetAnalyticsRevenue(new(maths.NewMoneyFromString("9.99", "GBP")))

	fields := pctx.Analytics()

	require.True(t, pctx.SetAnalyticsProperty("plan", "team", 8))
	pctx.SetAnalyticsRevenue(new(maths.NewMoneyFromString("1.00", "GBP")))

	assert.Equal(t, map[string]string{"plan": "pro"}, fields.Properties)
	assert.Equal(t, "checkout.submit", fields.ActionName)
	assert.Equal(t, "checkout.completed", fields.EventName)
	require.NotNil(t, fields.Revenue)
	assert.NotSame(t, pctx.AnalyticsRevenue, fields.Revenue)
	assert.Equal(t, "9.99", fields.Revenue.MustNumber())
}

func TestPikoRequestCtx_AnalyticsWithoutValuesIsEmpty(t *testing.T) {
	pctx := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(pctx)

	fields := pctx.Analytics()

	assert.Nil(t, fields.Properties)
	assert.Nil(t, fields.Revenue)
	assert.Empty(t, fields.ActionName)
	assert.Empty(t, fields.EventName)
}

func TestDetachRequestContext_WithoutCarrierOnlyDropsCancellation(t *testing.T) {
	type key struct{}
	parent, cancel := context.WithCancelCause(context.WithValue(t.Context(), key{}, "value"))
	cancel(errors.New("request finished"))

	detached := DetachRequestContext(parent)

	require.NoError(t, detached.Err())
	assert.Equal(t, "value", detached.Value(key{}))
	assert.Nil(t, PikoRequestCtxFromContext(detached))
}

func TestDetachRequestContext_SnapshotCopiesEveryRequestValue(t *testing.T) {
	original := &PikoRequestCtx{}
	fillExportedFields(t, original)
	original.StoreCachedLogger("request logger")
	_ = original.UserAgentClass()

	parent, cancel := context.WithCancelCause(WithPikoRequestCtx(t.Context(), original))
	cancel(errors.New("request finished"))
	detached := DetachRequestContext(parent)

	require.NoError(t, detached.Err(), "background work must not inherit the request's cancellation")
	snapshot := PikoRequestCtxFromContext(detached)
	require.NotNil(t, snapshot)
	require.NotSame(t, original, snapshot)

	originalValue := reflect.ValueOf(original).Elem()
	snapshotValue := reflect.ValueOf(snapshot).Elem()
	for index := range originalValue.NumField() {
		field := originalValue.Type().Field(index)
		if !field.IsExported() {
			continue
		}
		if field.Name == "ResponseWriter" {
			assert.Nil(t, snapshot.ResponseWriter, "the snapshot must not write to a finished response")
			continue
		}
		if field.Name == "CookieAccumulator" {
			assert.Nil(t, snapshot.CookieAccumulator, "the snapshot must not retain a pooled cookie accumulator")
			continue
		}
		if field.Name == "CookieAccumulatorGeneration" {
			assert.Zero(t, snapshot.CookieAccumulatorGeneration, "the snapshot has no cookie accumulator, so it has no generation")
			continue
		}
		assert.Equal(t, originalValue.Field(index).Interface(), snapshotValue.Field(index).Interface(),
			"the snapshot lost %s", field.Name)
	}
	assert.Nil(t, snapshot.CachedLoggerValue(), "the request logger is bound to the request context")
	assert.Equal(t, original.UserAgentClass(), snapshot.UserAgentClass())
}

func TestDetachRequestContext_SnapshotIsIndependentOfThePooledCarrier(t *testing.T) {
	original := AcquirePikoRequestCtx()
	original.ClientIP = "10.0.0.1"
	original.ErrorPage = &ErrorPageContext{Message: "gone", StatusCode: 410}
	require.True(t, original.SetAnalyticsProperty("plan", "pro", 8))
	original.SetAnalyticsRevenue(new(maths.NewMoneyFromString("9.99", "GBP")))

	snapshot := PikoRequestCtxFromContext(DetachRequestContext(WithPikoRequestCtx(t.Context(), original)))
	require.NotNil(t, snapshot)

	assert.NotSame(t, original.ErrorPage, snapshot.ErrorPage)
	assert.NotSame(t, original.AnalyticsRevenue, snapshot.AnalyticsRevenue)

	require.True(t, original.SetAnalyticsProperty("plan", "team", 8))
	ReleasePikoRequestCtx(original)

	assert.Equal(t, "10.0.0.1", snapshot.ClientIP)
	assert.Equal(t, map[string]string{"plan": "pro"}, snapshot.AnalyticsProperties)
	assert.Equal(t, "gone", snapshot.ErrorPage.Message)
	assert.Equal(t, "9.99", snapshot.AnalyticsRevenue.MustNumber())
}

func TestDetachRequestContext_DetachedContextKeepsItsSnapshot(t *testing.T) {
	original := AcquirePikoRequestCtx()
	defer ReleasePikoRequestCtx(original)

	once := DetachRequestContext(WithPikoRequestCtx(t.Context(), original))
	twice := DetachRequestContext(once)

	assert.Same(t, PikoRequestCtxFromContext(once), PikoRequestCtxFromContext(twice),
		"a snapshot is never pooled, so it is shared rather than copied again")
}

func TestReleasePikoRequestCtx_LeavesDetachedSnapshotsAlone(t *testing.T) {
	original := AcquirePikoRequestCtx()
	original.ClientIP = "10.0.0.1"
	snapshot := PikoRequestCtxFromContext(DetachRequestContext(WithPikoRequestCtx(t.Context(), original)))
	ReleasePikoRequestCtx(original)

	ReleasePikoRequestCtx(snapshot)
	ReleasePikoRequestCtx(nil)

	assert.Equal(t, "10.0.0.1", snapshot.ClientIP)
	assert.True(t, snapshot.detached)
}
