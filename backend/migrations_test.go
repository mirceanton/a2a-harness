package backend_test

import (
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestMigrationsUpDownUp(t *testing.T) {
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL to run PostgreSQL migration integration test")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := "harness_migrations_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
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
	if err := goose.UpTo(db, dir, 3); err != nil {
		t.Fatalf("migrate to pre-username schema: %v", err)
	}
	if _, err := db.Exec("INSERT INTO users (keycloak_subject, display_name) VALUES ('legacy-subject', 'Legacy User')"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	var name, username string
	if err := db.QueryRow("SELECT display_name, username FROM users WHERE keycloak_subject = 'legacy-subject'").Scan(&name, &username); err != nil {
		t.Fatal(err)
	}
	if name != "Legacy User" || username != "" {
		t.Fatalf("after migration: name = %q, username = %q", name, username)
	}
	if err := goose.DownTo(db, dir, 0); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("migrate up after rollback: %v", err)
	}
}
