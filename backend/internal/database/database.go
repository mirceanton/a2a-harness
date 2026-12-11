package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/migrations"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

type Database struct {
	Pool    *pgxpool.Pool
	Queries *db.Queries
}

func Open(ctx context.Context, url string) (*Database, error) {
	p, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("configure database pool: %w", err)
	}
	if err = p.Ping(ctx); err != nil {
		p.Close()
		return nil, fmt.Errorf("connect database: %w", err)
	}
	return &Database{p, db.New(p)}, nil
}
func Migrate(ctx context.Context, url, action string) error {
	d, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, d, migrations.FS, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	switch action {
	case "up":
		_, err = provider.Up(ctx)
	case "down":
		_, err = provider.Down(ctx)
	case "status":
		var s []*goose.MigrationStatus
		s, err = provider.Status(ctx)
		if err == nil {
			for _, v := range s {
				fmt.Printf("%d %s\n", v.Source.Version, v.State)
			}
		}
	default:
		return fmt.Errorf("unknown migration action %q", action)
	}
	return err
}
