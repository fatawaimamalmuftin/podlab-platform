package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"podlab/internal/auth"
	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
)

func TestAuthServiceDatabaseFlow(t *testing.T) {
	if os.Getenv("PODLAB_RUN_DB_INTEGRATION") != "1" {
		t.Skip("set PODLAB_RUN_DB_INTEGRATION=1 to run the local PostgreSQL integration test")
	}

	cfg := integrationTestConfig(t)

	db, err := postgres.Open(cfg.DatabaseURL(), cfg.Database.MaxOpenConns)
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	suffix, err := auth.RandomHex(8)
	if err != nil {
		t.Fatalf("generate test suffix: %v", err)
	}
	email := fmt.Sprintf("podlab-auth-%s@example.invalid", suffix)

	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := db.Exec(cleanupCtx, "DELETE FROM users WHERE email = $1", email); err != nil {
			t.Errorf("cleanup test user: %v", err)
		}
	}()

	svc := NewAuthService(
		db,
		cfg.Auth.JWTSecret,
		cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience,
		cfg.Auth.AccessTokenTTL,
		cfg.Auth.RefreshTokenTTL,
	)

	const password = "integration-test-password"
	created, err := svc.Register(ctx, email, "PodLab Integration", password)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if created.Email != email || created.Role != "user" || created.ID == "" {
		t.Fatalf("unexpected registered user: %+v", created)
	}

	if _, err := svc.Register(ctx, email, "Duplicate", password); !errors.Is(err, repository.ErrDuplicateEmail) {
		t.Fatalf("duplicate registration error = %v, want duplicate email", err)
	}

	loggedIn, accessToken, refreshToken, err := svc.Login(ctx, email, password)
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if loggedIn.ID != created.ID || accessToken == "" || refreshToken == "" {
		t.Fatal("login did not return the expected user and tokens")
	}

	if _, _, _, err := svc.Login(ctx, email, "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong-password login error = %v, want invalid credentials", err)
	}
	if _, _, _, err := svc.Login(ctx, "missing-"+suffix+"@example.invalid", password); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown-email login error = %v, want invalid credentials", err)
	}

	claims, err := auth.ValidateAccessToken(accessToken, cfg.Auth.JWTIssuer, cfg.Auth.JWTAudience, []byte(cfg.Auth.JWTSecret))
	if err != nil {
		t.Fatalf("validate login access token: %v", err)
	}
	if claims.Subject != created.ID {
		t.Fatalf("access token subject = %q, want %q", claims.Subject, created.ID)
	}

	profile, err := svc.Me(ctx, created.ID)
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if profile.Email != email || profile.ID != created.ID {
		t.Fatalf("unexpected profile: %+v", profile)
	}

	rotatedAccessToken, rotatedRefreshToken, err := svc.Refresh(ctx, refreshToken)
	if err != nil {
		t.Fatalf("rotate refresh token: %v", err)
	}
	if _, err := auth.ValidateAccessToken(rotatedAccessToken, cfg.Auth.JWTIssuer, cfg.Auth.JWTAudience, []byte(cfg.Auth.JWTSecret)); err != nil {
		t.Fatalf("validate rotated access token: %v", err)
	}
	if rotatedRefreshToken == "" || rotatedRefreshToken == refreshToken {
		t.Fatal("refresh did not issue a new token")
	}

	if _, _, err := svc.Refresh(ctx, refreshToken); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("reused refresh token error = %v, want invalid credentials", err)
	}
	if _, _, err := svc.Refresh(ctx, rotatedRefreshToken); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("token from compromised family error = %v, want invalid credentials", err)
	}

	_, _, logoutRefreshToken, err := svc.Login(ctx, email, password)
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if err := svc.Logout(ctx, logoutRefreshToken); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if _, _, err := svc.Refresh(ctx, logoutRefreshToken); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("refresh after logout error = %v, want invalid credentials", err)
	}
}
