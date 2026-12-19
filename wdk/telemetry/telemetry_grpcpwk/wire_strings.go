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
	"cmp"
	"log/slog"
	"slices"
)

var (
	// sendCaps bounds the field values of every batch before it is encoded.
	sendCaps = valueCaps{
		truncations:    &stringTruncationCount,
		maxStringBytes: maxStringBytes,
		maxDepth:       maxValueDepth,
		maxNodes:       maxValueNodes,
	}
)

// sendable limits field values and normalises strings and enum codes for encoding.
//
// The result shares unmodified slices and nested values with the original. Treat the
// shared data as read-only.
//
// Returns Batch which uses the sender's field limits.
func (bt *Batch) sendable() Batch {
	sendable := *bt
	capString(&sendable.SiteID)
	capString(&sendable.APIKey)
	capString(&sendable.Source)
	sendable.clipIdentity()
	sendable.Analytics, _ = capSequence(bt.Analytics, capAnalyticsEvent)
	sendable.Watchdog, _ = capSequence(bt.Watchdog, capWatchdogEvent)
	sendable.Logs, _ = capSequence(bt.Logs, capLogLine)
	sendable.Spans, _ = capSequence(bt.Spans, capSpan)
	sendable.Metrics, _ = capSequence(bt.Metrics, capMetricPoint)
	sendable.Errors, _ = capSequence(bt.Errors, capErrorEvent)
	sendable.Profiles, _ = capSequence(bt.Profiles, capProfileMetadata)
	sendable.Workers, _ = capSequence(bt.Workers, capWorkerEvent)
	sendable.QueryStatistics, _ = capSequence(bt.QueryStatistics, capQueryStatistic)
	sendable.Emails, _ = capSequence(bt.Emails, capEmailEvent)
	return sendable
}

// capSequence copies a slice only when capItem requests a replacement.
//
// Takes items ([]T) which holds the original sequence.
// Takes capItem (func(*T) (T, bool)) which reads an element without modifying it and
// returns a replacement and true, or false to keep the original.
//
// Returns []T which shares the original slice if every element was kept.
// Returns bool which reports whether any element was replaced.
func capSequence[T any](items []T, capItem func(*T) (T, bool)) ([]T, bool) {
	changed := false
	for index := range items {
		updated, needsChange := capItem(&items[index])
		if !needsChange {
			continue
		}
		if !changed {
			items = slices.Clone(items)
			changed = true
		}
		items[index] = updated
	}
	return items, changed
}

// capString shortens a string to fit maxStringBytes after UTF-8 repair.
//
// Takes value (*string) which points to the field to update in place.
func capString(value *string) {
	capped, truncated := capText(*value, maxStringBytes)
	if truncated {
		stringTruncationCount.Add(1)
	}
	*value = capped
}

// needsCap reports whether value must be repaired or shortened before encoding.
//
// Takes value (string) which is the string field to check.
//
// Returns bool which is true when capString will modify value.
func needsCap(value string) bool {
	return textNeedsCap(value, maxStringBytes)
}

// anyStringNeedsCap reports whether any value needs UTF-8 repair or truncation.
//
// Takes values (...string) which are the string fields of one record.
//
// Returns bool which is true when at least one value needs capString.
func anyStringNeedsCap(values ...string) bool {
	return slices.ContainsFunc(values, needsCap)
}

// capStrings applies capString to each field.
//
// Takes fields (...*string) which point at the string fields of one record copy.
func capStrings(fields ...*string) {
	for _, field := range fields {
		capString(field)
	}
}

// capRecord copies an event only when the record or its fields need repair.
//
// Takes item (*T) which points to the original record.
// Takes pairs ([]P) which contains the record's key-value pairs or fields.
// Takes capPair (func(*P) (P, bool)) which caps one pair or field.
// Takes recordNeedsCap (bool) which flags invalid enum codes or strings needing repair.
// Takes repair (func(*T, []P)) which updates the copy with the repaired fields.
//
// Returns T which is the updated copy or the zero value if no copy was needed.
// Returns bool which reports whether the record was copied.
func capRecord[T, P any](item *T, pairs []P, capPair func(*P) (P, bool), recordNeedsCap bool, repair func(*T, []P)) (T, bool) {
	cappedPairs, pairsChanged := capSequence(pairs, capPair)
	if !pairsChanged && !recordNeedsCap {
		var unchanged T
		return unchanged, false
	}
	updated := *item
	repair(&updated, cappedPairs)
	return updated, true
}

// capKeyValue caps long or invalid strings in a pair.
//
// Takes item (*KeyValue) which points to the original pair.
//
// Returns KeyValue which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether any string needed capping.
func capKeyValue(item *KeyValue) (KeyValue, bool) {
	if !anyStringNeedsCap(item.Key, item.Value) {
		return KeyValue{}, false
	}
	updated := *item
	capStrings(&updated.Key, &updated.Value)
	return updated, true
}

// capField bounds the key and typed value of a field.
//
// Takes item (*Field) which points to the original field.
//
// Returns Field which holds the copy or the zero value if no copy was needed.
// Returns bool which reports whether the key or value needed repair.
func capField(item *Field) (Field, bool) {
	value := item.Value
	valueChanged := false
	if value != nil {
		capped, changed := sendCaps.apply(*value)
		if changed {
			value, valueChanged = &capped, true
		}
	}
	if !valueChanged && !needsCap(item.Key) {
		return Field{}, false
	}
	updated := Field{Key: item.Key, Value: value}
	capString(&updated.Key)
	return updated, true
}

// capAnalyticsEvent caps long strings in an analytics event and clears an unknown kind.
//
// Takes item (*AnalyticsEvent) which points to the original analytics event.
//
// Returns AnalyticsEvent which holds the copy or the zero value if no copy was needed.
// Returns bool which reports whether the strings or event kind needed repair.
func capAnalyticsEvent(item *AnalyticsEvent) (AnalyticsEvent, bool) {
	return capRecord(item, item.Properties, capKeyValue, !item.Kind.Valid() || anyStringNeedsCap(item.Hostname, item.URL,
		item.Path, item.MatchedPattern, item.Method, item.Referrer, item.UserAgent,
		item.ClientIP, item.Locale, item.UserID, item.ActionName, item.EventName,
		item.RevenueAmount, item.RevenueCurrency), repairAnalyticsEvent)
}

// repairAnalyticsEvent limits string lengths on a copy of the analytics event.
//
// Takes updated (*AnalyticsEvent) which points to the copy to update.
// Takes properties ([]KeyValue) which supplies the capped properties.
func repairAnalyticsEvent(updated *AnalyticsEvent, properties []KeyValue) {
	updated.Properties = properties
	updated.Kind = validOrZero(updated.Kind)
	capStrings(&updated.Hostname, &updated.URL, &updated.Path,
		&updated.MatchedPattern, &updated.Method, &updated.Referrer, &updated.UserAgent,
		&updated.ClientIP, &updated.Locale, &updated.UserID, &updated.ActionName,
		&updated.EventName, &updated.RevenueAmount, &updated.RevenueCurrency)
}

// capWatchdogEvent caps long strings in a watchdog event.
//
// Takes item (*WatchdogEvent) which points to the original watchdog event.
//
// Returns WatchdogEvent which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings or fields needed repair.
func capWatchdogEvent(item *WatchdogEvent) (WatchdogEvent, bool) {
	return capRecord(item, item.Fields, capField, anyStringNeedsCap(item.EventType, item.Message), repairWatchdogEvent)
}

// repairWatchdogEvent limits string lengths on a copy of the watchdog event.
//
// Takes updated (*WatchdogEvent) which points to the copy to update.
// Takes fields ([]Field) which supplies the capped fields.
func repairWatchdogEvent(updated *WatchdogEvent, fields []Field) {
	updated.Fields = fields
	capStrings(&updated.EventType, &updated.Message)
}

// capLogLine caps long strings in a log line and names an unknown level.
//
// Takes item (*LogLine) which points to the original log line.
//
// Returns LogLine which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings, fields or log level needed repair.
func capLogLine(item *LogLine) (LogLine, bool) {
	return capRecord(item, item.Fields, capField, !item.Level.Valid() || anyStringNeedsCap(item.Logger, item.Message,
		item.TraceID, item.SpanID, item.LevelName), repairLogLine)
}

// repairLogLine limits string lengths on a copy of the log line.
//
// Takes updated (*LogLine) which points to the copy to update.
// Takes fields ([]Field) which supplies the capped fields.
func repairLogLine(updated *LogLine, fields []Field) {
	updated.Fields = fields
	updated.Level, updated.LevelName = namedLevel(updated.Level, updated.LevelName)
	capStrings(&updated.Logger, &updated.Message, &updated.TraceID, &updated.SpanID, &updated.LevelName)
}

// capSpan caps long strings in a span and clears an unknown kind or status.
//
// Takes item (*Span) which points to the original span.
//
// Returns Span which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the span needed repair.
func capSpan(item *Span) (Span, bool) {
	return capRecord(item, item.Attributes, capField, !item.Kind.Valid() || !item.Status.Valid() ||
		anyStringNeedsCap(item.TraceID, item.SpanID, item.ParentID, item.Service, item.Operation), repairSpan)
}

// repairSpan limits string lengths on a copy of the span.
//
// Takes updated (*Span) which points to the copy to update.
// Takes attributes ([]Field) which supplies the capped attributes.
func repairSpan(updated *Span, attributes []Field) {
	updated.Attributes = attributes
	updated.Kind = validOrZero(updated.Kind)
	updated.Status = validOrZero(updated.Status)
	capStrings(&updated.TraceID, &updated.SpanID, &updated.ParentID, &updated.Service,
		&updated.Operation)
}

// capMetricPoint caps long strings in a metric point and clears an unknown kind.
//
// Takes item (*MetricPoint) which points to the original metric point.
//
// Returns MetricPoint which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings or metric kind needed repair.
func capMetricPoint(item *MetricPoint) (MetricPoint, bool) {
	return capRecord(item, item.Labels, capKeyValue, !item.Kind.Valid() || anyStringNeedsCap(item.Name, item.Unit), repairMetricPoint)
}

// repairMetricPoint limits string lengths on a copy of the metric point.
//
// Takes updated (*MetricPoint) which points to the copy to update.
// Takes labels ([]KeyValue) which supplies the capped labels.
func repairMetricPoint(updated *MetricPoint, labels []KeyValue) {
	updated.Labels = labels
	updated.Kind = validOrZero(updated.Kind)
	capStrings(&updated.Name, &updated.Unit)
}

// capErrorEvent caps long strings in an error event, its stack and its breadcrumbs, and
// names an unknown level.
//
// Takes item (*ErrorEvent) which points to the original error event.
//
// Returns ErrorEvent which holds the copy or the zero value if no copy was needed.
// Returns bool which reports whether the fields, strings or log levels needed repair.
func capErrorEvent(item *ErrorEvent) (ErrorEvent, bool) {
	contextFields, contextChanged := capSequence(item.Context, capField)
	stack, stackChanged := capSequence(item.Stack, capStackLine)
	breadcrumbs, breadcrumbsChanged := capSequence(item.Breadcrumbs, capBreadcrumb)
	fieldsNeedCap := !item.Level.Valid() || anyStringNeedsCap(item.Fingerprint, item.Type, item.Value,
		item.Culprit, item.Release, item.Environment, item.UserID, item.LevelName)
	if !contextChanged && !stackChanged && !breadcrumbsChanged && !fieldsNeedCap {
		var unchanged ErrorEvent
		return unchanged, false
	}
	updated := *item
	updated.Context = contextFields
	updated.Stack = stack
	updated.Breadcrumbs = breadcrumbs
	updated.Level, updated.LevelName = namedLevel(updated.Level, updated.LevelName)
	capStrings(&updated.Fingerprint, &updated.Type, &updated.Value, &updated.Culprit,
		&updated.Release, &updated.Environment, &updated.UserID, &updated.LevelName)
	return updated, true
}

// capStackLine caps one long or invalid stack line.
//
// Takes item (*string) which points to the original line.
//
// Returns string which holds the capped line or the empty string when no copy was needed.
// Returns bool which reports whether the line needed capping.
func capStackLine(item *string) (string, bool) {
	if !needsCap(*item) {
		return "", false
	}
	updated := *item
	capString(&updated)
	return updated, true
}

// capBreadcrumb limits the strings and normalises the log level of a breadcrumb.
//
// Takes item (*Breadcrumb) which points to the original breadcrumb.
//
// Returns Breadcrumb which holds the copy or the zero value if no copy was needed.
// Returns bool which reports whether the strings or log level needed repair.
func capBreadcrumb(item *Breadcrumb) (Breadcrumb, bool) {
	if item.Level.Valid() && !anyStringNeedsCap(item.Category, item.Message) {
		var unchanged Breadcrumb
		return unchanged, false
	}
	updated := *item
	updated.Level, _ = namedLevel(updated.Level, "")
	capStrings(&updated.Category, &updated.Message)
	return updated, true
}

// capProfileMetadata caps profile strings and leaves the inline blob unchanged.
//
// Takes item (*ProfileMetadata) which points to the original profile.
//
// Returns ProfileMetadata which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether any string needed capping.
func capProfileMetadata(item *ProfileMetadata) (ProfileMetadata, bool) {
	return capRecord(item, item.Fields, capKeyValue, anyStringNeedsCap(item.ProfileType, item.Reason,
		item.ContentEncoding, item.BlobReference), repairProfileMetadata)
}

// repairProfileMetadata limits string lengths on a copy of the profile.
//
// Takes updated (*ProfileMetadata) which points to the copy to update.
// Takes fields ([]KeyValue) which supplies the capped fields.
func repairProfileMetadata(updated *ProfileMetadata, fields []KeyValue) {
	updated.Fields = fields
	capStrings(&updated.ProfileType, &updated.Reason, &updated.ContentEncoding, &updated.BlobReference)
}

// capWorkerEvent caps long strings in a worker event.
//
// Takes item (*WorkerEvent) which points to the original worker event.
//
// Returns WorkerEvent which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings or worker status needed repair.
func capWorkerEvent(item *WorkerEvent) (WorkerEvent, bool) {
	return capRecord(item, item.Attributes, capKeyValue, !item.Status.Valid() || anyStringNeedsCap(item.EventID, item.RunID, item.ParentID,
		item.Category, item.Queue, item.Worker, item.Error), repairWorkerEvent)
}

// repairWorkerEvent limits string lengths on a copy of the worker event.
//
// Takes updated (*WorkerEvent) which points to the copy to update.
// Takes attrs ([]KeyValue) which supplies the capped attributes.
func repairWorkerEvent(updated *WorkerEvent, attrs []KeyValue) {
	updated.Attributes = attrs
	updated.Status = validOrZero(updated.Status)
	capStrings(&updated.EventID, &updated.RunID, &updated.ParentID, &updated.Category,
		&updated.Queue, &updated.Worker, &updated.Error)
}

// capQueryStatistic caps long strings in a query observation.
//
// Takes item (*QueryStatistic) which points to the original query observation.
//
// Returns QueryStatistic which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings or query status needed repair.
func capQueryStatistic(item *QueryStatistic) (QueryStatistic, bool) {
	return capRecord(item, item.Attributes, capKeyValue, !item.Status.Valid() || anyStringNeedsCap(item.Connection, item.Statement,
		item.Operation, item.Error), repairQueryStatistic)
}

// repairQueryStatistic limits string lengths on a copy of the query observation.
//
// Takes updated (*QueryStatistic) which points to the copy to update.
// Takes attrs ([]KeyValue) which supplies the capped attributes.
func repairQueryStatistic(updated *QueryStatistic, attrs []KeyValue) {
	updated.Attributes = attrs
	updated.Status = validOrZero(updated.Status)
	capStrings(&updated.Connection, &updated.Statement, &updated.Operation, &updated.Error)
}

// capEmailEvent caps long strings in an email event.
//
// Takes item (*EmailEvent) which points to the original email event.
//
// Returns EmailEvent which holds the copy or the zero value when no copy was needed.
// Returns bool which reports whether the strings or delivery status needed repair.
func capEmailEvent(item *EmailEvent) (EmailEvent, bool) {
	return capRecord(item, item.Attributes, capKeyValue, !item.Status.Valid() || anyStringNeedsCap(item.MessageID, item.Provider,
		item.Template, item.Recipient, item.Subject, item.Event, item.Error),
		repairEmailEvent)
}

// repairEmailEvent limits string lengths on a copy of the email event.
//
// Takes updated (*EmailEvent) which points to the copy to update.
// Takes attrs ([]KeyValue) which supplies the capped attributes.
func repairEmailEvent(updated *EmailEvent, attrs []KeyValue) {
	updated.Attributes = attrs
	updated.Status = validOrZero(updated.Status)
	capStrings(&updated.MessageID, &updated.Provider, &updated.Template, &updated.Recipient,
		&updated.Subject, &updated.Event, &updated.Error)
}

// validOrZero keeps a declared enum value and replaces any other with the zero value,
// because the encoder accepts only declared members.
//
// Takes value (T) which is the enum value to check.
//
// Returns T which is value or the zero value.
func validOrZero[T interface{ Valid() bool }](value T) T {
	if value.Valid() {
		return value
	}
	var zero T
	return zero
}

// namedLevel maps undeclared levels to the nearest named level at or below them.
//
// Levels below Debug map to Debug.
//
// Takes level (LogLevel) which is the severity to check.
// Takes levelName (string) which preserves any supplied name.
//
// Returns LogLevel which is a declared level.
// Returns string which keeps levelName or supplies the slog name for an unnamed,
// undeclared level.
func namedLevel(level LogLevel, levelName string) (LogLevel, string) {
	if level.Valid() {
		return level, levelName
	}
	named, exactName := LogLevelFromSlog(slog.Level(level))
	return named, cmp.Or(levelName, exactName)
}
