package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrecedence(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	secret := filepath.Join(dir, "secret")
	if err := os.WriteFile(file, []byte("database_url: file\nauto_migrate: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_DATABASE_URL", "env")
	t.Setenv("HARNESS_DATABASE_URL_FILE", secret)
	c, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "secret" || c.MigrateOnStart("api") {
		t.Fatal("wrong config precedence")
	}
}
