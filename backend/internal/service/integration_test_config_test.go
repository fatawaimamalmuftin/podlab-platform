package service

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"podlab/internal/config"
)

// integrationTestDatabaseName rejects every database except the disposable test DB.
func integrationTestDatabaseName(user, name string) (string, error) {
	if user != "podlab_test" {
		return "", fmt.Errorf("integration tests require PODLAB_TEST_DB_USER=podlab_test")
	}
	if name == "" {
		name = "podlab_test"
	}
	if name != "podlab_test" {
		return "", fmt.Errorf("integration tests refuse database %q; use podlab_test", name)
	}
	return name, nil
}

// integrationTestConfig permits .env only for ordinary unit tests. Enabling
// database integration requires an explicit test-only login and database.
// Test credentials may use environment values or permission-restricted files.
// The fixed signing key is test-only and is never used by the application.
func integrationTestConfig(t *testing.T) *config.Config {
	t.Helper()

	dbUser := os.Getenv("PODLAB_TEST_DB_USER")
	if os.Getenv("PODLAB_RUN_DB_INTEGRATION") == "1" && dbUser == "" {
		t.Fatal("database integration requires PODLAB_TEST_DB_USER=podlab_test; refusing .env fallback")
	}
	if dbUser != "" {
		dbName, err := integrationTestDatabaseName(dbUser, os.Getenv("PODLAB_TEST_DB_NAME"))
		if err != nil {
			t.Fatal(err)
		}
		dbPassword, err := config.ReadSecret("PODLAB_TEST_DB_PASSWORD", "PODLAB_TEST_DB_PASSWORD_FILE")
		if err != nil {
			t.Fatalf("load test database password: %v", err)
		}
		dbHost := os.Getenv("PODLAB_TEST_DB_HOST")
		if dbHost == "" {
			dbHost = "127.0.0.1"
		}
		if dbHost != "127.0.0.1" && dbHost != "localhost" && !strings.HasPrefix(dbHost, "/") {
			t.Fatal("PODLAB_TEST_DB_HOST must be loopback or a local Unix socket path")
		}
		return &config.Config{
			Database: config.DatabaseConfig{
				Host:         dbHost,
				Port:         5432,
				User:         dbUser,
				Password:     dbPassword,
				Name:         dbName,
				SSLMode:      "disable",
				MaxOpenConns: 5,
			},
			Auth: config.AuthConfig{
				JWTSecret:       "podlab-integration-test-only-signing-key-32-bytes",
				JWTIssuer:       "podlab-integration-test",
				JWTAudience:     "podlab-integration-test-api",
				AccessTokenTTL:  15 * time.Minute,
				RefreshTokenTTL: 168 * time.Hour,
			},
		}
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	return cfg
}

func TestIntegrationTestConfigUsesDedicatedDatabaseName(t *testing.T) {
	t.Setenv("PODLAB_TEST_DB_USER", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_NAME", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_PASSWORD", "")
	t.Setenv("PODLAB_TEST_DB_PASSWORD_FILE", "")
	t.Setenv("PODLAB_TEST_DB_HOST", "")

	cfg := integrationTestConfig(t)
	if cfg.Database.User != "podlab_test" {
		t.Fatalf("database user = %q, want podlab_test", cfg.Database.User)
	}
	if cfg.Database.Name != "podlab_test" {
		t.Fatalf("database name = %q, want podlab_test", cfg.Database.Name)
	}
}

func TestIntegrationTestConfigAllowsLocalUnixSocket(t *testing.T) {
	t.Setenv("PODLAB_TEST_DB_USER", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_NAME", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_PASSWORD", "")
	t.Setenv("PODLAB_TEST_DB_PASSWORD_FILE", "")
	t.Setenv("PODLAB_TEST_DB_HOST", "/var/run/postgresql")

	cfg := integrationTestConfig(t)
	if cfg.Database.Host != "/var/run/postgresql" {
		t.Fatalf("database host = %q, want local Unix socket", cfg.Database.Host)
	}
	if !strings.Contains(cfg.DatabaseURL(), "host=%2Fvar%2Frun%2Fpostgresql") {
		t.Fatalf("DatabaseURL() does not encode the Unix socket path: %s", cfg.DatabaseURL())
	}
}

func TestIntegrationTestConfigDefaultsDatabaseName(t *testing.T) {
	t.Setenv("PODLAB_TEST_DB_USER", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_NAME", "")
	t.Setenv("PODLAB_TEST_DB_PASSWORD", "")
	t.Setenv("PODLAB_TEST_DB_PASSWORD_FILE", "")
	t.Setenv("PODLAB_TEST_DB_HOST", "")

	cfg := integrationTestConfig(t)
	if cfg.Database.Name != "podlab_test" {
		t.Fatalf("database name = %q, want podlab_test", cfg.Database.Name)
	}
}

func TestIntegrationTestConfigLoadsTestDatabasePasswordFile(t *testing.T) {
	dir := t.TempDir()
	passwordPath := dir + "/test-db-password"
	const password = "podlab-test-only-password"
	if err := os.WriteFile(passwordPath, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_TEST_DB_USER", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_NAME", "podlab_test")
	t.Setenv("PODLAB_TEST_DB_PASSWORD", "")
	t.Setenv("PODLAB_TEST_DB_PASSWORD_FILE", passwordPath)

	cfg := integrationTestConfig(t)
	if cfg.Database.Password != password {
		t.Fatal("test database password file was not loaded")
	}
}

func TestIntegrationTestDatabaseNameRejectsProductionTargets(t *testing.T) {
	tests := []struct {
		name     string
		user     string
		database string
	}{
		{name: "production login", user: "podlab", database: "podlab_test"},
		{name: "production database", user: "podlab_test", database: "podlab"},
		{name: "other database", user: "podlab_test", database: "postgres"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := integrationTestDatabaseName(tc.user, tc.database); err == nil {
				t.Fatalf("integration test target %q/%q was accepted", tc.user, tc.database)
			}
		})
	}
}
