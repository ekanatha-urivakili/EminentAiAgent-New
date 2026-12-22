package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoad_SetupTokenFailsClosed(t *testing.T) {
	t.Setenv("SETUP_TOKEN", "")
	t.Setenv("SETUP_TOKEN_FILE", "")
	if got := Load().SetupToken; got != "" {
		t.Fatalf("no token configured, got %q", got)
	}

	// A configured but missing or blank file must lock setup, not open it to everyone.
	blank := filepath.Join(t.TempDir(), "blank")
	if err := os.WriteFile(blank, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(t.TempDir(), "missing"), blank} {
		t.Setenv("SETUP_TOKEN_FILE", path)
		first, second := Load().SetupToken, Load().SetupToken
		if first == "" || first == second {
			t.Errorf("%s: setup is not locked with an unguessable token", path)
		}
	}

	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SETUP_TOKEN_FILE", file)
	if got := Load().SetupToken; got != "s3cret" {
		t.Errorf("got %q", got)
	}
}

func TestLoad_OriginsOnlyCoverThePublicPort(t *testing.T) {
	t.Setenv("PUBLIC_URL", "http://127.0.0.1:5999/")
	got := Load().AllowedOrigins
	if !slices.Contains(got, "http://127.0.0.1:5999") || !slices.Contains(got, "http://localhost:5999") {
		t.Errorf("public origin missing: %v", got)
	}
	if slices.Contains(got, "http://localhost:8080") {
		t.Errorf("unrelated local port is trusted: %v", got)
	}
}

func TestLoad_PostgresPasswordIsEscaped(t *testing.T) {
	t.Setenv("POSTGRES_DSN", "")
	t.Setenv("POSTGRES_HOST", "db")
	t.Setenv("POSTGRES_PASSWORD_FILE", "")
	t.Setenv("POSTGRES_PASSWORD", "p@ss/w:rd?")
	want := "postgres://eai_app:p%40ss%2Fw%3Ard%3F@db:5432/eminentai?sslmode=disable"
	if got := Load().PostgresDSN; got != want {
		t.Errorf("got %q", got)
	}
}
