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

package logger_domain

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingHandler struct {
	slog.Handler
	withAttrsCalls *int
}

func (h countingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	*h.withAttrsCalls++
	return countingHandler{Handler: h.Handler.WithAttrs(attrs), withAttrsCalls: h.withAttrsCalls}
}

func TestDeferredAttrsHandler_WritesWhatEagerAttrsWrite(t *testing.T) {
	t.Parallel()

	write := func(deferred bool) string {
		var output bytes.Buffer
		base := slog.Handler(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: dropTime}))
		first := []slog.Attr{slog.String("component", "annotator"), slog.Int("depth", 2)}
		second := []slog.Attr{slog.String("phase", "two")}
		var handler slog.Handler
		if deferred {
			handler = withDeferredAttrs(withDeferredAttrs(base, first), second).WithGroup("detail")
		} else {
			handler = base.WithAttrs(first).WithAttrs(second).WithGroup("detail")
		}
		logger := slog.New(handler)
		logger.Info("annotated", slog.String("path", "pages/index.pk"))
		logger.Debug("not written")
		return output.String()
	}

	require.NotEmpty(t, write(false))
	assert.JSONEq(t, write(false), write(true))
}

func TestDeferredAttrsHandler_AppliesNothingWhileNothingIsLogged(t *testing.T) {
	t.Parallel()

	calls := 0
	var output bytes.Buffer
	base := countingHandler{Handler: slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo}), withAttrsCalls: &calls}
	logger := slog.New(withDeferredAttrs(base, []slog.Attr{slog.String("span", "build")}))

	logger.Debug("below the level")
	assert.Zero(t, calls, "a disabled record never pays for the attributes")

	logger.Info("written")
	logger.Info("written again")
	assert.Equal(t, 1, calls, "the attributes are applied once")
	assert.True(t, logger.Handler().Enabled(t.Context(), slog.LevelInfo))
	assert.Equal(t, withDeferredAttrs(base, nil), slog.Handler(base))
}

func dropTime(_ []string, attr slog.Attr) slog.Attr {
	if attr.Key == slog.TimeKey {
		return slog.Attr{}
	}
	return attr
}

type mutableValuer struct {
	value string
}

func (m *mutableValuer) LogValue() slog.Value {
	return slog.StringValue(m.value)
}

type panickingHandler struct {
	slog.Handler
}

func (panickingHandler) WithAttrs([]slog.Attr) slog.Handler {
	panic("attributes rejected")
}

func TestDeferredAttrsHandler_ResolvesLogValuersWhenDeferred(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	base := slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: dropTime})
	valuer := &mutableValuer{value: "before"}
	nested := &mutableValuer{value: "nested before"}
	logger := slog.New(withDeferredAttrs(base, []slog.Attr{
		slog.Any("state", valuer),
		slog.Group("detail", slog.Any("inner", nested)),
	}))
	valuer.value = "after"
	nested.value = "nested after"

	logger.Info("logged")

	assert.JSONEq(t, `{"level":"INFO","msg":"logged","state":"before","detail":{"inner":"nested before"}}`, output.String())
}

func TestDeferredAttrsHandler_KeepsLoggingWhenTheBasePanics(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	base := panickingHandler{Handler: slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: dropTime})}
	logger := slog.New(withDeferredAttrs(base, []slog.Attr{slog.String("span", "build")}))

	require.NotPanics(t, func() { logger.Info("first") })
	require.NotPanics(t, func() { logger.Info("second") })

	assert.Contains(t, output.String(), `"msg":"first","deferred_attrs_panic":"attributes rejected"`)
	assert.Contains(t, output.String(), `"msg":"second","deferred_attrs_panic":"attributes rejected"`)
}

func TestDeferredAttrsHandler_WarnsOnceWithTheStackWhenTheBasePanics(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	base := panickingHandler{Handler: slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: dropTime})}
	logger := slog.New(withDeferredAttrs(base, []slog.Attr{slog.String("span", "build")}))

	logger.Info("first")
	logger.Info("second")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	require.Len(t, lines, 3)
	assert.Contains(t, lines[0], `"level":"WARN"`)
	assert.Contains(t, lines[0], `"deferred_attrs_panic":"attributes rejected"`)
	assert.Contains(t, lines[0], `"stack_trace":"goroutine`)
	assert.Contains(t, lines[1], `"msg":"first"`)
	assert.NotContains(t, lines[1], "stack_trace")
	assert.Contains(t, lines[2], `"msg":"second"`)
	assert.NotContains(t, lines[2], "stack_trace")
}

func TestDeferredAttrsHandler_SkipsThePanicWarningBelowTheEnabledLevel(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	base := panickingHandler{Handler: slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelError, ReplaceAttr: dropTime})}
	logger := slog.New(withDeferredAttrs(base, []slog.Attr{slog.String("span", "build")}))

	logger.Error("failed")

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], `"msg":"failed","deferred_attrs_panic":"attributes rejected"`)
}
