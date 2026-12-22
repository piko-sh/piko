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

package shutdown

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSignals replaces the signal and exit hooks of a manager so that
// ListenAndShutdown can run inside a test without touching the process.
type fakeSignals struct {
	// cancel delivers a simulated signal with the given cause.
	cancel context.CancelCauseFunc

	// exitCodes receives each code passed to the exit hook.
	exitCodes chan int

	// signals records the signals the manager asked to be notified about.
	signals chan []os.Signal
}

// install wires the fake hooks into manager.
//
// Takes manager (*Manager) which receives the fake hooks.
func (f *fakeSignals) install(t *testing.T, manager *Manager) {
	t.Helper()
	manager.notifySignals = func(ctx context.Context, signals ...os.Signal) (context.Context, context.CancelFunc) {
		signalCtx, cancel := context.WithCancelCause(ctx)
		f.cancel = cancel
		f.signals <- signals
		return signalCtx, func() { cancel(nil) }
	}
	manager.exit = func(code int) {
		f.exitCodes <- code
	}
}

func newFakeSignals() *fakeSignals {
	return &fakeSignals{
		exitCodes: make(chan int, 1),
		signals:   make(chan []os.Signal, 1),
	}
}

func TestManager_ListenAndShutdown(t *testing.T) {
	t.Run("runs cleanup and exits with code zero after a signal", func(t *testing.T) {
		manager := NewManager()
		fake := newFakeSignals()
		fake.install(t, manager)

		var executed []string
		manager.Register(t.Context(), "first", func(context.Context) error {
			executed = append(executed, "first")
			return nil
		})
		manager.Register(t.Context(), "second", func(context.Context) error {
			executed = append(executed, "second")
			return nil
		})

		done := make(chan struct{})
		go func() {
			defer close(done)
			manager.ListenAndShutdown(time.Second)
		}()

		signals := <-fake.signals
		assert.ElementsMatch(t, []os.Signal{os.Interrupt, syscall.SIGTERM}, signals)
		fake.cancel(errors.New("interrupt received"))

		assert.Equal(t, 0, <-fake.exitCodes)
		<-done
		assert.Equal(t, []string{"second", "first"}, executed)
		assert.Zero(t, manager.Count())
	})

	t.Run("exits when the signal context ends without a cause", func(t *testing.T) {
		manager := NewManager()
		fake := newFakeSignals()
		fake.install(t, manager)

		done := make(chan struct{})
		go func() {
			defer close(done)
			manager.ListenAndShutdown(time.Second)
		}()

		<-fake.signals
		fake.cancel(nil)

		assert.Equal(t, 0, <-fake.exitCodes)
		<-done
	})
}

func TestListenAndShutdown_UsesDefaultManager(t *testing.T) {
	originalNotify := defaultManager.notifySignals
	originalExit := defaultManager.exit
	t.Cleanup(func() {
		defaultManager.notifySignals = originalNotify
		defaultManager.exit = originalExit
		defaultManager.Reset()
	})

	fake := newFakeSignals()
	fake.install(t, defaultManager)

	executed := make(chan string, 1)
	Register(t.Context(), "default", func(context.Context) error {
		executed <- "default"
		return nil
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		ListenAndShutdown(time.Second)
	}()

	<-fake.signals
	fake.cancel(errors.New("terminated"))

	require.Equal(t, 0, <-fake.exitCodes)
	<-done
	assert.Equal(t, "default", <-executed)
}
