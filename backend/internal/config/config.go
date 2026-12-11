package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DatabaseURL   string `yaml:"database_url"`
	APIAddress    string `yaml:"api_address"`
	WorkerAddress string `yaml:"worker_address"`
	Environment   string `yaml:"environment"`
	AutoMigrate   *bool  `yaml:"auto_migrate"`
}

// Load applies defaults, YAML, then environment. A _FILE value overrides its direct counterpart.
func Load(path string) (Config, error) {
	c := Config{APIAddress: ":8080", WorkerAddress: ":8081", Environment: "production"}
	if path == "" {
		path = os.Getenv("HARNESS_CONFIG")
	}
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return c, fmt.Errorf("read config: %w", err)
		}
		if err = yaml.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("parse config: %w", err)
		}
	}
	for _, item := range []struct {
		name string
		dst  *string
	}{{"DATABASE_URL", &c.DatabaseURL}, {"API_ADDRESS", &c.APIAddress}, {"WORKER_ADDRESS", &c.WorkerAddress}, {"ENVIRONMENT", &c.Environment}} {
		key := "HARNESS_" + item.name
		if v, ok := os.LookupEnv(key); ok {
			*item.dst = v
		}
		if p, ok := os.LookupEnv(key + "_FILE"); ok {
			b, err := os.ReadFile(p)
			if err != nil {
				return c, fmt.Errorf("read %s_FILE: %w", key, err)
			}
			*item.dst = strings.TrimRight(string(b), "\r\n")
		}
	}
	if s, ok := os.LookupEnv("HARNESS_AUTO_MIGRATE"); ok {
		v, err := strconv.ParseBool(s)
		if err != nil {
			return c, fmt.Errorf("HARNESS_AUTO_MIGRATE must be boolean")
		}
		c.AutoMigrate = &v
	}
	if c.DatabaseURL == "" {
		return c, fmt.Errorf("HARNESS_DATABASE_URL is required")
	}
	for _, a := range []string{c.APIAddress, c.WorkerAddress} {
		if _, _, err := net.SplitHostPort(a); err != nil {
			return c, fmt.Errorf("invalid listen address %q: %w", a, err)
		}
	}
	if c.Environment != "development" && c.Environment != "production" {
		return c, fmt.Errorf("HARNESS_ENVIRONMENT must be development or production")
	}
	return c, nil
}
func (c Config) MigrateOnStart(mode string) bool {
	if c.AutoMigrate != nil {
		return *c.AutoMigrate
	}
	return mode == "api"
}

// String reads a module-owned HARNESS_ setting; its _FILE variant takes precedence.
// A missing setting returns an empty value and no error. Modules own validation.
func String(name string) (string, error) {
	key := "HARNESS_" + name
	if path, ok := os.LookupEnv(key + "_FILE"); ok {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read %s_FILE: %w", key, err)
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
	return os.Getenv(key), nil
}
