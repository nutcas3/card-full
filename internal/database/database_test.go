package database

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func mustStartPostgresContainer() (func(context.Context, ...testcontainers.TerminateOption) error, error) {
	var (
		dbName = "database"
		dbPwd  = "password"
		dbUser = "user"
	)

	dbContainer, err := postgres.Run(
		context.Background(),
		"postgres:17.12-alpine3.23",
		postgres.WithDatabase(dbName),
		postgres.WithUsername(dbUser),
		postgres.WithPassword(dbPwd),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(5*time.Second)),
	)
	if err != nil {
		return nil, err
	}

	database = dbName
	password = dbPwd
	username = dbUser

	dbHost, err := dbContainer.Host(context.Background())
	if err != nil {
		return dbContainer.Terminate, err
	}

	dbPort, err := dbContainer.MappedPort(context.Background(), "5432/tcp")
	if err != nil {
		return dbContainer.Terminate, err
	}

	host = dbHost
	port = dbPort.Port()
	schema = "public"

	return dbContainer.Terminate, err
}

func TestMain(m *testing.M) {
	teardown, err := mustStartPostgresContainer()
	if err != nil {
		log.Fatalf("could not start postgres container: %v", err)
	}

	code := m.Run()

	if teardown != nil && teardown(context.Background()) != nil {
		log.Fatalf("could not teardown postgres container: %v", err)
	}
	os.Exit(code)
}

func testDSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable&search_path=%s", username, password, host, port, database, schema)
}

func newTestService(t *testing.T) Service {
	t.Helper()
	service := NewWithDSN(testDSN())
	t.Cleanup(func() {
		if err := service.Close(); err != nil {
			t.Errorf("close database service: %v", err)
		}
	})
	return service
}

func TestNew(t *testing.T) {
	srv := newTestService(t)
	if srv == nil {
		t.Fatal("NewWithDSN() returned nil")
	}
	if srv.DB() == nil {
		t.Fatal("expected Bun database handle")
	}
}

func TestHealth(t *testing.T) {
	srv := newTestService(t)

	stats := srv.Health()

	if stats["status"] != "up" {
		t.Fatalf("expected status to be up, got %s", stats["status"])
	}

	if _, ok := stats["error"]; ok {
		t.Fatalf("expected error not to be present")
	}

	if stats["message"] != "It's healthy" {
		t.Fatalf("expected message to be 'It's healthy', got %s", stats["message"])
	}
}

func TestClose(t *testing.T) {
	srv := NewWithDSN(testDSN())

	if srv.Close() != nil {
		t.Fatalf("expected Close() to return nil")
	}
}

func TestRunMigrations(t *testing.T) {
	srv := newTestService(t)
	migrationsPath := filepath.Join("..", "..", "migrations")

	if err := RunMigrations(context.Background(), srv, migrationsPath); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	var tableName *string
	if err := srv.DB().QueryRowContext(context.Background(), "SELECT to_regclass('public.assets')").Scan(&tableName); err != nil {
		t.Fatalf("check assets table: %v", err)
	}
	if tableName == nil {
		t.Fatal("expected assets table to exist")
	}
}
