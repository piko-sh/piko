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

package querier_postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"piko.sh/piko/internal/orchestrator/orchestrator_dal"
)

const (
	// schemaProbe checks for the columns and tables required by the newest migration.
	schemaProbe = `SELECT t.build_tag, t.is_fatal, t.scheduled_execute_at, t.background, t.owner_instance,
t.last_published_at, t.rerun_id, t.rerun_payload, t.rerun_config, n.instance, n.expires_at
FROM orchestrator_tasks t, orchestrator_nodes n WHERE 1 = 0`

	// binaryColumnsProbe finds a row only once task payloads are stored as binary frames.
	binaryColumnsProbe = `SELECT 1 FROM information_schema.columns WHERE table_name = 'orchestrator_tasks' AND column_name = 'payload' AND data_type = 'bytea'`

	// schemaRemedy tells the operator how to bring the schema up to date.
	schemaRemedy = "apply the orchestrator migrations (wdk/db/db_schema_orchestrator_postgres.Migrations) " +
		"to this database, or let piko run them by registering them with the database"
)

// CheckSchema verifies that the orchestrator database has every migration applied.
//
// Takes database (*sql.DB) which is the orchestrator database.
//
// Returns error which wraps orchestrator_dal.ErrSchemaOutdated, naming the remedy, when a
// migration is missing.
func CheckSchema(ctx context.Context, database *sql.DB) error {
	rows, err := database.QueryContext(ctx, schemaProbe)
	if err != nil {
		return fmt.Errorf("%w: %w; "+schemaRemedy, orchestrator_dal.ErrSchemaOutdated, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("closing the schema probe: %w", err)
	}
	var found int
	err = database.QueryRowContext(ctx, binaryColumnsProbe).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: task payloads are not stored as binary frames; "+schemaRemedy, orchestrator_dal.ErrSchemaOutdated)
	}
	if err != nil {
		return fmt.Errorf("%w: %w; "+schemaRemedy, orchestrator_dal.ErrSchemaOutdated, err)
	}
	return nil
}
