package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	API                APIConfig
	Database           DatabaseConfig
	Redis              RedisConfig
	Auth               AuthConfig
	Payment            PaymentConfig
	AllowedOrigins     []string
	TrustRenderIngress bool
	TrustVercelIngress bool
}

type APIConfig struct {
	Host string
	Port int
}

type AuthConfig struct {
	JWTSecret       string
	JWTIssuer       string
	JWTAudience     string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	CookieSecure    bool
}

type DatabaseConfig struct {
	Host         string
	Port         int
	User         string
	Password     string
	Name         string
	SSLMode      string
	MaxOpenConns int
}

type RedisConfig struct {
	URL string
}

type PaymentConfig struct {
	Provider                    string
	EnableMockPaymentCompletion bool
}

func Load() (*Config, error) {
	apiHost := env("PODLAB_API_HOST", "127.0.0.1")
	if !isAllowedAPIHost(apiHost) {
		return nil, fmt.Errorf("PODLAB_API_HOST must be loopback or the explicit wildcard bind 0.0.0.0/::, got %q", apiHost)
	}

	apiPort, err := parsePort(env("PODLAB_API_PORT", env("PORT", "8080")))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_API_PORT: %w", err)
	}

	dbHost := env("PODLAB_DB_HOST", "127.0.0.1")
	dbSSLMode := env("PODLAB_DB_SSLMODE", "disable")
	if !isLoopback(dbHost) && dbSSLMode != "verify-full" {
		return nil, fmt.Errorf("PODLAB_DB_SSLMODE must be verify-full when PODLAB_DB_HOST is not loopback")
	}

	dbPort, err := parsePort(env("PODLAB_DB_PORT", "5432"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_DB_PORT: %w", err)
	}

	dbUser := env("PODLAB_DB_USER", "podlab")
	dbPassword, err := ReadSecret("PODLAB_DB_PASSWORD", "PODLAB_DB_PASSWORD_FILE")
	if err != nil {
		return nil, err
	}
	if dbPassword == "" {
		return nil, fmt.Errorf("PODLAB_DB_PASSWORD or PODLAB_DB_PASSWORD_FILE is required")
	}
	dbName := env("PODLAB_DB_NAME", "podlab")
	dbMaxOpenConns := 10
	if v := env("PODLAB_DB_MAX_OPEN_CONNS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("PODLAB_DB_MAX_OPEN_CONNS must be a positive integer, got %q", v)
		}
		dbMaxOpenConns = n
	}

	redisURL, err := ReadSecret("PODLAB_REDIS_URL", "PODLAB_REDIS_URL_FILE")
	if err != nil {
		return nil, err
	}
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:8000/0"
	}
	if err := validateRedisURL(redisURL); err != nil {
		return nil, fmt.Errorf("PODLAB_REDIS_URL: %w", err)
	}
	if !isLoopback(apiHost) {
		parsedRedisURL, _ := url.Parse(redisURL)
		if isLoopback(parsedRedisURL.Hostname()) {
			return nil, fmt.Errorf("PODLAB_REDIS_URL must use a remote authenticated TLS endpoint when the API is not loopback-bound")
		}
	}

	jwtSecret, err := ReadSecret("PODLAB_JWT_SECRET", "PODLAB_JWT_SECRET_FILE")
	if err != nil {
		return nil, err
	}
	if jwtSecret == "" {
		return nil, fmt.Errorf("PODLAB_JWT_SECRET or PODLAB_JWT_SECRET_FILE is required")
	}
	if len(jwtSecret) < 32 {
		return nil, fmt.Errorf("PODLAB_JWT_SECRET must be at least 32 bytes")
	}
	jwtIssuer := env("PODLAB_JWT_ISSUER", "podlab")
	jwtAudience := env("PODLAB_JWT_AUDIENCE", "podlab-api")
	accessTokenTTL, err := parseDuration(env("PODLAB_ACCESS_TOKEN_TTL", "15m"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_ACCESS_TOKEN_TTL: %w", err)
	}
	refreshTokenTTL, err := parseDuration(env("PODLAB_REFRESH_TOKEN_TTL", "168h"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_REFRESH_TOKEN_TTL: %w", err)
	}
	cookieSecure, err := strconv.ParseBool(env("PODLAB_COOKIE_SECURE", "false"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_COOKIE_SECURE must be true or false")
	}
	if !isLoopback(apiHost) && !cookieSecure {
		return nil, fmt.Errorf("PODLAB_COOKIE_SECURE must be true when PODLAB_API_HOST is not loopback")
	}

	paymentProvider := env("PODLAB_PAYMENT_PROVIDER", "mock")
	if paymentProvider != "mock" {
		return nil, fmt.Errorf("PODLAB_PAYMENT_PROVIDER must be 'mock' in this phase, got %q", paymentProvider)
	}
	enableMockPaymentCompletion := env("PODLAB_ENABLE_MOCK_PAYMENT_COMPLETION", "false") == "true"
	allowedOrigins, err := parseAllowedOrigins(env("PODLAB_ALLOWED_ORIGINS", "http://127.0.0.1:5173"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_ALLOWED_ORIGINS: %w", err)
	}
	trustRenderIngress, err := strconv.ParseBool(env("PODLAB_TRUST_RENDER_INGRESS", "false"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_TRUST_RENDER_INGRESS must be true or false")
	}
	trustVercelIngress, err := strconv.ParseBool(env("PODLAB_TRUST_VERCEL_INGRESS", "false"))
	if err != nil {
		return nil, fmt.Errorf("PODLAB_TRUST_VERCEL_INGRESS must be true or false")
	}

	return &Config{
		API: APIConfig{
			Host: apiHost,
			Port: apiPort,
		},
		Database: DatabaseConfig{
			Host:         dbHost,
			Port:         dbPort,
			User:         dbUser,
			Password:     dbPassword,
			Name:         dbName,
			SSLMode:      dbSSLMode,
			MaxOpenConns: dbMaxOpenConns,
		},
		Redis: RedisConfig{
			URL: redisURL,
		},
		Auth: AuthConfig{
			JWTSecret:       jwtSecret,
			JWTIssuer:       jwtIssuer,
			JWTAudience:     jwtAudience,
			AccessTokenTTL:  accessTokenTTL,
			RefreshTokenTTL: refreshTokenTTL,
			CookieSecure:    cookieSecure,
		},
		Payment: PaymentConfig{
			Provider:                    paymentProvider,
			EnableMockPaymentCompletion: enableMockPaymentCompletion,
		},
		AllowedOrigins:     allowedOrigins,
		TrustRenderIngress: trustRenderIngress,
		TrustVercelIngress: trustVercelIngress,
	}, nil
}

func (c *Config) BindAddr() string {
	return net.JoinHostPort(c.API.Host, strconv.Itoa(c.API.Port))
}

func (c *Config) DatabaseURL() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.Database.User, c.Database.Password),
		Path:   c.Database.Name,
	}
	q := u.Query()
	if strings.HasPrefix(c.Database.Host, "/") {
		// A Unix socket path is useful for isolated local integration tests.
		q.Set("host", c.Database.Host)
		q.Set("port", strconv.Itoa(c.Database.Port))
	} else {
		u.Host = net.JoinHostPort(c.Database.Host, strconv.Itoa(c.Database.Port))
	}
	q.Set("sslmode", c.Database.SSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

// ReadSecret reads a secret from either an environment variable or a
// permission-restricted regular file. It never includes secret values or file
// contents in returned errors.
func ReadSecret(valueKey, fileKey string) (string, error) {
	value := os.Getenv(valueKey)
	filePath := os.Getenv(fileKey)
	if value != "" && filePath != "" {
		return "", fmt.Errorf("%s and %s cannot both be set", valueKey, fileKey)
	}
	if filePath == "" {
		return value, nil
	}

	info, err := os.Lstat(filePath)
	if err != nil {
		return "", fmt.Errorf("%s could not be accessed", fileKey)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s must point to a regular file", fileKey)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%s permissions must not allow group or other access", fileKey)
	}

	contents, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("%s could not be read", fileKey)
	}
	secret := strings.TrimSuffix(string(contents), "\n")
	secret = strings.TrimSuffix(secret, "\r")
	if secret == "" {
		return "", fmt.Errorf("%s is empty", fileKey)
	}
	return secret, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("not an integer: %q", s)
	}
	if n < 1 || n > 65535 {
		return 0, fmt.Errorf("out of range: %q", s)
	}
	return n, nil
}

func parseAllowedOrigins(value string) ([]string, error) {
	parts := strings.Split(value, ",")
	origins := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		origin := strings.TrimSpace(part)
		if origin == "" {
			continue
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") || strings.Contains(origin, "*") {
			return nil, fmt.Errorf("each origin must be an exact http(s) origin without a path, credentials, query, fragment, or wildcard")
		}
		normalized := parsed.Scheme + "://" + parsed.Host
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		origins = append(origins, normalized)
	}
	if len(origins) == 0 {
		return nil, fmt.Errorf("at least one exact origin is required")
	}
	return origins, nil
}

func validateRedisURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" {
		return fmt.Errorf("must be a valid Redis URL")
	}
	if parsed.Scheme != "redis" && parsed.Scheme != "rediss" {
		return fmt.Errorf("scheme must be redis or rediss")
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("URL fragments are not supported")
	}
	if !isLoopback(parsed.Hostname()) {
		if parsed.Scheme != "rediss" {
			return fmt.Errorf("TLS (rediss://) is required for non-loopback Redis hosts")
		}
		if parsed.User == nil {
			return fmt.Errorf("authentication is required for non-loopback Redis hosts")
		}
		password, hasPassword := parsed.User.Password()
		if !hasPassword || password == "" {
			return fmt.Errorf("a password is required for non-loopback Redis hosts")
		}
	}
	return nil
}

func isAllowedAPIHost(s string) bool {
	return isLoopback(s) || s == "0.0.0.0" || s == "::"
}

func isLoopback(s string) bool {
	if strings.EqualFold(s, "localhost") {
		return true
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return false
	}
	return ip.IsLoopback()
}

func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("not a duration: %q", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("must be positive: %q", s)
	}
	return d, nil
}
