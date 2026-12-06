---
title: Clock API
description: Time abstraction for deterministic tests.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 230
---

# Clock API

Piko injects time through a `Clock` interface, so tests can drive code that depends on deadlines, timers or wall-clock time in a predictable way. Production code receives the real system clock, while tests receive a `MockClock` and move time forward themselves.

## Interfaces

The package defines a `Clock` interface and the timer and ticker types it returns:

```go
type Clock interface {
    Now() time.Time
    AfterFunc(d time.Duration, f func()) Timer
    NewTimer(d time.Duration) ChannelTimer
    NewTicker(d time.Duration) Ticker
}

type Timer interface {
    Stop() bool
}

type ChannelTimer interface {
    Timer
    C() <-chan time.Time
    Reset(d time.Duration) bool
}

type Ticker interface {
    C() <-chan time.Time
    Stop()
}
```

## Constructors

`RealClock` returns the system clock, and `NewMockClock` returns a mock clock that starts at the given time:

```go
func RealClock() Clock
func NewMockClock(startTime time.Time) *MockClock
```

## `MockClock`

`MockClock` implements `Clock` and adds methods that control time:

```go
func (m *MockClock) Now() time.Time
func (m *MockClock) AfterFunc(d time.Duration, f func()) Timer
func (m *MockClock) NewTimer(d time.Duration) ChannelTimer
func (m *MockClock) NewTicker(d time.Duration) Ticker
func (m *MockClock) Set(t time.Time)
func (m *MockClock) Advance(d time.Duration)
func (m *MockClock) Rewind(d time.Duration)
func (m *MockClock) Freeze() time.Time
func (m *MockClock) TimerCount() int64
func (m *MockClock) AwaitTimerSetup(baseline int64, timeout time.Duration) bool
```

| Method | Behaviour |
|---|---|
| `Set(t)` | Moves the clock to `t` without firing any timer. |
| `Advance(d)` | Moves the clock forward by `d` and fires every timer, channel timer and ticker whose deadline falls inside that interval. Timer callbacks run on the goroutine that calls `Advance`. |
| `Rewind(d)` | Moves the clock back by `d`. |
| `Freeze()` | Returns the current mock time. |
| `TimerCount()` | Returns how many timer set-up events (`NewTimer`, `AfterFunc`, `NewTicker` and `Reset` calls) have happened on the clock. |
| `AwaitTimerSetup(baseline, timeout)` | Blocks until a timer set-up event happens after the `baseline` count from `TimerCount`, or until `timeout` of real time passes. It returns `false` on timeout. |

`TimerCount` and `AwaitTimerSetup` work together when the code under test schedules a timer on another goroutine. The test reads `TimerCount`, starts the operation, waits with `AwaitTimerSetup`, and only then calls `Advance`.

## See also

- [How to test pages, components, and actions](../how-to/testing.md) for using `MockClock` in action tests.
