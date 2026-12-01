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

package coordinator_domain

// buildWaiters tracks pending builds by input hash and counts waiters by target
// signature.
//
// The zero value is ready for use. Callers must hold the coordinator's waitersMu.
type buildWaiters struct {
	// byInputHash maps each input hash to its waiter.
	byInputHash map[string]*buildWaiter

	// signatures counts the waiters for each signature that has at least one.
	signatures map[string]int
}

// get returns the waiter registered under inputHash.
//
// Takes inputHash (string) which keys the waiter.
//
// Returns *buildWaiter which is the registered waiter, or nil.
// Returns bool which is false when no waiter is registered under the hash.
func (w *buildWaiters) get(inputHash string) (*buildWaiter, bool) {
	waiter, ok := w.byInputHash[inputHash]
	return waiter, ok
}

// add registers waiter under inputHash, replacing any waiter registered there before.
//
// Takes inputHash (string) which keys the waiter.
// Takes waiter (*buildWaiter) which is registered.
func (w *buildWaiters) add(inputHash string, waiter *buildWaiter) {
	if w.byInputHash == nil {
		w.byInputHash = make(map[string]*buildWaiter)
		w.signatures = make(map[string]int)
	}
	if previous, ok := w.byInputHash[inputHash]; ok {
		w.forgetSignature(previous.signature)
	}
	w.byInputHash[inputHash] = waiter
	w.signatures[waiter.signature]++
}

// removeIfCurrent unregisters waiter when it is still the one registered under inputHash.
//
// Takes inputHash (string) which keys the waiter.
// Takes waiter (*buildWaiter) which is removed only if still registered.
//
// Returns bool which is true when the waiter was removed.
func (w *buildWaiters) removeIfCurrent(inputHash string, waiter *buildWaiter) bool {
	if current, ok := w.byInputHash[inputHash]; !ok || current != waiter {
		return false
	}
	delete(w.byInputHash, inputHash)
	w.forgetSignature(waiter.signature)
	return true
}

// hasSignature reports whether any registered waiter awaits a build with the signature.
//
// Takes signature (string) which identifies the build.
//
// Returns bool which is true when a waiter has the signature.
func (w *buildWaiters) hasSignature(signature string) bool {
	return w.signatures[signature] > 0
}

// takeMatching unregisters and returns every waiter accepted by match.
//
// Takes match (func(waiter *buildWaiter) bool) which selects the waiters to take.
//
// Returns []*buildWaiter which contains the matching waiters.
func (w *buildWaiters) takeMatching(match func(waiter *buildWaiter) bool) []*buildWaiter {
	var taken []*buildWaiter
	for inputHash, waiter := range w.byInputHash {
		if !match(waiter) {
			continue
		}
		delete(w.byInputHash, inputHash)
		w.forgetSignature(waiter.signature)
		taken = append(taken, waiter)
	}
	return taken
}

// forgetSignature drops one waiter from a signature's count.
//
// Takes signature (string) which identifies the build.
func (w *buildWaiters) forgetSignature(signature string) {
	w.signatures[signature]--
	if w.signatures[signature] <= 0 {
		delete(w.signatures, signature)
	}
}
