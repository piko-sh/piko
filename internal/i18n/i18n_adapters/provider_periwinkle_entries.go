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

package i18n_adapters

import (
	"context"
	"fmt"
	"iter"
	"runtime/debug"
	"sync/atomic"

	"piko.sh/piko/internal/i18n/i18n_domain"
	"piko.sh/piko/internal/i18n/i18n_schema/i18n_pwk"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/safeconv"
)

var (
	// poisonedManifestEntry marks a failed conversion so later lookups report the key as
	// absent without retrying.
	poisonedManifestEntry = &i18n_domain.Entry{}

	_ i18n_domain.EntrySource = (*manifestLocaleEntries)(nil)
)

// manifestLocaleEntries finds keys in one verified locale and converts entries on first
// lookup.
//
// Lookups search the locale's sorted keys in the manifest bytes. Concurrent callers can
// convert the same entry without holding a lock. All callers use the first result
// published. A stored panic marker makes the key unavailable.
type manifestLocaleEntries struct {
	// localeView is the verified locale record the entries are read from.
	localeView i18n_pwk.LocaleDataView

	// prepareEntry parses expressions before an entry is shared.
	//
	// Takes entry (*i18n_domain.Entry) which receives parsed expressions.
	prepareEntry func(ctx context.Context, entry *i18n_domain.Entry)

	// locale is the locale code, pinned to the manifest bytes, used when reporting a failed
	// conversion.
	locale string

	// slots holds the converted entry of each record index, or nil until first use.
	slots []atomic.Pointer[i18n_domain.Entry]

	// firstRecordIndex is the manifest-wide record index of the locale's first entry.
	firstRecordIndex uint32
}

// Lookup finds and prepares an entry on first use and supports concurrent calls.
//
// Takes key (string) which is the translation key.
//
// Returns *i18n_domain.Entry which is the prepared entry, or nil when the key is absent
// or its conversion panicked.
// Returns bool which reports whether an entry was found.
func (e *manifestLocaleEntries) Lookup(ctx context.Context, key string) (*i18n_domain.Entry, bool) {
	entryView, found := e.localeView.FindEntries(key)
	if !found {
		return nil, false
	}
	return e.entryAt(ctx, key, entryView.RecordIndex()-e.firstRecordIndex)
}

// Len returns the number of distinct keys in the locale.
//
// Returns int which is the key count.
func (e *manifestLocaleEntries) Len() int {
	return len(e.slots)
}

// All supports concurrent iteration in key order and skips keys whose conversion
// panicked.
//
// Returns iter.Seq2[string, *i18n_domain.Entry] which yields each key with its entry.
func (e *manifestLocaleEntries) All(ctx context.Context) iter.Seq2[string, *i18n_domain.Entry] {
	return func(yield func(string, *i18n_domain.Entry) bool) {
		for index := range len(e.slots) {
			key := e.localeView.EntriesAt(index).KeyPinned()
			entry, found := e.entryAt(ctx, key, safeconv.IntToUint32(index))
			if !found {
				continue
			}
			if !yield(key, entry) {
				return
			}
		}
	}
}

// entryAt returns the converted entry at a record index, converting and storing it when
// this is its first use.
//
// Takes key (string) which is the entry's key, used to report a failed conversion.
// Takes index (uint32) which is the record index within the locale.
//
// Returns *i18n_domain.Entry which is the prepared entry, or nil when its conversion
// panicked.
// Returns bool which reports whether the entry is usable.
func (e *manifestLocaleEntries) entryAt(ctx context.Context, key string, index uint32) (*i18n_domain.Entry, bool) {
	slot := &e.slots[index]
	entry := slot.Load()
	if entry == nil {
		converted := e.convert(ctx, key, index)
		if !slot.CompareAndSwap(nil, converted) {
			converted = slot.Load()
		}
		entry = converted
	}
	if entry == poisonedManifestEntry {
		return nil, false
	}
	return entry, true
}

// convert decodes and prepares a translation entry.
//
// A panic during conversion is logged with its stack trace. Subsequent lookups
// treat the key as missing.
//
// Takes key (string) which is the entry's key, used to report a failed conversion.
// Takes index (uint32) which is the record index within the locale.
//
// Returns *i18n_domain.Entry which is the prepared entry or the poisoned marker.
func (e *manifestLocaleEntries) convert(ctx context.Context, key string, index uint32) (entry *i18n_domain.Entry) {
	defer func() {
		if recovered := recover(); recovered != nil {
			ctx, l := logger_domain.From(ctx, log)
			l.Warn(ctx, "Failed to convert an i18n manifest entry; the key is treated as missing",
				logger_domain.String("locale", e.locale),
				logger_domain.String("key", key),
				logger_domain.String("panic", fmt.Sprint(recovered)),
				logger_domain.String("stack", string(debug.Stack())))
			entry = poisonedManifestEntry
		}
	}()
	entry = decodeEntry(e.localeView.EntriesAt(int(index)))
	e.prepareEntry(ctx, entry)
	return entry
}

// newManifestLocaleEntries serves a verified locale whose keys are unique and sorted.
//
// Keep the manifest bytes unchanged for the lifetime of the result.
//
// Takes localeView (i18n_pwk.LocaleDataView) which is the verified locale record.
//
// Returns *manifestLocaleEntries which serves the locale's entries on demand.
func newManifestLocaleEntries(localeView i18n_pwk.LocaleDataView) *manifestLocaleEntries {
	entryCount := localeView.EntriesLen()
	var firstRecordIndex uint32
	if entryCount > 0 {
		firstRecordIndex = localeView.EntriesAt(0).RecordIndex()
	}
	return &manifestLocaleEntries{
		localeView:       localeView,
		prepareEntry:     i18n_domain.PrepareEntry,
		locale:           localeView.LocalePinned(),
		slots:            make([]atomic.Pointer[i18n_domain.Entry], entryCount),
		firstRecordIndex: firstRecordIndex,
	}
}
