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

package bootstrap

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	registrydb "piko.sh/piko/internal/registry/registry_dal/querier_sqlite/db"
)

type countingConnector struct {
	prepares atomic.Int64
}

func (c *countingConnector) Connect(context.Context) (driver.Conn, error) {
	return &countingConn{connector: c}, nil
}

func (*countingConnector) Driver() driver.Driver { return fakeDriver{} }

type countingConn struct {
	fakeConn
	connector *countingConnector
}

func (c *countingConn) Prepare(string) (driver.Stmt, error) {
	c.connector.prepares.Add(1)
	return fakeStmt{}, nil
}

func openCountingDB(t *testing.T) (*sql.DB, *countingConnector) {
	t.Helper()
	connector := &countingConnector{}
	database := sql.OpenDB(connector)
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	return database, connector
}

type recordingWrapper struct {
	stubDBTX
	wrapped []any
}

type wrappedMarker struct {
	stubDBTX
	inner any
}

func (r *recordingWrapper) WrapDBTX(inner any) any {
	r.wrapped = append(r.wrapped, inner)
	return &wrappedMarker{inner: inner}
}

func TestWrapDBTX_LetsAnInnerWrapperWrapFirst(t *testing.T) {
	t.Parallel()

	layer := &recordingWrapper{}
	instrumented := newOTelDBTX(layer, "sqlite", "testdb", nil, nil)
	transaction := &stubDBTX{}

	wrapped, ok := instrumented.WrapDBTX(transaction).(*otelDBTX)
	require.True(t, ok, "the instrumentation stays outermost")

	require.Equal(t, []any{transaction}, layer.wrapped, "the inner layer is asked to wrap the transaction")
	marker, ok := wrapped.inner.(*wrappedMarker)
	require.True(t, ok, "the instrumentation wraps what the inner layer returned")
	assert.Same(t, transaction, marker.inner)
}

func TestWrapDBTX_APlainInnerConnectionIsNotAskedToWrap(t *testing.T) {
	t.Parallel()

	instrumented := newOTelDBTX(&stubDBTX{}, "sqlite", "testdb", nil, nil)
	other := &stubDBTX{}

	wrapped, ok := instrumented.WrapDBTX(other).(*otelDBTX)
	require.True(t, ok)
	assert.Same(t, other, wrapped.inner)
}

func TestPrepareQuerierStatements_ReusesStatementsInsideAndOutsideTransactions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	database, connector := openCountingDB(t)
	observer := &captureObserver{}
	observed := newOTelDBTX(database, "sqlite", "registry", nil, observer)

	queryDB, err := prepareQuerierStatements(ctx, "registry", database, observed, registrydb.Prepare)
	require.NoError(t, err)
	preparedAtStart := connector.prepares.Load()
	require.Positive(t, preparedAtStart, "the static queries are prepared up front")

	queries := registrydb.New(queryDB)
	parameters := registrydb.AddGCHintParams{BackendID: "b-1", StorageKey: "k-1", CreatedAt: 1}
	for range 3 {
		require.NoError(t, queries.AddGCHint(ctx, parameters))
	}

	transaction, err := database.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = transaction.Rollback() })
	inTransaction := queries.WithTx(transaction)
	for range 3 {
		require.NoError(t, inTransaction.AddGCHint(ctx, parameters))
	}

	assert.Equal(t, preparedAtStart, connector.prepares.Load(),
		"no statement is prepared again, inside a transaction or out of one")
	assert.Len(t, observer.obs, 6, "every statement is still instrumented")
}

func TestPrepareQuerierStatements_WithoutPreparationEachStatementIsPlannedAgain(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	database, connector := openCountingDB(t)
	queries := registrydb.New(newOTelDBTX(database, "sqlite", "registry", nil, nil))

	for range 3 {
		require.NoError(t, queries.AddGCHint(ctx, registrydb.AddGCHintParams{BackendID: "b-1", StorageKey: "k-1", CreatedAt: 1}))
	}

	assert.Equal(t, int64(3), connector.prepares.Load(),
		"the comparison the prepared path is measured against")
}

func TestPrepareQuerierStatements_WorksWithoutInstrumentation(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	database, connector := openCountingDB(t)

	queryDB, err := prepareQuerierStatements(ctx, "registry", database, database, registrydb.Prepare)
	require.NoError(t, err)
	preparedAtStart := connector.prepares.Load()

	_, isPrepared := queryDB.(*registrydb.PreparedDBTX)
	assert.True(t, isPrepared, "the raw connection is replaced by the prepared statements")
	require.NoError(t, registrydb.New(queryDB).AddGCHint(ctx, registrydb.AddGCHintParams{BackendID: "b-1", StorageKey: "k-1", CreatedAt: 1}))
	assert.Equal(t, preparedAtStart, connector.prepares.Load())
}

func TestPrepareQuerierStatements_AFailedPrepareStopsStartUp(t *testing.T) {
	t.Parallel()

	database, _ := openCountingDB(t)
	prepareErr := errors.New("no such column: data_fbs")
	failing := func(context.Context, *sql.DB) (*registrydb.PreparedDBTX, error) {
		return nil, prepareErr
	}

	queryDB, err := prepareQuerierStatements(t.Context(), "registry", database, database, failing)

	require.ErrorIs(t, err, prepareErr)
	assert.ErrorContains(t, err, "preparing the registry database statements")
	assert.Nil(t, queryDB)
}
