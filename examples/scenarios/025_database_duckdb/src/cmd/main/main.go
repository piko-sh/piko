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

package main

import (
	"database/sql"
	"io/fs"
	"os"

	_ "github.com/duckdb/duckdb-go/v2"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/db/db_engine_duckdb"
	"piko.sh/piko/wdk/logger"

	salesdb "testmodule/db"
	_ "testmodule/dist"
)

func main() {
	logger.AddPrettyOutput()

	command := piko.RunModeDev
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	if mkdirErr := os.MkdirAll("./data", 0o755); mkdirErr != nil {
		panic("creating data directory: " + mkdirErr.Error())
	}

	database, err := sql.Open("duckdb", "./data/sales.duckdb")
	if err != nil {
		panic(err)
	}

	// DuckDB has no querier migration dialect. Apply the schema only to a new database so
	// each restart does not insert the sample rows again.
	var existing int
	if countErr := database.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_name = 'sales'").Scan(&existing); countErr != nil {
		panic("checking for the schema: " + countErr.Error())
	}
	if existing == 0 {
		schema, readErr := fs.ReadFile(salesdb.Migrations, "migrations/001_sales.up.sql")
		if readErr != nil {
			panic("reading schema: " + readErr.Error())
		}
		if _, execErr := database.Exec(string(schema)); execErr != nil {
			panic("applying schema: " + execErr.Error())
		}
	}

	ssr := piko.New(
		piko.WithDatabase("sales", &db.DatabaseRegistration{
			DB:           database,
			EngineConfig: db_engine_duckdb.DuckDB(),
		}),
		piko.WithCSSReset(piko.WithCSSResetComplete()),
		piko.WithWebsiteConfig(piko.WebsiteConfig{
			Fonts: []piko.FontDefinition{
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=DynaPuff:wght@400..700&display=swap"},
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=Figtree:ital,wght@0,300..900;1,300..900&display=swap"},
				{Type: "google", URL: "https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@400;500;600&display=swap"},
			},
		}),
		piko.WithDevWidget(),
		piko.WithDevHotreload(),
		piko.WithMonitoring(),
	)
	if err := ssr.Run(command); err != nil {
		panic(err)
	}
}
