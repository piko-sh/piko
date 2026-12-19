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

package pwkframetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

var (
	errStopTest = stopTest{}
)

type equivalentSample struct {
	Names []string
	Count int
}

type recordingTB struct {
	testing.TB
	failed bool
}

func (r *recordingTB) Helper() {}

func (r *recordingTB) Errorf(string, ...any) {
	r.failed = true
}

func (r *recordingTB) Fatalf(string, ...any) {
	r.failed = true
	panic(errStopTest)
}

func (r *recordingTB) FailNow() {
	r.failed = true
	panic(errStopTest)
}

type stopTest struct{}

func runAssertEquivalent[T any](t *testing.T, want, got T) bool {
	t.Helper()
	recorder := &recordingTB{TB: t, failed: false}
	func() {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if _, ok := recovered.(stopTest); !ok {
				panic(recovered)
			}
		}()
		AssertEquivalent(recorder, "sample", want, got)
	}()
	return recorder.failed
}

func TestAssertEquivalentPassesOnEqualValues(t *testing.T) {
	t.Parallel()

	want := equivalentSample{Names: []string{"a", "b"}, Count: 2}
	got := equivalentSample{Names: []string{"a", "b"}, Count: 2}

	assert.False(t, runAssertEquivalent(t, want, got))
}

func TestAssertEquivalentFailsOnDifferentValues(t *testing.T) {
	t.Parallel()

	want := equivalentSample{Names: []string{"a"}, Count: 1}
	got := equivalentSample{Names: []string{"b"}, Count: 1}

	assert.True(t, runAssertEquivalent(t, want, got))
}

func TestAssertEquivalentDistinguishesNilFromEmptyBytes(t *testing.T) {
	t.Parallel()

	assert.True(t, runAssertEquivalent(t, []byte(nil), []byte{}))
}
