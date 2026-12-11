package backend_test

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestMigrationsUpDownUp(t *testing.T) {
	url := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL to run PostgreSQL migration integration test")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	dir := "migrations"
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if err := goose.DownTo(db, dir, 0); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("migrate up after rollback: %v", err)
	}
}
