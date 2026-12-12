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

func TestAutoApprovePolicyMigration(t *testing.T) {
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL to run PostgreSQL migration integration test")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	schema := "harness_policy_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE") })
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
	t.Cleanup(func() { _ = db.Close() })
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	const dir = "migrations"
	insert := func(policy string) error {
		_, err := db.Exec(`INSERT INTO automations (owner_id, name, trigger_kind, cron_expression, time_zone, target, prompt_template, policy)
			SELECT id, 'a', 'CRON', '0 9 * * *', 'UTC', '{}', 'p', $1 FROM users LIMIT 1`, policy)
		return err
	}
	if err := goose.UpTo(db, dir, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users (keycloak_subject, display_name) VALUES ('s', 'Owner')"); err != nil {
		t.Fatal(err)
	}
	if err := insert("APPROVAL_REQUIRED"); err != nil {
		t.Fatal(err)
	}
	if err := insert("AUTO_APPROVE"); err == nil {
		t.Fatal("the old schema accepted AUTO_APPROVE")
	}
	// Stop at the migration under test: Down below must undo it, not whatever migration came after.
	if err := goose.UpTo(db, dir, 8); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	if err := insert("AUTO_APPROVE"); err != nil {
		t.Fatalf("AUTO_APPROVE after the migration: %v", err)
	}
	if err := goose.Down(db, dir); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	var auto, kept int
	if err := db.QueryRow(`SELECT count(*) FILTER (WHERE policy='AUTO_APPROVE'), count(*) FILTER (WHERE policy='APPROVAL_REQUIRED') FROM automations`).Scan(&auto, &kept); err != nil || auto != 0 || kept != 1 {
		t.Fatalf("after down: auto=%d kept=%d err=%v (existing policies must stay, AUTO_APPROVE falls back)", auto, kept, err)
	}
	if err := goose.Up(db, dir); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}
