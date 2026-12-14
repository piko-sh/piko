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

package telemetry_grpcpwk

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema/telemetry_pwk"
)

func roundTrip(t *testing.T, batch *Batch) Batch {
	t.Helper()
	frame, err := batch.Marshal()
	require.NoError(t, err)
	var decoded Batch
	require.NoError(t, decoded.Unmarshal(frame))
	return decoded
}

func TestTruncateUTF8(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		want      string
		maxBytes  int
		truncated bool
	}{
		{name: "under limit", input: "hello", maxBytes: 10, want: "hello", truncated: false},
		{name: "exact limit", input: "hello", maxBytes: 5, want: "hello", truncated: false},
		{name: "ascii truncated", input: "hello", maxBytes: 3, want: "hel", truncated: true},
		{name: "rune boundary respected", input: "héllo", maxBytes: 2, want: "h", truncated: true},
		{name: "does not split rune", input: "aé", maxBytes: 2, want: "a", truncated: true},
		{name: "empty", input: "", maxBytes: 5, want: "", truncated: false},
		{name: "negative max", input: "x", maxBytes: -1, want: "", truncated: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, truncated := TruncateUTF8(tc.input, tc.maxBytes)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.truncated, truncated)
			assert.True(t, utf8.ValidString(got), "result must remain valid UTF-8")
		})
	}
}

func TestMarshalUnmarshalRoundTrip(t *testing.T) {
	for _, testCase := range append(telemetryCases(), telemetryCase{name: "Full", batch: fullBatch()}) {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, *testCase.batch, roundTrip(t, testCase.batch))
		})
	}
}

func TestIngestAckRoundTrip(t *testing.T) {
	sent := IngestAck{OK: true, Frames: 3, Events: 42, Message: "accepted"}
	frame, err := sent.Marshal()
	require.NoError(t, err)
	var got IngestAck
	require.NoError(t, got.Unmarshal(frame))
	assert.Equal(t, sent, got)
}

func TestIngestAckMarshalCapsMessageAndRepairsUTF8(t *testing.T) {
	tests := []struct {
		name    string
		message string
	}{
		{name: "exceeds 1 MiB ASCII", message: strings.Repeat("a", maxStringBytes+128)},
		{name: "exceeds 1 MiB multi-byte", message: strings.Repeat("é", maxStringBytes)},
		{name: "short invalid UTF-8", message: "bad \xff\xfe message"},
		{name: "invalid UTF-8 grows past 1 MiB on replacement", message: strings.Repeat("\xff", maxStringBytes/2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sent := IngestAck{OK: false, Frames: 2, Events: 5, Message: tc.message}
			frame, err := sent.Marshal()
			require.NoError(t, err)
			assert.LessOrEqual(t, len(frame), MaxMessageSize)
			assert.Equal(t, tc.message, sent.Message, "Marshal must not modify the receiver")

			var got IngestAck
			require.NoError(t, got.Unmarshal(frame))
			assert.Equal(t, sent.OK, got.OK)
			assert.Equal(t, sent.Frames, got.Frames)
			assert.Equal(t, sent.Events, got.Events)
			assert.LessOrEqual(t, len(got.Message), maxStringBytes)
			assert.True(t, utf8.ValidString(got.Message))
		})
	}
}

func TestRoundTripEdgeCases(t *testing.T) {
	maximum := strings.Repeat("m", maxStringBytes)
	tests := []struct {
		input *Batch
		name  string
		want  Batch
	}{
		{name: "empty batch", input: &Batch{}, want: Batch{}},
		{
			name:  "empty slices decode as nil",
			input: &Batch{Logs: []LogLine{}, Spans: []Span{{Attributes: []Field{}}}, Profiles: []ProfileMetadata{{Blob: []byte{}, Fields: []KeyValue{}}}},
			want:  Batch{Spans: []Span{{}}, Profiles: []ProfileMetadata{{}}},
		},
		{
			name:  "maximum length strings survive unchanged",
			input: &Batch{Logs: []LogLine{{Message: maximum}}, Errors: []ErrorEvent{{Stack: []string{maximum}}}},
			want:  Batch{Logs: []LogLine{{Message: maximum}}, Errors: []ErrorEvent{{Stack: []string{maximum}}}},
		},
		{
			name:  "invalid UTF-8 is replaced",
			input: &Batch{SiteID: "s\xff", Logs: []LogLine{{Message: "a\xff\xfeb", Fields: []Field{{Key: "k\xc3", Value: new(wire.StringValue("v\xff"))}}}}},
			want:  Batch{SiteID: "s�", Logs: []LogLine{{Message: "a�b", Fields: []Field{{Key: "k�", Value: new(wire.StringValue("v�"))}}}}},
		},
		{
			name:  "scalar extremes survive",
			input: &Batch{Sequence: -1 << 63, SentAtMilliseconds: 1<<63 - 1, Metrics: []MetricPoint{{Value: 1e308}}, Analytics: []AnalyticsEvent{{StatusCode: -1 << 31}}},
			want:  Batch{Sequence: -1 << 63, SentAtMilliseconds: 1<<63 - 1, Metrics: []MetricPoint{{Value: 1e308}}, Analytics: []AnalyticsEvent{{StatusCode: -1 << 31}}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, roundTrip(t, tc.input))
		})
	}
}

func TestMarshalLeavesTheBatchUntouched(t *testing.T) {
	long := strings.Repeat("é", maxStringBytes)
	hostname := strings.Repeat("h", 4096)
	nested := wire.MapValue(map[string]wire.Value{"long": wire.StringValue(long)})
	batch := &Batch{Hostname: hostname, Logs: []LogLine{{Message: long, Fields: []Field{{Value: &nested}}}}}

	_, err := batch.Marshal()
	require.NoError(t, err)

	assert.Equal(t, hostname, batch.Hostname)
	assert.Equal(t, long, batch.Logs[0].Message)
	assert.Equal(t, wire.MapValue(map[string]wire.Value{"long": wire.StringValue(long)}), *batch.Logs[0].Fields[0].Value)
}

func TestMarshalRejectsOversizedFrame(t *testing.T) {
	b := oversizedBatch()
	_, err := b.Marshal()
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrFrameTooLarge)
}

func TestMarshalCapsOversizedString(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "multi-byte runes", value: strings.Repeat("é", maxStringBytes)},
		{name: "invalid UTF-8 grows on replacement", value: strings.Repeat("\xff", maxStringBytes/2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			value := wire.ListValue(wire.StringValue(tc.value), wire.MapValue(map[string]wire.Value{tc.value: wire.StringValue(tc.value)}))
			got := roundTrip(t, &Batch{SiteID: "s", Logs: []LogLine{{Message: tc.value, Fields: []Field{{Key: tc.value, Value: &value}}}}})
			require.Len(t, got.Logs, 1)
			assert.LessOrEqual(t, len(got.Logs[0].Message), maxStringBytes)
			assert.LessOrEqual(t, len(got.Logs[0].Fields[0].Key), maxStringBytes)
			items, ok := got.Logs[0].Fields[0].Value.AsList()
			require.True(t, ok)
			require.Len(t, items, 2)
			text, ok := items[0].AsString()
			require.True(t, ok)
			assert.LessOrEqual(t, len(text), maxStringBytes)
			entries, ok := items[1].AsMap()
			require.True(t, ok)
			require.Len(t, entries, 1)
			for key, entry := range entries {
				assert.LessOrEqual(t, len(key), maxStringBytes)
				entryText, _ := entry.AsString()
				assert.LessOrEqual(t, len(entryText), maxStringBytes)
			}
			assert.True(t, utf8.ValidString(got.Logs[0].Message))
		})
	}
}

func TestUnmarshalRejectsAnOverlongString(t *testing.T) {
	frame, err := telemetry_pwk.EncodeTelemetryBatch(nil, &telemetry_pwk.TelemetryBatch{
		SiteID: "s",
		Logs:   []LogLine{{Message: strings.Repeat("x", maxStringBytes+1)}},
	}, wire.WithChecksum(true), wire.WithEncodeLimits(wire.DefaultVerifyLimits()))
	require.NoError(t, err)

	var got Batch
	assert.ErrorIs(t, got.Unmarshal(frame), wire.ErrLimitExceeded, "the sink must enforce the per-string cap itself")
}

func TestIdentityRoundTripsAndIsNotAnEvent(t *testing.T) {
	sent := Batch{
		SiteID: "site-1", InstanceID: "pod-7", Hostname: "node-a",
		ServiceName: "piko-site", ServiceVersion: "v1.2.3",
		Environment: "production", Region: "europe-west2",
		StartedAtMilliseconds: 1_700_000_000_000, PID: 4242,
		Logs: []LogLine{{Message: "hello"}},
	}
	got := roundTrip(t, &sent)

	assert.Equal(t, sent, got)
	assert.Equal(t, 1, got.EventCount(),
		"identity describes the sender; counting it would make ack reconciliation short")
}

func TestClientStampsIdentityOnEveryFrame(t *testing.T) {
	config := Config{
		SiteID: "site-1", APIKey: "key-1", Source: "test",
		Identity: Identity{
			InstanceID: "pod-7", Hostname: "node-a", ServiceName: "piko-site",
			ServiceVersion: "v1.2.3", Environment: "production", Region: "europe-west2",
			StartedAtMilliseconds: 1_700_000_000_000, PID: 4242,
		},
		FlushSize: 1, FlushInterval: time.Hour, MaxQueuedBatches: 0, Breaker: nil,
	}

	for frame := range 3 {
		batch := newBatch(&config)
		assert.Equal(t, "pod-7", batch.InstanceID, "frame %d", frame)
		assert.Equal(t, "node-a", batch.Hostname, "frame %d", frame)
		assert.Equal(t, "piko-site", batch.ServiceName, "frame %d", frame)
		assert.Equal(t, "v1.2.3", batch.ServiceVersion, "frame %d", frame)
		assert.Equal(t, "production", batch.Environment, "frame %d", frame)
		assert.Equal(t, "europe-west2", batch.Region, "frame %d", frame)
		assert.EqualValues(t, 1_700_000_000_000, batch.StartedAtMilliseconds, "frame %d", frame)
		assert.EqualValues(t, 4242, batch.PID, "frame %d", frame)
	}
}

func TestClientWithoutIdentityStampsNothing(t *testing.T) {
	config := Config{}
	config.SiteID = "site-1"

	batch := newBatch(&config)

	assert.Equal(t, "site-1", batch.SiteID)
	assert.Empty(t, batch.InstanceID)
	assert.Zero(t, batch.PID)
	assert.Zero(t, batch.StartedAtMilliseconds)
}

func TestIdentityFieldsAreCapped(t *testing.T) {
	huge := strings.Repeat("h", 4<<20)
	sent := Batch{
		SiteID:      "site-1",
		InstanceID:  huge,
		Hostname:    huge,
		ServiceName: huge, ServiceVersion: huge,
		Environment: huge, Region: huge,
		Logs: []LogLine{{Message: "hello"}},
	}

	frame, err := sent.Marshal()
	require.NoError(t, err, "an over-long identity must not push the frame over the cap")
	assert.Less(t, len(frame), 1<<20, "identity contributes kilobytes, not megabytes")

	var got Batch
	require.NoError(t, got.Unmarshal(frame))

	assert.Len(t, got.Hostname, maxHostnameLen)
	assert.Len(t, got.InstanceID, maxInstanceIDLen)
	assert.Len(t, got.ServiceName, maxServiceNameLen)
	assert.Len(t, got.ServiceVersion, maxServiceVersionLen)
	assert.Len(t, got.Environment, maxEnvironmentLen)
	assert.Len(t, got.Region, maxRegionLen)
}

func TestIdentityIsNormalisedOnDecode(t *testing.T) {
	frame, err := telemetry_pwk.EncodeTelemetryBatch(nil, &telemetry_pwk.TelemetryBatch{
		SiteID:                "site-1",
		Hostname:              strings.Repeat("x", 4096),
		StartedAtMilliseconds: -5,
		PID:                   -1,
	}, wire.WithChecksum(true))
	require.NoError(t, err)

	var got Batch
	require.NoError(t, got.Unmarshal(frame))
	assert.Len(t, got.Hostname, maxHostnameLen, "the receiver applies its own cap")
	assert.Zero(t, got.StartedAtMilliseconds, "a negative start time is clamped to zero")
	assert.Zero(t, got.PID, "a negative PID is clamped to zero")
}

func TestSendableSkipsCloneForValidMidSizedStrings(t *testing.T) {
	midSize := maxStringBytes/3 + 1024
	require.Less(t, midSize, maxStringBytes)

	valid := strings.Repeat("a", midSize)
	batch := &Batch{
		Logs: []LogLine{{Message: valid, Fields: []Field{StringField("k", valid)}}},
	}
	sendable := batch.sendable()
	assert.Same(t, &batch.Logs[0], &sendable.Logs[0], "valid UTF-8 under maxStringBytes must not clone the event slice")
	assert.Same(t, &batch.Logs[0].Fields[0], &sendable.Logs[0].Fields[0], "valid UTF-8 under maxStringBytes must not clone the field slice")

	invalid := strings.Repeat("\xff", midSize)
	invalidBatch := &Batch{
		Logs: []LogLine{{Message: invalid}},
	}
	repaired := invalidBatch.sendable()
	assert.NotSame(t, &invalidBatch.Logs[0], &repaired.Logs[0], "invalid UTF-8 above a third of maxStringBytes must clone and cap")
	assert.LessOrEqual(t, len(repaired.Logs[0].Message), maxStringBytes)
	assert.True(t, utf8.ValidString(repaired.Logs[0].Message))
}

func TestAllExportedWireStringFieldsAreCapped(t *testing.T) {
	overlong := strings.Repeat("x", maxStringBytes+1)

	ackType := reflect.TypeFor[IngestAck]()
	ackStringFields := 0
	for field := range ackType.Fields() {
		if !field.IsExported() || field.Type.Kind() != reflect.String {
			continue
		}
		ackStringFields++
		t.Run("IngestAck."+field.Name, func(t *testing.T) {
			var sent IngestAck
			reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).SetString(overlong)
			frame, err := sent.Marshal()
			require.NoError(t, err)
			var got IngestAck
			require.NoError(t, got.Unmarshal(frame))
			gotValue := reflect.ValueOf(&got).Elem().FieldByIndex(field.Index).String()
			assert.NotEmpty(t, gotValue)
			assert.LessOrEqual(t, len(gotValue), maxStringBytes)
			assert.Equal(t, overlong, reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).String(), "original must stay untouched")
		})
	}
	require.Positive(t, ackStringFields)

	batchType := reflect.TypeFor[Batch]()
	keyValueSliceType := reflect.TypeFor[[]KeyValue]()
	fieldSliceType := reflect.TypeFor[[]Field]()
	checkedTypes := map[string]bool{"Batch": true, "IngestAck": true}

	for field := range batchType.Fields() {
		if !field.IsExported() {
			continue
		}
		switch field.Type.Kind() {
		case reflect.String:
			t.Run("Batch."+field.Name, func(t *testing.T) {
				var sent Batch
				reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).SetString(overlong)
				got := roundTrip(t, &sent)
				gotValue := reflect.ValueOf(&got).Elem().FieldByIndex(field.Index).String()
				assert.NotEmpty(t, gotValue)
				assert.LessOrEqual(t, len(gotValue), maxStringBytes)
			})
		case reflect.Slice:
			elementType := field.Type.Elem()
			require.Equal(t, reflect.Struct, elementType.Kind(), "unexpected slice element type on Batch.%s", field.Name)
			checkedTypes[elementType.Name()] = true

			for elementField := range elementType.Fields() {
				if !elementField.IsExported() {
					continue
				}
				switch {
				case elementField.Type.Kind() == reflect.String:
					t.Run(elementType.Name()+"."+elementField.Name, func(t *testing.T) {
						var sent Batch
						sliceValue := reflect.MakeSlice(field.Type, 1, 1)
						sliceValue.Index(0).FieldByIndex(elementField.Index).SetString(overlong)
						reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).Set(sliceValue)

						got := roundTrip(t, &sent)
						gotSlice := reflect.ValueOf(&got).Elem().FieldByIndex(field.Index)
						require.Equal(t, 1, gotSlice.Len())
						gotValue := gotSlice.Index(0).FieldByIndex(elementField.Index).String()
						assert.NotEmpty(t, gotValue)
						assert.LessOrEqual(t, len(gotValue), maxStringBytes)
					})
				case elementField.Type == keyValueSliceType:
					checkedTypes["KeyValue"] = true
					for _, keyValueFieldName := range []string{"Key", "Value"} {
						t.Run(elementType.Name()+"."+elementField.Name+"."+keyValueFieldName, func(t *testing.T) {
							var sent Batch
							sliceValue := reflect.MakeSlice(field.Type, 1, 1)
							keyValue := KeyValue{}
							reflect.ValueOf(&keyValue).Elem().FieldByName(keyValueFieldName).SetString(overlong)
							sliceValue.Index(0).FieldByIndex(elementField.Index).Set(reflect.ValueOf([]KeyValue{keyValue}))
							reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).Set(sliceValue)

							got := roundTrip(t, &sent)
							gotSlice := reflect.ValueOf(&got).Elem().FieldByIndex(field.Index)
							require.Equal(t, 1, gotSlice.Len())
							gotKVs, ok := reflect.TypeAssert[[]KeyValue](gotSlice.Index(0).FieldByIndex(elementField.Index))
							require.True(t, ok, "expected []KeyValue field")
							require.Len(t, gotKVs, 1)
							gotValue := reflect.ValueOf(gotKVs[0]).FieldByName(keyValueFieldName).String()
							assert.NotEmpty(t, gotValue)
							assert.LessOrEqual(t, len(gotValue), maxStringBytes)
						})
					}
				case elementField.Type == fieldSliceType:
					checkedTypes["Field"] = true
					t.Run(elementType.Name()+"."+elementField.Name, func(t *testing.T) {
						var sent Batch
						sliceValue := reflect.MakeSlice(field.Type, 1, 1)
						sliceValue.Index(0).FieldByIndex(elementField.Index).Set(reflect.ValueOf([]Field{StringField(overlong, overlong)}))
						reflect.ValueOf(&sent).Elem().FieldByIndex(field.Index).Set(sliceValue)

						got := roundTrip(t, &sent)
						gotSlice := reflect.ValueOf(&got).Elem().FieldByIndex(field.Index)
						require.Equal(t, 1, gotSlice.Len())
						gotFields, ok := reflect.TypeAssert[[]Field](gotSlice.Index(0).FieldByIndex(elementField.Index))
						require.True(t, ok, "expected []Field field")
						require.Len(t, gotFields, 1)
						assert.NotEmpty(t, gotFields[0].Key)
						assert.LessOrEqual(t, len(gotFields[0].Key), maxStringBytes)
						require.NotNil(t, gotFields[0].Value)
						text, ok := gotFields[0].Value.AsString()
						require.True(t, ok)
						assert.NotEmpty(t, text)
						assert.LessOrEqual(t, len(text), maxStringBytes)
					})
				}
			}
		}
	}

	assert.Len(t, checkedTypes, 14, "expected Batch, IngestAck, KeyValue, Field and all 10 event types to be verified")
}

func TestUnmarshalRejectsAFrameWithoutAChecksum(t *testing.T) {
	frame, err := telemetry_pwk.EncodeTelemetryBatch(nil, &telemetry_pwk.TelemetryBatch{SiteID: "s"},
		wire.WithEncodeLimits(wire.VerifyLimits{}))
	require.NoError(t, err)

	var got Batch
	assert.ErrorIs(t, got.Unmarshal(frame), wire.ErrNonCanonical, "a frame must carry the checksum the telemetry preset requires")

	sealed, err := (&Batch{SiteID: "s"}).Marshal()
	require.NoError(t, err)
	require.NoError(t, got.Unmarshal(sealed), "frames from Marshal carry the checksum")
}

func TestUnmarshalRejectsAFlippedByte(t *testing.T) {
	frame, err := fullBatch().Marshal()
	require.NoError(t, err)
	rejected := 0
	for index := range frame {
		mutated := append([]byte(nil), frame...)
		mutated[index] ^= 0x01
		var got Batch
		if got.Unmarshal(mutated) != nil {
			rejected++
		}
	}
	assert.Equal(t, len(frame), rejected, "with a checksum, every single-bit flip must be rejected")
}

var (
	updateAliasSurface = flag.Bool("update-alias-surface", false, "regenerate testdata/alias_surface.golden")
)

type publicTelemetryType struct {
	value any
	name  string
}

func publicTelemetryTypes() []publicTelemetryType {
	return []publicTelemetryType{
		{name: "Batch", value: Batch{}},
		{name: "IngestAck", value: IngestAck{}},
		{name: "KeyValue", value: KeyValue{}},
		{name: "Field", value: Field{}},
		{name: "Breadcrumb", value: Breadcrumb{}},
		{name: "AnalyticsEvent", value: AnalyticsEvent{}},
		{name: "WatchdogEvent", value: WatchdogEvent{}},
		{name: "LogLine", value: LogLine{}},
		{name: "Span", value: Span{}},
		{name: "MetricPoint", value: MetricPoint{}},
		{name: "ErrorEvent", value: ErrorEvent{}},
		{name: "ProfileMetadata", value: ProfileMetadata{}},
		{name: "WorkerEvent", value: WorkerEvent{}},
		{name: "QueryStatistic", value: QueryStatistic{}},
		{name: "EmailEvent", value: EmailEvent{}},
		{name: "AnalyticsKind", value: AnalyticsKind(0)},
		{name: "LogLevel", value: LogLevel(0)},
		{name: "SpanKind", value: SpanKind(0)},
		{name: "Outcome", value: Outcome(0)},
		{name: "MetricKind", value: MetricKind(0)},
		{name: "WorkerStatus", value: WorkerStatus(0)},
	}
}

func TestPublicTelemetryTypesKeepTheirShape(t *testing.T) {
	t.Parallel()

	publicTypes := publicTelemetryTypes()
	publicNames := make(map[reflect.Type]string, len(publicTypes))
	for _, public := range publicTypes {
		publicNames[reflect.TypeOf(public.value)] = public.name
	}
	var surface strings.Builder
	for _, public := range publicTypes {
		describePublicType(&surface, public.name, reflect.TypeOf(public.value), publicNames)
	}

	assert.NotContains(t, surface.String(), "telemetry_pwk.",
		"every generated type reachable from the public surface must have a stable public name")
	assert.NotRegexp(t, `V[0-9]+\b`, surface.String(),
		"the public surface must not name a lineage revision, so a new revision keeps the wdk API stable")

	goldenPath := filepath.Join("testdata", "alias_surface.golden")
	if *updateAliasSurface {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(goldenPath, []byte(surface.String()), 0o600))
	}
	want, err := os.ReadFile(goldenPath)
	require.NoError(t, err, "missing %s; run go test -run TestPublicTelemetryTypesKeepTheirShape -update-alias-surface", goldenPath)
	require.Equal(t, string(want), surface.String(),
		"a public telemetry type changed shape, which breaks wdk users; if intended, rerun with -update-alias-surface and note it in the release notes")
}

func describePublicType(builder *strings.Builder, name string, publicType reflect.Type, publicNames map[reflect.Type]string) {
	if publicType.Kind() != reflect.Struct {
		_, _ = fmt.Fprintf(builder, "%s %s\n", name, publicType.Kind())
		return
	}
	_, _ = fmt.Fprintf(builder, "%s\n", name)
	for field := range publicType.Fields() {
		if !field.IsExported() {
			continue
		}
		_, _ = fmt.Fprintf(builder, "\t%s %s\n", field.Name, publicTypeName(field.Type, publicNames))
	}
}

func publicTypeName(fieldType reflect.Type, publicNames map[reflect.Type]string) string {
	if name, ok := publicNames[fieldType]; ok {
		return name
	}
	switch fieldType.Kind() {
	case reflect.Slice:
		return "[]" + publicTypeName(fieldType.Elem(), publicNames)
	case reflect.Pointer:
		return "*" + publicTypeName(fieldType.Elem(), publicNames)
	default:
		return fieldType.String()
	}
}

func TestBatchAndAckShareOneSchema(t *testing.T) {
	assert.Equal(t, telemetry_pwk.ExpectedTelemetryBatchSchemaCompatibilityID, telemetry_pwk.ExpectedIngestAckSchemaCompatibilityID)
}

func TestTelemetryV1CompatibilityIDIsPinned(t *testing.T) {
	const pinnedTelemetryV1CompatibilityID uint64 = 0x93c4f9b031e7922e

	assert.Equal(t, pinnedTelemetryV1CompatibilityID, telemetry_pwk.ExpectedTelemetryBatchV1SchemaCompatibilityID,
		"telemetry/v1_init.pwk changed incompatibly; add a new lineage revision instead")
	assert.Equal(t, pinnedTelemetryV1CompatibilityID, telemetry_pwk.ExpectedIngestAckV1SchemaCompatibilityID,
		"the ingest ack root shares the telemetry revision identity")
}

func TestBatchAndAckFramesAreDistinctRoots(t *testing.T) {
	batchFrame, err := fullBatch().Marshal()
	require.NoError(t, err)
	ack := IngestAck{OK: true, Frames: 3, Events: 9, Message: "accepted"}
	ackFrame, err := ack.Marshal()
	require.NoError(t, err)

	_, batchHeader, err := telemetry_pwk.DetectTelemetryBatchRevision(batchFrame, nil)
	require.NoError(t, err)
	assert.Equal(t, telemetry_pwk.RootTelemetryBatchSectionID, batchHeader.RootSectionID)
	_, ackHeader, err := telemetry_pwk.DetectIngestAckRevision(ackFrame, nil)
	require.NoError(t, err)
	assert.Equal(t, telemetry_pwk.RootIngestAckSectionID, ackHeader.RootSectionID)

	var decodedAck IngestAck
	require.NoError(t, decodedAck.Unmarshal(ackFrame))
	assert.Equal(t, ack, decodedAck)
	assert.Error(t, new(Batch).Unmarshal(ackFrame), "an ack frame must not open as a batch")
	assert.Error(t, new(IngestAck).Unmarshal(batchFrame), "a batch frame must not open as an ack")
}

func TestCapInlineProfilesUnderBudget(t *testing.T) {
	b := &Batch{Profiles: []ProfileMetadata{
		{ProfileType: "heap", Blob: make([]byte, 1<<20)},
		{ProfileType: "cpu", Blob: make([]byte, 1<<20)},
	}}
	assert.Equal(t, 0, b.capInlineProfiles())
	assert.Len(t, b.Profiles[0].Blob, 1<<20)
	assert.Len(t, b.Profiles[1].Blob, 1<<20)
}

func TestCapInlineProfilesOverBudget(t *testing.T) {
	const chunk = 8 << 20
	b := &Batch{Profiles: []ProfileMetadata{
		{ProfileType: "heap", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "cpu", SizeBytes: chunk, Blob: make([]byte, chunk)},
	}}
	require.Greater(t, 2*chunk, inlineProfileBudget, "test premise: two chunks exceed the budget")

	dropped := b.capInlineProfiles()
	assert.Equal(t, 1, dropped, "exactly the over-budget blob is dropped")
	assert.Len(t, b.Profiles[0].Blob, chunk, "first blob fits the budget and is kept")
	assert.Empty(t, b.Profiles[1].Blob, "second blob breaches the budget and is dropped")
	assert.Equal(t, int64(chunk), b.Profiles[1].SizeBytes, "original size is preserved for the sink")
	assert.Equal(t, pendingBlobReference, b.Profiles[1].BlobReference)
	require.Len(t, b.Profiles[1].Fields, 1)
	assert.Equal(t, blobOmittedFieldKey, b.Profiles[1].Fields[0].Key)
}

func TestCapInlineProfilesMarksOmittedEvenWithBlobRef(t *testing.T) {
	const chunk = 8 << 20
	b := &Batch{Profiles: []ProfileMetadata{
		{ProfileType: "heap", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "cpu", SizeBytes: chunk, BlobReference: "s3://bucket/object", Blob: make([]byte, chunk)},
	}}
	require.Greater(t, 2*chunk, inlineProfileBudget, "test premise: two chunks exceed the budget")

	dropped := b.capInlineProfiles()
	assert.Equal(t, 1, dropped)
	assert.Empty(t, b.Profiles[1].Blob, "over-budget inline blob is dropped")
	assert.Equal(t, "s3://bucket/object", b.Profiles[1].BlobReference, "existing out-of-band ref is preserved, not overwritten")
	require.Len(t, b.Profiles[1].Fields, 1, "blob_omitted marker is added even when a BlobReference already exists")
	assert.Equal(t, blobOmittedFieldKey, b.Profiles[1].Fields[0].Key)
	assert.Equal(t, blobOmittedBudget, b.Profiles[1].Fields[0].Value)
}

func TestCapInlineProfilesKeepsFrameSendable(t *testing.T) {
	const chunk = 6 << 20
	b := &Batch{SiteID: "s", Profiles: []ProfileMetadata{
		{ProfileType: "heap", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "cpu", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "goroutine", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "allocs", SizeBytes: chunk, Blob: make([]byte, chunk)},
	}}

	b.capInlineProfiles()

	data, err := b.Marshal()
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), MaxMessageSize, "capped frame must fit the frame cap")

	var got Batch
	require.NoError(t, got.Unmarshal(data), "capped frame must pass the verifier")
	require.Len(t, got.Profiles, 4, "all profiles still travel; only over-budget bytes are dropped")
}

func TestSealCapsInlineProfiles(t *testing.T) {
	const chunk = 8 << 20
	c := New(nil, Config{SiteID: "s", FlushInterval: 0})
	c.currentBatch = &Batch{SiteID: "s", Profiles: []ProfileMetadata{
		{ProfileType: "heap", SizeBytes: chunk, Blob: make([]byte, chunk)},
		{ProfileType: "cpu", SizeBytes: chunk, Blob: make([]byte, chunk)},
	}}
	c.currentEventCount = 2

	sealed, _ := c.sealLocked()
	require.NotNil(t, sealed)
	data, err := sealed.Marshal()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), MaxMessageSize)
}

func TestCapInlineProfilesNeverWritesIntoTheCallersFields(t *testing.T) {
	const chunk = 8 << 20
	callerFields := make([]KeyValue, 1, 4)
	callerFields[0] = KeyValue{Key: "reason", Value: "manual"}
	b := &Batch{Profiles: []ProfileMetadata{
		{ProfileType: "heap", Blob: make([]byte, chunk), Fields: callerFields},
		{ProfileType: "cpu", Blob: make([]byte, chunk), Fields: callerFields},
	}}

	require.Positive(t, b.capInlineProfiles())

	spare := callerFields[:cap(callerFields)]
	assert.Equal(t, KeyValue{}, spare[1], "the caller's spare capacity must stay untouched")
	assert.Len(t, callerFields, 1)
}

func TestLogLevelFromSlogNamesLevelsBetweenMembers(t *testing.T) {
	testCases := []struct {
		wantName string
		level    slog.Level
		want     LogLevel
	}{
		{level: slog.LevelDebug, want: LogLevelDebug},
		{level: slog.LevelInfo, want: LogLevelInfo},
		{level: slog.LevelWarn, want: LogLevelWarn},
		{level: slog.LevelError, want: LogLevelError},
		{level: slog.LevelInfo + 2, want: LogLevelInfo, wantName: "INFO+2"},
		{level: slog.LevelError + 4, want: LogLevelError, wantName: "ERROR+4"},
		{level: slog.LevelDebug - 4, want: LogLevelDebug, wantName: "DEBUG-4"},
	}
	for _, testCase := range testCases {
		got, name := LogLevelFromSlog(testCase.level)
		assert.Equal(t, testCase.want, got, testCase.level.String())
		assert.Equal(t, testCase.wantName, name, testCase.level.String())
	}
}

func TestSendableNormalisesUndeclaredEnumValues(t *testing.T) {
	original := &Batch{
		Analytics:       []AnalyticsEvent{{Kind: AnalyticsKind(200)}},
		Logs:            []LogLine{{Level: LogLevel(2)}},
		Spans:           []Span{{Kind: SpanKind(99), Status: Outcome(99)}},
		Metrics:         []MetricPoint{{Kind: MetricKind(99)}},
		Errors:          []ErrorEvent{{Level: LogLevel(12), Breadcrumbs: []Breadcrumb{{Level: LogLevel(-6)}}}},
		Workers:         []WorkerEvent{{Status: WorkerStatus(99)}},
		QueryStatistics: []QueryStatistic{{Status: Outcome(99)}},
		Emails:          []EmailEvent{{Status: Outcome(99)}},
	}

	frame, err := original.Marshal()
	require.NoError(t, err, "undeclared enum values must not make the encoder fail")

	var got Batch
	require.NoError(t, got.Unmarshal(frame))
	assert.Equal(t, AnalyticsKindUnspecified, got.Analytics[0].Kind)
	assert.Equal(t, LogLevelInfo, got.Logs[0].Level)
	assert.Equal(t, "INFO+2", got.Logs[0].LevelName)
	assert.Equal(t, SpanKindUnspecified, got.Spans[0].Kind)
	assert.Equal(t, OutcomeUnset, got.Spans[0].Status)
	assert.Equal(t, MetricKindUnspecified, got.Metrics[0].Kind)
	assert.Equal(t, LogLevelError, got.Errors[0].Level)
	assert.Equal(t, "ERROR+4", got.Errors[0].LevelName)
	assert.Equal(t, LogLevelDebug, got.Errors[0].Breadcrumbs[0].Level)
	assert.Equal(t, WorkerStatusUnspecified, got.Workers[0].Status)
	assert.Equal(t, OutcomeUnset, got.QueryStatistics[0].Status)
	assert.Equal(t, OutcomeUnset, got.Emails[0].Status)
	assert.Equal(t, LogLevel(2), original.Logs[0].Level, "the caller's batch is not modified")
}

func TestSendableCapsStackLinesAndBreadcrumbs(t *testing.T) {
	long := strings.Repeat("s", maxStringBytes+64)
	original := &Batch{Errors: []ErrorEvent{{
		Stack:       []string{"main.main()", long},
		Breadcrumbs: []Breadcrumb{{Category: long, Message: "ok", Level: LogLevelInfo}},
	}}}

	sendable := original.sendable()

	require.Len(t, sendable.Errors[0].Stack, 2)
	assert.Equal(t, "main.main()", sendable.Errors[0].Stack[0])
	assert.Len(t, sendable.Errors[0].Stack[1], maxStringBytes)
	assert.Len(t, sendable.Errors[0].Breadcrumbs[0].Category, maxStringBytes)
	assert.Len(t, original.Errors[0].Stack[1], maxStringBytes+64, "the caller's stack is not modified")
}
