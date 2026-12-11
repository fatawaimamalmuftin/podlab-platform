package postgres

import (
	"strings"
	"testing"
)

func TestOpenRejectsInvalidMaxConnections(t *testing.T) {
	if _, err := Open("postgres://podlab:pass@127.0.0.1:5432/podlab?sslmode=disable", 0); err == nil {
		t.Fatal("Open() succeeded with zero max connections, expected error")
	}
}

func TestOpenDoesNotExposePasswordInParseError(t *testing.T) {
	password := "do-not-log-this-secret"
	dsn := "postgres://podlab:" + password + "@127.0.0.1:not-a-port/podlab?sslmode=disable"
	_, err := Open(dsn, 1)
	if err == nil {
		t.Fatal("Open() succeeded with invalid port")
	}
	if strings.Contains(err.Error(), password) || strings.Contains(err.Error(), dsn) {
		t.Fatalf("Open() leaked connection credentials in error: %q", err)
	}
	if err.Error() != "invalid PostgreSQL connection configuration" {
		t.Fatalf("unexpected sanitized error: %q", err)
	}
}
