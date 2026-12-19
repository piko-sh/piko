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

package dalcore

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/wdk/clock"
)

var (
	errCASDriver    = errors.New("cas driver failure")
	errCASTransient = errors.New("transient cas failure")
)

type casDriver struct {
	stubDriver
	claim          func(ClaimTaskParams) (TaskRow, bool, error)
	settle         func(TaskWriteParams) (TaskRow, bool, error)
	transition     func(TaskWriteParams, []string) (TaskRow, bool, error)
	getTasks       func([]string) ([]TaskRow, error)
	createTask     func(CreateTaskParams) error
	createDedup    func(CreateTaskParams) (bool, error)
	clearRerun     func(string) error
	requestRerun   func(RerunParams) (int64, error)
	countUnsettled func(string) (int64, error)
	listFailed     func(string) ([]TaskRow, error)
	dispatchable   func(DispatchPageParams) ([]TaskRow, error)
	markPublished  func(int64, []string) error
	listOrphaned   func(int64, int64, int) ([]TaskRow, error)
	purge          func(int64, int) (int64, error)
	upsertNode     func(NodeLeaseParams) error
	renewNode      func(NodeLeaseParams) (int64, error)
	deleteNode     func(string) error
	listExpired    func(int64, int) ([]string, error)
	touchOwned     func(string, int64) (int64, error)
	transient      func(error) bool
}

func (d *casDriver) WithTx(*sql.Tx) Driver { return d }

func (d *casDriver) ClaimTask(_ context.Context, params ClaimTaskParams) (TaskRow, bool, error) {
	if d.claim == nil {
		return TaskRow{}, false, nil
	}
	return d.claim(params)
}

func (d *casDriver) SettleTask(_ context.Context, params TaskWriteParams) (TaskRow, bool, error) {
	if d.settle == nil {
		return TaskRow{}, false, nil
	}
	return d.settle(params)
}

func (d *casDriver) TransitionTask(_ context.Context, params TaskWriteParams, from []string) (TaskRow, bool, error) {
	if d.transition == nil {
		return TaskRow{}, false, nil
	}
	return d.transition(params, from)
}

func (d *casDriver) GetTasksByID(_ context.Context, ids []string) ([]TaskRow, error) {
	if d.getTasks == nil {
		return nil, nil
	}
	return d.getTasks(ids)
}

func (d *casDriver) CreateTask(_ context.Context, params CreateTaskParams) error {
	if d.createTask == nil {
		return nil
	}
	return d.createTask(params)
}

func (d *casDriver) CreateWithDedup(_ context.Context, params CreateTaskParams) (bool, error) {
	if d.createDedup == nil {
		return true, nil
	}
	return d.createDedup(params)
}

func (d *casDriver) ClearRerun(_ context.Context, id string) error {
	if d.clearRerun == nil {
		return nil
	}
	return d.clearRerun(id)
}

func (d *casDriver) RequestRerun(_ context.Context, params RerunParams) (int64, error) {
	if d.requestRerun == nil {
		return 0, nil
	}
	return d.requestRerun(params)
}

func (d *casDriver) CountUnsettledForBuild(_ context.Context, tag string) (int64, error) {
	if d.countUnsettled == nil {
		return 0, nil
	}
	return d.countUnsettled(tag)
}

func (d *casDriver) ListFailedForBuild(_ context.Context, tag string) ([]TaskRow, error) {
	if d.listFailed == nil {
		return nil, nil
	}
	return d.listFailed(tag)
}

func (d *casDriver) DispatchablePage(_ context.Context, params DispatchPageParams) ([]TaskRow, error) {
	if d.dispatchable == nil {
		return nil, nil
	}
	return d.dispatchable(params)
}

func (d *casDriver) MarkPublished(_ context.Context, at int64, ids []string) error {
	if d.markPublished == nil {
		return nil
	}
	return d.markPublished(at, ids)
}

func (d *casDriver) ListOrphanedTasks(_ context.Context, staleBefore, now int64, limit int) ([]TaskRow, error) {
	if d.listOrphaned == nil {
		return nil, nil
	}
	return d.listOrphaned(staleBefore, now, limit)
}

func (d *casDriver) PurgeTerminal(_ context.Context, before int64, limit int) (int64, error) {
	if d.purge == nil {
		return 0, nil
	}
	return d.purge(before, limit)
}

func (d *casDriver) UpsertNode(_ context.Context, params NodeLeaseParams) error {
	if d.upsertNode == nil {
		return nil
	}
	return d.upsertNode(params)
}

func (d *casDriver) RenewNode(_ context.Context, params NodeLeaseParams) (int64, error) {
	if d.renewNode == nil {
		return 1, nil
	}
	return d.renewNode(params)
}

func (d *casDriver) DeleteNode(_ context.Context, instance string) error {
	if d.deleteNode == nil {
		return nil
	}
	return d.deleteNode(instance)
}

func (d *casDriver) ListExpiredNodes(_ context.Context, now int64, limit int) ([]string, error) {
	if d.listExpired == nil {
		return nil, nil
	}
	return d.listExpired(now, limit)
}

func (d *casDriver) TouchOwned(_ context.Context, instance string, at int64) (int64, error) {
	if d.touchOwned == nil {
		return 0, nil
	}
	return d.touchOwned(instance, at)
}

func (d *casDriver) IsTransient(err error) bool {
	if d.transient == nil {
		return false
	}
	return d.transient(err)
}

func newCASCore(driver *casDriver) *core {
	return &core{sqlDB: nil, driver: driver, clock: clock.RealClock(), codec: orchestrator_domain.TaskDataCodec{}, inTransaction: true}
}

func storedRow(t *testing.T, id, status string, attempt int32) TaskRow {
	t.Helper()

	return TaskRow{
		ID: id, WorkflowID: "wf", Executor: "e", Status: status, Attempt: attempt,
		Payload: emptyPayloadFrame, Config: emptyConfigFrame,
	}
}

func rowWithRerun(t *testing.T, id, status string) TaskRow {
	t.Helper()

	row := storedRow(t, id, status, 1)
	row.RerunID = new("rerun-" + id)
	row.RerunPayload = mustFrame(orchestrator_domain.TaskDataCodec{}.EncodeData(map[string]any{"version": "next"}))
	row.RerunConfig = mustFrame(orchestrator_domain.TaskDataCodec{}.EncodeConfig(orchestrator_domain.TaskConfig{MaxRetries: 2}))
	row.DeduplicationKey = new("dedup:" + id)
	return row
}

func TestClaimTask(t *testing.T) {
	t.Parallel()

	now := time.Unix(1000, 0)
	request := orchestrator_domain.ClaimRequest{ID: "t", Owner: "node", Now: now, Attempt: 1}

	t.Run("a claimed row is returned", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{claim: func(params ClaimTaskParams) (TaskRow, bool, error) {
			assert.Equal(t, "node", params.Owner)
			assert.Equal(t, int32(1), params.Attempt)
			return storedRow(t, "t", "PROCESSING", 1), true, nil
		}}
		task, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.NoError(t, err)
		assert.Equal(t, orchestrator_domain.StatusProcessing, task.Status)
	})

	t.Run("a driver error is reported", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{claim: func(ClaimTaskParams) (TaskRow, bool, error) { return TaskRow{}, false, errCASDriver }}
		_, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, errCASDriver)
	})

	t.Run("a missing task is obsolete", func(t *testing.T) {
		t.Parallel()
		_, err := newCASCore(&casDriver{}).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, orchestrator_domain.ErrObsoleteDelivery)
	})

	t.Run("a read error is reported", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) { return nil, errCASDriver }}
		_, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, errCASDriver)
	})

	t.Run("another attempt is obsolete", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) {
			return []TaskRow{storedRow(t, "t", "PENDING", 2)}, nil
		}}
		_, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, orchestrator_domain.ErrObsoleteDelivery)
	})

	t.Run("a deferred task not yet due is premature", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) {
			row := storedRow(t, "t", "RETRYING", 1)
			row.ExecuteAt = now.Add(time.Hour).Unix()
			return []TaskRow{row}, nil
		}}
		task, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, orchestrator_domain.ErrPrematureDelivery)
		require.NotNil(t, task)
	})

	t.Run("a premature task that cannot be decoded is reported", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) {
			row := storedRow(t, "t", "SCHEDULED", 1)
			row.ExecuteAt = now.Add(time.Hour).Unix()
			row.Payload = []byte("bad")
			return []TaskRow{row}, nil
		}}
		_, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.Error(t, err)
		require.NotErrorIs(t, err, orchestrator_domain.ErrPrematureDelivery)
	})

	t.Run("a task that keeps changing is obsolete", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) {
			return []TaskRow{storedRow(t, "t", "PENDING", 1)}, nil
		}}
		_, err := newCASCore(driver).ClaimTask(t.Context(), request)
		require.ErrorIs(t, err, orchestrator_domain.ErrObsoleteDelivery)
	})
}

func TestSettleTask(t *testing.T) {
	t.Parallel()

	settled := func(t *testing.T) *orchestrator_domain.Task {
		t.Helper()
		task := orchestrator_domain.NewTask("e", map[string]any{"a": "b"})
		task.Status = orchestrator_domain.StatusComplete
		task.Result = map[string]any{"ok": true}
		task.LastError = "earlier"
		return task
	}

	t.Run("settles with a successor and a rerun", func(t *testing.T) {
		t.Parallel()
		var created []string
		driver := &casDriver{
			settle: func(params TaskWriteParams) (TaskRow, bool, error) {
				assert.NotNil(t, params.Result)
				assert.Equal(t, "earlier", *params.LastError)
				return rowWithRerun(t, params.ID, "COMPLETE"), true, nil
			},
			createDedup: func(params CreateTaskParams) (bool, error) {
				created = append(created, params.ID)
				return true, nil
			},
			createTask: func(params CreateTaskParams) error {
				created = append(created, params.ID)
				return nil
			},
		}
		next := settled(t)
		successor := orchestrator_domain.NewTask("e", nil)
		outcome, err := newCASCore(driver).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: next, Successor: successor})
		require.NoError(t, err)
		require.NotNil(t, outcome.Successor)
		require.NotNil(t, outcome.Rerun)
		assert.Equal(t, "rerun-"+next.ID, outcome.Rerun.ID)
		assert.Equal(t, map[string]any{"version": "next"}, outcome.Rerun.Payload)
		assert.Len(t, created, 2)
	})

	t.Run("a held successor and rerun are not created", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{
			settle: func(params TaskWriteParams) (TaskRow, bool, error) {
				return rowWithRerun(t, params.ID, "COMPLETE"), true, nil
			},
			createDedup: func(CreateTaskParams) (bool, error) { return false, nil },
		}
		successor := orchestrator_domain.NewTask("e", nil)
		successor.DeduplicationKey = "held"
		outcome, err := newCASCore(driver).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: settled(t), Successor: successor})
		require.NoError(t, err)
		assert.Nil(t, outcome.Successor)
		assert.Nil(t, outcome.Rerun)
	})

	t.Run("an unsettled task is obsolete", func(t *testing.T) {
		t.Parallel()
		_, err := newCASCore(&casDriver{}).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: settled(t)})
		require.ErrorIs(t, err, orchestrator_domain.ErrObsoleteDelivery)
	})

	t.Run("driver failures are reported", func(t *testing.T) {
		t.Parallel()
		for name, driver := range map[string]*casDriver{
			"settle": {settle: func(TaskWriteParams) (TaskRow, bool, error) { return TaskRow{}, false, errCASDriver }},
			"successor": {
				settle: func(params TaskWriteParams) (TaskRow, bool, error) {
					return storedRow(t, params.ID, "COMPLETE", 1), true, nil
				},
				createTask: func(CreateTaskParams) error { return errCASDriver },
			},
			"clear rerun": {
				settle: func(params TaskWriteParams) (TaskRow, bool, error) {
					return rowWithRerun(t, params.ID, "COMPLETE"), true, nil
				},
				clearRerun: func(string) error { return errCASDriver },
			},
			"create rerun": {
				settle: func(params TaskWriteParams) (TaskRow, bool, error) {
					return rowWithRerun(t, params.ID, "COMPLETE"), true, nil
				},
				createDedup: func(CreateTaskParams) (bool, error) { return false, errCASDriver },
			},
		} {
			_, err := newCASCore(driver).SettleTask(t.Context(), orchestrator_domain.Settlement{
				Task: settled(t), Successor: orchestrator_domain.NewTask("e", nil),
			})
			require.ErrorIs(t, err, errCASDriver, name)
		}
	})

	t.Run("an unreadable rerun is reported", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{settle: func(params TaskWriteParams) (TaskRow, bool, error) {
			row := rowWithRerun(t, params.ID, "COMPLETE")
			row.RerunConfig = []byte("bad")
			return row, true, nil
		}}
		_, err := newCASCore(driver).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: settled(t)})
		require.ErrorIs(t, err, orchestrator_domain.ErrInvalidTaskConfig)
	})

	t.Run("unencodable values are reported", func(t *testing.T) {
		t.Parallel()
		bad := settled(t)
		bad.Result = map[string]any{"bad": make(chan int)}
		_, err := newCASCore(&casDriver{}).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: bad})
		require.Error(t, err)

		successor := orchestrator_domain.NewTask("e", map[string]any{"bad": func() {}})
		_, err = newCASCore(&casDriver{}).SettleTask(t.Context(), orchestrator_domain.Settlement{Task: settled(t), Successor: successor})
		require.Error(t, err)
	})
}

func TestTransitionTask(t *testing.T) {
	t.Parallel()

	moving := func() *orchestrator_domain.Task {
		task := orchestrator_domain.NewTask("e", nil)
		task.Status = orchestrator_domain.StatusProcessing
		task.OwnerInstance = "node"
		return task
	}
	from := []orchestrator_domain.TaskStatus{orchestrator_domain.StatusPending}

	t.Run("moves the task and creates its rerun", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{transition: func(params TaskWriteParams, statuses []string) (TaskRow, bool, error) {
			assert.Equal(t, "node", params.OwnerInstance)
			assert.Equal(t, []string{"PENDING"}, statuses)
			return rowWithRerun(t, params.ID, "FAILED"), true, nil
		}}
		outcome, err := newCASCore(driver).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving(), From: from})
		require.NoError(t, err)
		assert.NotNil(t, outcome.Rerun)
	})

	t.Run("an active task keeps its rerun request", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{transition: func(params TaskWriteParams, _ []string) (TaskRow, bool, error) {
			return rowWithRerun(t, params.ID, "PROCESSING"), true, nil
		}}
		outcome, err := newCASCore(driver).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving(), From: from})
		require.NoError(t, err)
		assert.Nil(t, outcome.Rerun)
	})

	t.Run("a refused move reports why", func(t *testing.T) {
		t.Parallel()
		_, err := newCASCore(&casDriver{}).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving()})
		require.ErrorIs(t, err, orchestrator_domain.ErrTaskNotFound)

		driver := &casDriver{getTasks: func([]string) ([]TaskRow, error) { return []TaskRow{storedRow(t, "t", "COMPLETE", 3)}, nil }}
		_, err = newCASCore(driver).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving(), From: from})
		require.ErrorIs(t, err, orchestrator_domain.ErrObsoleteDelivery)

		driver = &casDriver{getTasks: func([]string) ([]TaskRow, error) { return nil, errCASDriver }}
		_, err = newCASCore(driver).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving(), From: from})
		require.ErrorIs(t, err, errCASDriver)
	})

	t.Run("driver and encoding failures are reported", func(t *testing.T) {
		t.Parallel()
		driver := &casDriver{transition: func(TaskWriteParams, []string) (TaskRow, bool, error) { return TaskRow{}, false, errCASDriver }}
		_, err := newCASCore(driver).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: moving(), From: from})
		require.ErrorIs(t, err, errCASDriver)

		bad := moving()
		bad.Result = map[string]any{"bad": make(chan int)}
		_, err = newCASCore(&casDriver{}).TransitionTask(t.Context(), orchestrator_domain.Transition{Task: bad, From: from})
		require.Error(t, err)
	})
}

func TestRequestRerun(t *testing.T) {
	t.Parallel()

	rerun := orchestrator_domain.RerunRequest{ID: "r", Payload: map[string]any{"a": 1}}
	updated, err := newCASCore(&casDriver{}).RequestRerun(t.Context(), "", rerun)
	require.NoError(t, err)
	assert.False(t, updated, "an empty key requests nothing")

	driver := &casDriver{requestRerun: func(params RerunParams) (int64, error) {
		assert.Equal(t, "key", params.DeduplicationKey)
		return 1, nil
	}}
	updated, err = newCASCore(driver).RequestRerun(t.Context(), "key", rerun)
	require.NoError(t, err)
	assert.True(t, updated)

	driver = &casDriver{requestRerun: func(RerunParams) (int64, error) { return 0, errCASDriver }}
	_, err = newCASCore(driver).RequestRerun(t.Context(), "key", rerun)
	require.ErrorIs(t, err, errCASDriver)

	_, err = newCASCore(&casDriver{}).RequestRerun(t.Context(), "key", orchestrator_domain.RerunRequest{Payload: map[string]any{"bad": func() {}}})
	require.Error(t, err)
}

func TestBuildQueries(t *testing.T) {
	t.Parallel()

	failing := &casDriver{
		countUnsettled: func(string) (int64, error) { return 0, errCASDriver },
		listFailed:     func(string) ([]TaskRow, error) { return nil, errCASDriver },
		dispatchable:   func(DispatchPageParams) ([]TaskRow, error) { return nil, errCASDriver },
		markPublished:  func(int64, []string) error { return errCASDriver },
		listOrphaned:   func(int64, int64, int) ([]TaskRow, error) { return nil, errCASDriver },
		purge:          func(int64, int) (int64, error) { return 0, errCASDriver },
		upsertNode:     func(NodeLeaseParams) error { return errCASDriver },
		renewNode:      func(NodeLeaseParams) (int64, error) { return 0, errCASDriver },
		deleteNode:     func(string) error { return errCASDriver },
		listExpired:    func(int64, int) ([]string, error) { return nil, errCASDriver },
		touchOwned:     func(string, int64) (int64, error) { return 0, errCASDriver },
	}
	failingCore := newCASCore(failing)
	ctx := t.Context()
	now := time.Unix(100, 5)

	_, err := failingCore.CountUnsettled(ctx, "build")
	require.ErrorIs(t, err, errCASDriver)
	_, err = failingCore.ListFailedForBuild(ctx, "build")
	require.ErrorIs(t, err, errCASDriver)
	_, err = failingCore.DispatchablePage(ctx, orchestrator_domain.DispatchQuery{Now: now, Limit: 1})
	require.ErrorIs(t, err, errCASDriver)
	require.ErrorIs(t, failingCore.MarkPublished(ctx, []string{"a"}, now), errCASDriver)
	_, err = failingCore.ListOrphanedTasks(ctx, orchestrator_domain.OrphanQuery{Now: now, Limit: 1})
	require.ErrorIs(t, err, errCASDriver)
	_, err = failingCore.PurgeTerminal(ctx, now, 1)
	require.ErrorIs(t, err, errCASDriver)
	require.ErrorIs(t, failingCore.RegisterNode(ctx, orchestrator_domain.NodeLease{}), errCASDriver)
	require.ErrorIs(t, failingCore.RenewNode(ctx, orchestrator_domain.NodeLease{}), errCASDriver)
	require.ErrorIs(t, failingCore.DeregisterNode(ctx, "n"), errCASDriver)
	_, err = failingCore.ListExpiredNodes(ctx, now, 0)
	require.ErrorIs(t, err, errCASDriver)
	_, err = failingCore.TouchOwned(ctx, "n", now)
	require.ErrorIs(t, err, errCASDriver)

	var page DispatchPageParams
	working := newCASCore(&casDriver{
		countUnsettled: func(tag string) (int64, error) { return 3, nil },
		listFailed:     func(string) ([]TaskRow, error) { return []TaskRow{storedRow(t, "f", "FAILED", 1)}, nil },
		dispatchable: func(params DispatchPageParams) ([]TaskRow, error) {
			page = params
			return []TaskRow{storedRow(t, "d", "PENDING", 0)}, nil
		},
		listOrphaned: func(staleBefore, _ int64, _ int) ([]TaskRow, error) {
			assert.Equal(t, int64(101), staleBefore, "a part second rounds up")
			return nil, nil
		},
		purge:     func(int64, int) (int64, error) { return 2, nil },
		renewNode: func(NodeLeaseParams) (int64, error) { return 0, nil },
		listExpired: func(_ int64, limit int) ([]string, error) {
			assert.Equal(t, math.MaxInt32, limit)
			return []string{"x"}, nil
		},
		touchOwned: func(string, int64) (int64, error) { return 4, nil },
	})

	count, err := working.CountUnsettled(ctx, "")
	require.NoError(t, err)
	assert.Zero(t, count, "an untagged build has nothing unsettled")
	count, err = working.CountUnsettled(ctx, "build")
	require.NoError(t, err)
	assert.Equal(t, int64(3), count)

	failed, err := working.ListFailedForBuild(ctx, "build")
	require.NoError(t, err)
	assert.Len(t, failed, 1)

	tasks, err := working.DispatchablePage(ctx, orchestrator_domain.DispatchQuery{Now: now, Limit: 0})
	require.NoError(t, err)
	assert.Nil(t, tasks)
	_, err = working.DispatchablePage(ctx, orchestrator_domain.DispatchQuery{Now: now, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, int64(math.MinInt64), page.AfterTime)
	assert.Equal(t, int64(math.MaxInt64), page.PublishedBefore)
	_, err = working.DispatchablePage(ctx, orchestrator_domain.DispatchQuery{
		Now: now, Limit: 1, AfterTime: time.Unix(50, 0), AfterID: "a", PublishedBefore: time.Unix(60, 1),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(50), page.AfterTime)
	assert.Equal(t, "a", page.AfterID)
	assert.Equal(t, int64(61), page.PublishedBefore)

	require.NoError(t, working.MarkPublished(ctx, []string{"a", "b"}, now))
	orphans, err := working.ListOrphanedTasks(ctx, orchestrator_domain.OrphanQuery{Limit: 0})
	require.NoError(t, err)
	assert.Nil(t, orphans)
	_, err = working.ListOrphanedTasks(ctx, orchestrator_domain.OrphanQuery{StaleBefore: time.Unix(100, 1), Now: now, Limit: 1})
	require.NoError(t, err)

	purged, err := working.PurgeTerminal(ctx, now, 0)
	require.NoError(t, err)
	assert.Zero(t, purged)
	purged, err = working.PurgeTerminal(ctx, now, 5)
	require.NoError(t, err)
	assert.Equal(t, 2, purged)

	require.NoError(t, working.RegisterNode(ctx, orchestrator_domain.NodeLease{Instance: "n"}))
	require.ErrorIs(t, working.RenewNode(ctx, orchestrator_domain.NodeLease{Instance: "n"}), orchestrator_domain.ErrLeaseLost)
	require.NoError(t, working.DeregisterNode(ctx, "n"))
	expired, err := working.ListExpiredNodes(ctx, now, -1)
	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, expired)
	touched, err := working.TouchOwned(ctx, "n", now)
	require.NoError(t, err)
	assert.Equal(t, int64(4), touched)
}

func TestRetryTransient(t *testing.T) {
	t.Parallel()

	calls := 0
	driver := &casDriver{
		upsertNode: func(NodeLeaseParams) error {
			calls++
			if calls < 3 {
				return errCASTransient
			}
			return nil
		},
		transient: func(err error) bool { return errors.Is(err, errCASTransient) },
	}
	retrying := newCASCore(driver)
	retrying.inTransaction = false
	require.NoError(t, retrying.RegisterNode(t.Context(), orchestrator_domain.NodeLease{Instance: "n"}))
	assert.Equal(t, 3, calls, "a transient failure is retried")

	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errCASDriver)
	calls = 0
	driver.upsertNode = func(NodeLeaseParams) error {
		calls++
		return errCASTransient
	}
	require.ErrorIs(t, retrying.RegisterNode(ctx, orchestrator_domain.NodeLease{}), errCASTransient)
	assert.Equal(t, 1, calls, "a cancelled context stops retrying")
}

func TestWriteTimeAndHelpers(t *testing.T) {
	t.Parallel()

	c := newCASCore(&casDriver{})
	at := time.Unix(5, 0)
	assert.Equal(t, at, c.writeTime(at))
	assert.False(t, c.writeTime(time.Time{}).IsZero())

	assert.Zero(t, unixOrZero(time.Time{}))
	assert.True(t, timeOrZero(0).IsZero())
	assert.Equal(t, time.Unix(7, 0).UTC(), timeOrZero(7))

	original := orchestrator_domain.NewTask("e", map[string]any{"a": "b"})
	original.Rerun = &orchestrator_domain.RerunRequest{Payload: map[string]any{"c": "d"}}
	copied := copyTask(original)
	copied.Payload["a"] = "changed"
	copied.Rerun.Payload["c"] = "changed"
	assert.Equal(t, "b", original.Payload["a"])
	assert.Equal(t, "d", original.Rerun.Payload["c"])

	lease := nodeLeaseParams(orchestrator_domain.NodeLease{Instance: "n", NodeID: "id", StartedAt: at, RenewedAt: at, ExpiresAt: at})
	assert.Equal(t, NodeLeaseParams{Instance: "n", NodeID: "id", StartedAt: 5, RenewedAt: 5, ExpiresAt: 5}, lease)
}

func TestWithTaskDataCodec(t *testing.T) {
	t.Parallel()

	c, ok := New(nil, stubDriver{}, WithTaskDataCodec(orchestrator_domain.TaskDataCodec{MaxDataBytes: 64})).(*core)
	require.True(t, ok)
	_, err := buildCreateTaskParams(c.codec, orchestrator_domain.NewTask("e", map[string]any{"big": strings.Repeat("x", 128)}), time.Now())
	require.Error(t, err, "the configured limit applies")
}
