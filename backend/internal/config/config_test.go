package config

import (
	"os"
	"strings"
	"testing"
)

const testJWTSecret = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" // 40 bytes

func TestLoad_DefaultsUseLoopback(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_REDIS_URL", "")
	t.Setenv("PODLAB_REDIS_URL_FILE", "")
	t.Setenv("PODLAB_TRUST_RENDER_INGRESS", "")
	t.Setenv("PODLAB_TRUST_VERCEL_INGRESS", "")
	t.Setenv("PORT", "")
	t.Setenv("PODLAB_COOKIE_SECURE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}

	if cfg.API.Host != "127.0.0.1" {
		t.Errorf("API.Host = %q, want 127.0.0.1", cfg.API.Host)
	}
	if cfg.API.Port != 8080 {
		t.Errorf("API.Port = %d, want 8080", cfg.API.Port)
	}
	if cfg.Auth.CookieSecure {
		t.Error("CookieSecure = true, want false for local HTTP defaults")
	}
	if got := cfg.BindAddr(); got != "127.0.0.1:8080" {
		t.Errorf("BindAddr() = %q, want 127.0.0.1:8080", got)
	}
	if cfg.Database.Host != "127.0.0.1" {
		t.Errorf("Database.Host = %q, want 127.0.0.1", cfg.Database.Host)
	}
	if cfg.Redis.URL != "redis://127.0.0.1:8000/0" {
		t.Errorf("Redis.URL = %q, want local Redis default", cfg.Redis.URL)
	}
	if !strings.HasPrefix(cfg.DatabaseURL(), "postgres://podlab:test-password@127.0.0.1:5432/podlab?sslmode=disable") {
		t.Errorf("DatabaseURL() = %q", cfg.DatabaseURL())
	}
}

func TestLoad_AcceptsHostedRedisOnlyWithTLSAndPassword(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_REDIS_URL", "rediss://default:redis-test-password@redis.example.com:6379/0")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed for hosted Redis URL: %v", err)
	}
	if cfg.Redis.URL == "" {
		t.Fatal("Redis.URL is empty")
	}
}

func TestLoad_RejectsRemoteRedisWithoutTLS(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_REDIS_URL", "redis://default:redis-test-password@redis.example.com:6379/0")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("Load() error=%v, want remote Redis TLS validation error", err)
	}
}

func TestLoad_UsesPermissionRestrictedRedisURLFile(t *testing.T) {
	dir := t.TempDir()
	redisURLPath := dir + "/redis-url"
	const redisURL = "redis://default:local-test-password@127.0.0.1:8000/0"
	if err := os.WriteFile(redisURLPath, []byte(redisURL), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_REDIS_URL", "")
	t.Setenv("PODLAB_REDIS_URL_FILE", redisURLPath)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.Redis.URL != redisURL {
		t.Fatal("Redis URL file was not loaded")
	}
}

func TestLoad_RejectsNonLoopbackAPIHost(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "192.168.1.50")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with non-loopback API host, expected error")
	}
}

func TestLoad_RejectsNonLoopbackDBHostWithoutVerifiedTLS(t *testing.T) {
	t.Setenv("PODLAB_DB_HOST", "db.internal.example")
	t.Setenv("PODLAB_DB_SSLMODE", "require")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with a remote DB host without verify-full TLS")
	}
}

func TestLoad_AcceptsHostedConfigurationWithVerifiedTLS(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "0.0.0.0")
	t.Setenv("PODLAB_REDIS_URL", "rediss://default:redis-test-password@redis.example.com:6379/0")
	t.Setenv("PODLAB_API_PORT", "")
	t.Setenv("PORT", "8088")
	t.Setenv("PODLAB_DB_HOST", "db.internal.example")
	t.Setenv("PODLAB_DB_SSLMODE", "verify-full")
	t.Setenv("PODLAB_COOKIE_SECURE", "true")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed for hosted config: %v", err)
	}
	if cfg.API.Host != "0.0.0.0" || cfg.API.Port != 8088 {
		t.Errorf("API bind = %s, want 0.0.0.0:8088", cfg.BindAddr())
	}
	if cfg.Database.SSLMode != "verify-full" {
		t.Errorf("Database.SSLMode = %q, want verify-full", cfg.Database.SSLMode)
	}
	if !cfg.Auth.CookieSecure {
		t.Error("CookieSecure = false, want true")
	}
}

func TestLoad_RejectsHostedAPIWithLocalRedisDefault(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "0.0.0.0")
	t.Setenv("PODLAB_COOKIE_SECURE", "true")
	t.Setenv("PODLAB_REDIS_URL", "")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "remote authenticated TLS endpoint") {
		t.Fatalf("Load() error=%v, want hosted Redis requirement", err)
	}
}

func TestLoad_RejectsHostedBindWithoutSecureCookie(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "0.0.0.0")
	t.Setenv("PODLAB_REDIS_URL", "rediss://default:redis-test-password@redis.example.com:6379/0")
	t.Setenv("PODLAB_COOKIE_SECURE", "false")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PODLAB_COOKIE_SECURE") {
		t.Fatalf("Load() error = %v, want Secure cookie requirement", err)
	}
}

func TestLoad_UsesPlatformPortWhenAPIPortIsUnset(t *testing.T) {
	t.Setenv("PODLAB_API_PORT", "")
	t.Setenv("PORT", "9000")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.API.Port != 9000 {
		t.Errorf("API.Port = %d, want 9000", cfg.API.Port)
	}
}

func TestLoad_RequiresPassword(t *testing.T) {
	os.Unsetenv("PODLAB_DB_PASSWORD")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded without PODLAB_DB_PASSWORD, expected error")
	}
}

func TestLoad_RequiresJWTSecret(t *testing.T) {
	os.Unsetenv("PODLAB_JWT_SECRET")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded without PODLAB_JWT_SECRET, expected error")
	}
}

func TestLoad_RejectsShortJWTSecret(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", "too-short") // 9 bytes, less than 32

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with short JWT secret, expected error")
	}
}

func TestLoad_AcceptsIPv6LoopbackAndLocalhost(t *testing.T) {
	for _, host := range []string{"::1", "localhost"} {
		t.Setenv("PODLAB_API_HOST", host)
		t.Setenv("PODLAB_DB_PASSWORD", "test-password")
		t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
		cfg, err := Load()
		if err != nil {
			t.Errorf("host %q: Load() failed: %v", host, err)
			continue
		}
		if cfg.API.Host != host {
			t.Errorf("host %q: API.Host = %q", host, cfg.API.Host)
		}
	}
}

func TestLoad_PaymentDefaultsUseMockAndDisableCompletion(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_PAYMENT_PROVIDER", "")
	t.Setenv("PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.Payment.Provider != "mock" {
		t.Errorf("Payment.Provider = %q, want mock", cfg.Payment.Provider)
	}
	if cfg.Payment.EnableMockPaymentCompletion {
		t.Error("mock completion must be disabled by default")
	}
}

func TestLoad_RejectsUnsupportedPaymentProvider(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_PAYMENT_PROVIDER", "sumopod")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PODLAB_PAYMENT_PROVIDER") {
		t.Fatalf("Load() error = %v, want unsupported provider error", err)
	}
}

func TestLoad_ExplicitlyEnablesMockCompletion(t *testing.T) {
	t.Setenv("PODLAB_API_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_HOST", "127.0.0.1")
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_PAYMENT_PROVIDER", "mock")
	t.Setenv("PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if !cfg.Payment.EnableMockPaymentCompletion {
		t.Error("mock completion should be enabled when explicitly set to true")
	}
}

func TestLoad_UsesPermissionRestrictedSecretFiles(t *testing.T) {
	dir := t.TempDir()
	dbPasswordPath := dir + "/db-password"
	jwtSecretPath := dir + "/jwt-secret"
	const dbPassword = "runtime-db-test-password"
	const jwtSecret = "runtime-jwt-test-secret-0123456789abcdef"

	if err := os.WriteFile(dbPasswordPath, []byte(dbPassword+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jwtSecretPath, []byte(jwtSecret), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_DB_PASSWORD", "")
	t.Setenv("PODLAB_JWT_SECRET", "")
	t.Setenv("PODLAB_DB_PASSWORD_FILE", dbPasswordPath)
	t.Setenv("PODLAB_JWT_SECRET_FILE", jwtSecretPath)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.Database.Password != dbPassword {
		t.Error("database password file was not loaded correctly")
	}
	if cfg.Auth.JWTSecret != jwtSecret {
		t.Error("JWT secret file was not loaded correctly")
	}
}

func TestLoad_RejectsSecretFileWithGroupOrOtherPermissions(t *testing.T) {
	dir := t.TempDir()
	dbPasswordPath := dir + "/db-password"
	jwtSecretPath := dir + "/jwt-secret"

	if err := os.WriteFile(dbPasswordPath, []byte("do-not-print-this-password"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jwtSecretPath, []byte(testJWTSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dbPasswordPath, 0o640); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_DB_PASSWORD", "")
	t.Setenv("PODLAB_JWT_SECRET", "")
	t.Setenv("PODLAB_DB_PASSWORD_FILE", dbPasswordPath)
	t.Setenv("PODLAB_JWT_SECRET_FILE", jwtSecretPath)

	_, err := Load()
	if err == nil {
		t.Fatal("Load() succeeded with a group-readable secret file")
	}
	if strings.Contains(err.Error(), "do-not-print-this-password") {
		t.Fatal("error exposed secret contents")
	}
}

func TestLoad_RejectsEnvironmentValueAndSecretFileTogether(t *testing.T) {
	dir := t.TempDir()
	jwtSecretPath := dir + "/jwt-secret"
	if err := os.WriteFile(jwtSecretPath, []byte(testJWTSecret), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_DB_PASSWORD_FILE", dir+"/db-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_JWT_SECRET_FILE", jwtSecretPath)

	_, err := Load()
	if err == nil {
		t.Fatal("Load() succeeded with both database password sources set")
	}
}

func TestLoad_RejectsSecretFileSymlinks(t *testing.T) {
	dir := t.TempDir()
	actualPath := dir + "/actual-secret"
	linkPath := dir + "/secret-link"
	if err := os.WriteFile(actualPath, []byte("do-not-load-through-symlink"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actualPath, linkPath); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PODLAB_DB_PASSWORD", "")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_DB_PASSWORD_FILE", linkPath)
	t.Setenv("PODLAB_JWT_SECRET_FILE", "")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() succeeded with a symbolic-link secret file")
	}
	if strings.Contains(err.Error(), "do-not-load-through-symlink") {
		t.Fatal("error exposed secret contents")
	}
}

func TestLoad_ParsesExactAllowedOrigins(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_ALLOWED_ORIGINS", "http://127.0.0.1:5173, https://podlab.example.com,https://podlab.example.com/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if len(cfg.AllowedOrigins) != 2 || cfg.AllowedOrigins[0] != "http://127.0.0.1:5173" || cfg.AllowedOrigins[1] != "https://podlab.example.com" {
		t.Fatalf("AllowedOrigins = %#v, want two normalized exact origins", cfg.AllowedOrigins)
	}
}

func TestLoad_RejectsWildcardAllowedOrigin(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_ALLOWED_ORIGINS", "https://*.example.com")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PODLAB_ALLOWED_ORIGINS") {
		t.Fatalf("Load() error = %v, want exact-origin validation error", err)
	}
}

func TestLoad_ConfiguresVercelIngressTrustOnlyWhenExplicit(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_TRUST_VERCEL_INGRESS", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if !cfg.TrustVercelIngress {
		t.Fatal("TrustVercelIngress = false, want true")
	}
}

func TestLoad_RejectsInvalidVercelIngressTrustValue(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_TRUST_VERCEL_INGRESS", "yes")

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "PODLAB_TRUST_VERCEL_INGRESS") {
		t.Fatalf("Load() error=%v, want PODLAB_TRUST_VERCEL_INGRESS validation error", err)
	}
}

func TestLoad_ConfiguresRenderIngressTrustOnlyWhenExplicit(t *testing.T) {
	t.Setenv("PODLAB_DB_PASSWORD", "test-password")
	t.Setenv("PODLAB_JWT_SECRET", testJWTSecret)
	t.Setenv("PODLAB_TRUST_RENDER_INGRESS", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if !cfg.TrustRenderIngress {
		t.Fatal("TrustRenderIngress = false, want true")
	}
}
