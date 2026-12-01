package database

import (
	"context"
	"fmt"
	"os"

	"github.com/uptrace/bun/migrate"
)

// RunMigrations discovers and applies SQL migrations from directory.
func RunMigrations(ctx context.Context, service Service, directory string) error {
	if service == nil {
		return fmt.Errorf("database service is required")
	}
	if _, err := os.Stat(directory); err != nil {
		return fmt.Errorf("stat migrations directory: %w", err)
	}

	migrations := migrate.NewMigrations()
	if err := migrations.Discover(os.DirFS(directory)); err != nil {
		return fmt.Errorf("discover migrations: %w", err)
	}

	migrator := migrate.NewMigrator(service.DB(), migrations)
	if err := migrator.Init(ctx); err != nil {
		return fmt.Errorf("initialize migrations: %w", err)
	}

	if _, err := migrator.Migrate(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}
