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
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/db/db_engine_mysql"
	"piko.sh/piko/wdk/logger"

	blogdb "testmodule/db"
	_ "testmodule/dist"
)

func main() {
	logger.AddPrettyOutput()

	ctx := context.Background()

	// Start a MySQL container so the user does not need any external setup.
	fmt.Println("[mysql-blog] Starting MySQL container...")
	container, dsn := startMySQL(ctx)
	defer func() {
		fmt.Println("[mysql-blog] Stopping MySQL container...")
		_ = container.Terminate(ctx)
	}()

	// Open the MySQL connection with retry, since the container may need a moment after
	// reporting ready before it actually accepts connections.
	database, err := connectWithRetry("mysql", dsn, 10, 2*time.Second)
	if err != nil {
		panic(fmt.Sprintf("opening MySQL connection: %v", err))
	}
	fmt.Println("[mysql-blog] Connected to MySQL")

	// Run migrations.
	migrator, err := db.NewMigrator(db_engine_mysql.MySQL(), database, blogdb.Migrations, "migrations")
	if err != nil {
		panic(fmt.Sprintf("creating migration service: %v", err))
	}

	if _, err := migrator.Up(ctx); err != nil {
		panic(fmt.Sprintf("running migrations: %v", err))
	}
	fmt.Println("[mysql-blog] Migrations applied")

	// Apply seed data if the database has not been seeded yet.
	seeder, err := db.NewSeeder(db_engine_mysql.MySQL(), database, blogdb.Seeds, "seeds")
	if err != nil {
		panic(fmt.Sprintf("creating seed service: %v", err))
	}

	if applied, err := seeder.Apply(ctx); err != nil {
		panic(fmt.Sprintf("applying seeds: %v", err))
	} else if applied > 0 {
		fmt.Printf("[mysql-blog] %d seed(s) applied\n", applied)
	}

	command := piko.RunModeDev
	if len(os.Args) > 1 {
		command = os.Args[1]
	}

	ssr := piko.New(
		piko.WithDatabase("blog", &db.DatabaseRegistration{
			DB:           database,
			EngineConfig: db_engine_mysql.MySQL(),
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

// startMySQL starts a MySQL 8 container and returns the container handle alongside a DSN
// suitable for sql.Open.
func startMySQL(ctx context.Context) (testcontainers.Container, string) {
	request := testcontainers.ContainerRequest{
		Image:        "mysql:8",
		ExposedPorts: []string{"3306/tcp"},
		Env: map[string]string{
			"MYSQL_ROOT_PASSWORD": "password",
			"MYSQL_DATABASE":      "blog",
		},
		// MySQL logs "ready for connections" twice: once during bootstrap and once when fully
		// ready. Wait for the second occurrence.
		WaitingFor: wait.ForLog("ready for connections").
			WithOccurrence(2).
			WithStartupTimeout(120 * time.Second),
	}

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	})
	if err != nil {
		panic(fmt.Sprintf("starting MySQL container: %v", err))
	}

	host, err := container.Host(ctx)
	if err != nil {
		panic(fmt.Sprintf("getting container host: %v", err))
	}

	port, err := container.MappedPort(ctx, "3306/tcp")
	if err != nil {
		panic(fmt.Sprintf("getting container port: %v", err))
	}

	dsn := fmt.Sprintf("root:password@tcp(%s:%s)/blog?parseTime=true", host, port.Port())
	fmt.Printf("[mysql-blog] MySQL ready at %s:%s\n", host, port.Port())

	return container, dsn
}

// connectWithRetry attempts to open and ping a database connection, retrying on failure.
// MySQL containers sometimes need a moment after the wait condition passes before they
// truly accept connections.
func connectWithRetry(driverName, dsn string, maxAttempts int, delay time.Duration) (*sql.DB, error) {
	var database *sql.DB
	var err error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		database, err = sql.Open(driverName, dsn)
		if err != nil {
			fmt.Printf("[mysql-blog] Connection attempt %d/%d failed (open): %v\n", attempt, maxAttempts, err)
			time.Sleep(delay)
			continue
		}

		if pingErr := database.Ping(); pingErr != nil {
			_ = database.Close()
			fmt.Printf("[mysql-blog] Connection attempt %d/%d failed (ping): %v\n", attempt, maxAttempts, pingErr)
			time.Sleep(delay)
			continue
		}

		return database, nil
	}

	return nil, fmt.Errorf("failed after %d attempts: %w", maxAttempts, err)
}
