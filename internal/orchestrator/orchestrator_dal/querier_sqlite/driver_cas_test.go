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

package querier_sqlite

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/orchestrator/orchestrator_dal"
	"piko.sh/piko/internal/orchestrator/orchestrator_dal/dalcore"
	dbpkg "piko.sh/piko/internal/orchestrator/orchestrator_dal/querier_sqlite/db"
)

func TestDriver_CASWritesBindNullableFields(t *testing.T) {
	t.Parallel()

	fromStatuses := []string{"PROCESSING"}
	runNullableWriteCases(t, []nullableWriteCase{
		{name: "SettleTask last error", write: func(ctx context.Context, taskDriver *driver, value *string) error {
			_, _, err := taskDriver.SettleTask(ctx, dalcore.TaskWriteParams{ID: "task-1", LastError: value})
			return err
		}},
		{name: "SettleTask result", write: func(ctx context.Context, taskDriver *driver, value *string) error {
			_, _, err := taskDriver.SettleTask(ctx, dalcore.TaskWriteParams{ID: "task-1", Result: bytesOrNil(value)})
			return err
		}},
		{name: "TransitionTask last error", write: func(ctx context.Context, taskDriver *driver, value *string) error {
			_, _, err := taskDriver.TransitionTask(ctx, dalcore.TaskWriteParams{ID: "task-1", LastError: value}, fromStatuses)
			return err
		}},
		{name: "TransitionTask result", write: func(ctx context.Context, taskDriver *driver, value *string) error {
			_, _, err := taskDriver.TransitionTask(ctx, dalcore.TaskWriteParams{ID: "task-1", Result: bytesOrNil(value)}, fromStatuses)
			return err
		}},
	})
}

func TestDriver_RequestRerunBindsEveryFieldAsAValue(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		params dalcore.RerunParams
	}{
		{
			name:   "populated fields",
			params: dalcore.RerunParams{ID: "rerun-1", Payload: []byte("payload"), Config: []byte("config"), DeduplicationKey: "key-1"},
		},
		{
			name:   "empty fields stay empty values rather than NULL",
			params: dalcore.RerunParams{ID: "", Payload: []byte{}, Config: []byte{}, DeduplicationKey: ""},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			taskDriver, connector := newCapturingDriver(t)
			_, err := taskDriver.RequestRerun(t.Context(), testCase.params)
			require.NoError(t, err)

			statements := connector.recorded()
			require.Len(t, statements, 1)
			assert.Equal(t, []sqldriver.Value{
				testCase.params.ID, testCase.params.Payload, testCase.params.Config, testCase.params.DeduplicationKey,
			}, statements[0])
		})
	}
}

func bytesOrNil(value *string) []byte {
	if value == nil {
		return nil
	}
	return []byte(*value)
}

var (
	errFailingDatabase = errors.New("failing database")
)

type failingConnector struct{}

type failingConn struct{}

func (failingConnector) Connect(context.Context) (sqldriver.Conn, error) { return failingConn{}, nil }

func (failingConnector) Driver() sqldriver.Driver { return failingDriver{} }

type failingDriver struct{}

func (failingDriver) Open(string) (sqldriver.Conn, error) { return failingConn{}, nil }

func (failingConn) Prepare(string) (sqldriver.Stmt, error) { return nil, errFailingDatabase }

func (failingConn) Close() error { return nil }

func (failingConn) Begin() (sqldriver.Tx, error) { return nil, errFailingDatabase }

func (failingConn) ExecContext(context.Context, string, []sqldriver.NamedValue) (sqldriver.Result, error) {
	return nil, errFailingDatabase
}

func (failingConn) QueryContext(context.Context, string, []sqldriver.NamedValue) (sqldriver.Rows, error) {
	return nil, errFailingDatabase
}

type driverCall struct {
	call func(ctx context.Context, taskDriver *driver) error
	name string
}

func everyDriverCall() []driverCall {
	ignore := func(err error) error { return err }
	return []driverCall{
		{name: "ClaimTask", call: func(ctx context.Context, d *driver) error {
			_, _, err := d.ClaimTask(ctx, dalcore.ClaimTaskParams{ID: "t"})
			return err
		}},
		{name: "SettleTask", call: func(ctx context.Context, d *driver) error {
			_, _, err := d.SettleTask(ctx, dalcore.TaskWriteParams{ID: "t"})
			return err
		}},
		{name: "TransitionTask", call: func(ctx context.Context, d *driver) error {
			_, _, err := d.TransitionTask(ctx, dalcore.TaskWriteParams{ID: "t"}, []string{"PENDING"})
			return err
		}},
		{name: "ClearRerun", call: func(ctx context.Context, d *driver) error { return ignore(d.ClearRerun(ctx, "t")) }},
		{name: "CountUnsettledForBuild", call: func(ctx context.Context, d *driver) error {
			_, err := d.CountUnsettledForBuild(ctx, "b")
			return err
		}},
		{name: "ListFailedForBuild", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListFailedForBuild(ctx, "b")
			return err
		}},
		{name: "DispatchablePage", call: func(ctx context.Context, d *driver) error {
			_, err := d.DispatchablePage(ctx, dalcore.DispatchPageParams{Limit: 1})
			return err
		}},
		{name: "MarkPublished", call: func(ctx context.Context, d *driver) error { return d.MarkPublished(ctx, 1, []string{"t"}) }},
		{name: "ListOrphanedTasks", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListOrphanedTasks(ctx, 1, 2, 3)
			return err
		}},
		{name: "PurgeTerminal", call: func(ctx context.Context, d *driver) error {
			_, err := d.PurgeTerminal(ctx, 1, 2)
			return err
		}},
		{name: "UpsertNode", call: func(ctx context.Context, d *driver) error {
			return d.UpsertNode(ctx, dalcore.NodeLeaseParams{Instance: "n"})
		}},
		{name: "RenewNode", call: func(ctx context.Context, d *driver) error {
			_, err := d.RenewNode(ctx, dalcore.NodeLeaseParams{Instance: "n"})
			return err
		}},
		{name: "DeleteNode", call: func(ctx context.Context, d *driver) error { return d.DeleteNode(ctx, "n") }},
		{name: "ListExpiredNodes", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListExpiredNodes(ctx, 1, 2)
			return err
		}},
		{name: "TouchOwned", call: func(ctx context.Context, d *driver) error {
			_, err := d.TouchOwned(ctx, "n", 1)
			return err
		}},
		{name: "CreateTasksBatch", call: func(ctx context.Context, d *driver) error {
			return d.CreateTasksBatch(ctx, []dalcore.CreateTaskBatchParams{{ID: "a"}, {ID: "b"}})
		}},
		{name: "GetWorkflowStatus", call: func(ctx context.Context, d *driver) error {
			_, err := d.GetWorkflowStatus(ctx, "w")
			return err
		}},
		{name: "PromoteScheduledTasks", call: func(ctx context.Context, d *driver) error {
			_, err := d.PromoteScheduledTasks(ctx, 1, 2)
			return err
		}},
		{name: "PendingTaskCount", call: func(ctx context.Context, d *driver) error {
			_, err := d.PendingTaskCount(ctx)
			return err
		}},
		{name: "CreateWorkflowReceipt", call: func(ctx context.Context, d *driver) error {
			return d.CreateWorkflowReceipt(ctx, dalcore.CreateWorkflowReceiptParams{})
		}},
		{name: "GetPendingReceiptsByNode", call: func(ctx context.Context, d *driver) error {
			_, err := d.GetPendingReceiptsByNode(ctx, "n")
			return err
		}},
		{name: "GetPendingReceiptsByWorkflow", call: func(ctx context.Context, d *driver) error {
			_, err := d.GetPendingReceiptsByWorkflow(ctx, "w")
			return err
		}},
		{name: "CleanupOldResolvedReceipts", call: func(ctx context.Context, d *driver) error {
			_, err := d.CleanupOldResolvedReceipts(ctx, 1)
			return err
		}},
		{name: "TimeoutStaleReceipts", call: func(ctx context.Context, d *driver) error {
			_, err := d.TimeoutStaleReceipts(ctx, 1, 2)
			return err
		}},
		{name: "ListFailedTasks", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListFailedTasks(ctx)
			return err
		}},
		{name: "ListTaskStatusCounts", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListTaskStatusCounts(ctx)
			return err
		}},
		{name: "ListRecentTasks", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListRecentTasks(ctx, 1)
			return err
		}},
		{name: "ListWorkflowSummary", call: func(ctx context.Context, d *driver) error {
			_, err := d.ListWorkflowSummary(ctx, 1)
			return err
		}},
		{name: "WorkflowError", call: func(ctx context.Context, d *driver) error {
			_, err := d.WorkflowError(ctx, "w")
			return err
		}},
		{name: "CreateWithDedup", call: func(ctx context.Context, d *driver) error {
			_, err := d.CreateWithDedup(ctx, dalcore.CreateTaskParams{ID: "t"})
			return err
		}},
		{name: "GetTasksByID", call: func(ctx context.Context, d *driver) error {
			_, err := d.GetTasksByID(ctx, []string{"t"})
			return err
		}},
	}
}

func TestDriver_EveryCallReachesTheDatabase(t *testing.T) {
	t.Parallel()

	for _, testCase := range everyDriverCall() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			taskDriver, connector := newCapturingDriver(t)
			_ = testCase.call(t.Context(), taskDriver)
			assert.NotEmpty(t, connector.recorded(), "the call runs a statement")
		})
	}
}

func TestDriver_EveryCallReportsDatabaseFailures(t *testing.T) {
	t.Parallel()

	database := sql.OpenDB(failingConnector{})
	t.Cleanup(func() { _ = database.Close() })
	taskDriver := &driver{queries: dbpkg.New(database)}
	for _, testCase := range everyDriverCall() {
		require.Error(t, testCase.call(t.Context(), taskDriver), testCase.name)
	}
}

func TestDriver_WithTx(t *testing.T) {
	t.Parallel()

	taskDriver, _ := newCapturingDriver(t)
	assert.NotNil(t, taskDriver.WithTx(&sql.Tx{}))
}

func TestCheckSchema(t *testing.T) {
	t.Parallel()

	failing := sql.OpenDB(failingConnector{})
	t.Cleanup(func() { _ = failing.Close() })
	require.ErrorIs(t, CheckSchema(t.Context(), failing), orchestrator_dal.ErrSchemaOutdated)

	empty := sql.OpenDB(&capturingConnector{})
	t.Cleanup(func() { _ = empty.Close() })
	require.ErrorIs(t, CheckSchema(t.Context(), empty), orchestrator_dal.ErrSchemaOutdated,
		"a schema without binary payload columns is outdated")

	current := sql.OpenDB(&capturingConnector{rows: [][]sqldriver.Value{{int64(1)}}})
	t.Cleanup(func() { _ = current.Close() })
	require.NoError(t, CheckSchema(t.Context(), current))
}

func TestDriver_IsTransient(t *testing.T) {
	t.Parallel()

	taskDriver := &driver{}
	assert.True(t, taskDriver.IsTransient(codedError(5)))
	assert.True(t, taskDriver.IsTransient(codedError(6|1<<8)))
	assert.False(t, taskDriver.IsTransient(codedError(19)))
	assert.True(t, taskDriver.IsTransient(errors.New("database is locked")))
	assert.False(t, taskDriver.IsTransient(nil))
}

type codedError int

func (e codedError) Error() string { return "coded" }

func (e codedError) Code() int { return int(e) }
