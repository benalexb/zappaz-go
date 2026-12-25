package config

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/google/go-cmp/cmp"
)

const goodSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func baseEnv(extra ...string) []string {
	env := []string{
		"DATABASE_URL=postgresql://user:password@database:5432/zappaz",
		"CLIENT_SECRET=" + goodSecret,
	}
	return append(env, extra...)
}

func mustErr(t *testing.T, env []string) string {
	t.Helper()
	_, err := load(env, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	return err.Error()
}

func TestErrorMessages(t *testing.T) {
	cases := []struct {
		name string
		env  []string
		want string
	}{
		{"port empty", baseEnv("PORT="), `Invalid environment configuration: PORT: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"port zero", baseEnv("PORT=0"), `Invalid environment configuration: PORT: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"port fraction", baseEnv("PORT=1.5"), `Invalid environment configuration: PORT: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"port high", baseEnv("PORT=65536"), `Invalid environment configuration: PORT: Too big: expected number to be <=65535`},
		{"app env", baseEnv("APP_ENV=staging"), `Invalid environment configuration: APP_ENV: Invalid option: expected one of "development"|"test"|"production"`},
		{"app env empty", baseEnv("APP_ENV="), `Invalid environment configuration: APP_ENV: Invalid option: expected one of "development"|"test"|"production"`},
		{"database empty", baseEnv("DATABASE_URL="), `Invalid environment configuration: DATABASE_URL: Invalid URL; DATABASE_URL: Must be a PostgreSQL URL`},
		{"database text", baseEnv("DATABASE_URL=not-a-url"), `Invalid environment configuration: DATABASE_URL: Invalid URL; DATABASE_URL: Must be a PostgreSQL URL`},
		{"database mysql", baseEnv("DATABASE_URL=mysql://user:pass@host/db"), `Invalid environment configuration: DATABASE_URL: Must be a PostgreSQL URL`},
		{"database https", baseEnv("DATABASE_URL=https://database.example"), `Invalid environment configuration: DATABASE_URL: Must be a PostgreSQL URL`},
		{"trust proxy", baseEnv("TRUST_PROXY=TRUE"), `Invalid environment configuration: TRUST_PROXY: Invalid option: expected one of "true"|"false"`},
		{"reset flag", baseEnv("ADMIN_RESET_PASSWORD=yes"), `Invalid environment configuration: ADMIN_RESET_PASSWORD: Invalid option: expected one of "true"|"false"`},
		{"admin email", baseEnv("ADMIN_EMAIL=invalid"), `Invalid environment configuration: ADMIN_EMAIL: Invalid email address`},
		{"admin password short", baseEnv("ADMIN_PASSWORD=short"), `Invalid environment configuration: ADMIN_PASSWORD: Too small: expected string to have >=8 characters`},
		{"admin password long", baseEnv("ADMIN_PASSWORD=" + strings.Repeat("x", 129)), `Invalid environment configuration: ADMIN_PASSWORD: Too big: expected string to have <=128 characters`},
		{"storage flag", baseEnv("MEDIA_STORAGE_ENABLED=1"), `Invalid environment configuration: MEDIA_STORAGE_ENABLED: Invalid option: expected one of "true"|"false"`},
		{"storage driver", baseEnv("MEDIA_STORAGE_DRIVER=invalid"), `Invalid environment configuration: MEDIA_STORAGE_DRIVER: Invalid option: expected one of "fs"|"s3"`},
		{"storage path", baseEnv("MEDIA_STORAGE_PATH="), `Invalid environment configuration: MEDIA_STORAGE_PATH: Too small: expected string to have >=1 characters`},
		{"s3 endpoint", baseEnv("S3_ENDPOINT=invalid"), `Invalid environment configuration: S3_ENDPOINT: Invalid URL`},
		{"s3 path style", baseEnv("S3_FORCE_PATH_STYLE=yes"), `Invalid environment configuration: S3_FORCE_PATH_STYLE: Invalid option: expected one of "true"|"false"`},
		{"s3 acl", baseEnv("S3_SUPPORTS_ACL="), `Invalid environment configuration: S3_SUPPORTS_ACL: Invalid option: expected one of "true"|"false"`},
		{"media size text", baseEnv("MEDIA_MAX_FILE_SIZE_MB=1x"), `Invalid environment configuration: MEDIA_MAX_FILE_SIZE_MB: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"media size cap", baseEnv("MEDIA_MAX_FILE_SIZE_MB=1025"), `Invalid environment configuration: MEDIA_MAX_FILE_SIZE_MB: Must be a positive integer of MiB within the supported request buffer size`},
		{"media size overflow", baseEnv("MEDIA_MAX_FILE_SIZE_MB=999999999999999999999999"), `Invalid environment configuration: MEDIA_MAX_FILE_SIZE_MB: Must be a positive integer of MiB within the supported request buffer size`},
		{"session quota empty", baseEnv("SESSION_QUOTA_PER_USER="), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"session quota zero", baseEnv("SESSION_QUOTA_PER_USER=0"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"session quota negative", baseEnv("SESSION_QUOTA_PER_USER=-1"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"session quota fraction", baseEnv("SESSION_QUOTA_PER_USER=1.5"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"session quota text", baseEnv("SESSION_QUOTA_PER_USER=many"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Invalid string: must match pattern /^[1-9]\d*$/`},
		{"session quota unsafe integer", baseEnv("SESSION_QUOTA_PER_USER=9007199254740992"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Must be a positive integer`},
		{"session quota overflow", baseEnv("SESSION_QUOTA_PER_USER=999999999999999999999999"), `Invalid environment configuration: SESSION_QUOTA_PER_USER: Must be a positive integer`},
		{"retention empty", baseEnv("MESSAGE_RETENTION_DAYS="), `Invalid environment configuration: MESSAGE_RETENTION_DAYS: Invalid input`},
		{"retention zero", baseEnv("MESSAGE_RETENTION_DAYS=0"), `Invalid environment configuration: MESSAGE_RETENTION_DAYS: Invalid input`},
		{"retention huge", baseEnv("MESSAGE_RETENTION_DAYS=1000000000000"), `Invalid environment configuration: MESSAGE_RETENTION_DAYS: Must be a positive integer of days within the supported date range or off`},
		{"missing database", []string{"CLIENT_SECRET=" + goodSecret}, `Invalid environment configuration: DATABASE_URL: Invalid input: expected string, received undefined`},
		{"missing secret", []string{"DATABASE_URL=postgres://localhost/db"}, `Invalid environment configuration: CLIENT_SECRET: Invalid input: expected string, received undefined`},
		{"empty secret", baseEnv("CLIENT_SECRET="), `Invalid environment configuration: CLIENT_SECRET: Too small: expected string to have >=1 characters`},
		{"app url empty", baseEnv("APP_URL="), `Invalid environment configuration: APP_URL: APP_URL must be an HTTP origin without path or credentials`},
		{"app url path", baseEnv("APP_URL=https://example.com/path"), `Invalid environment configuration: APP_URL: APP_URL must be an HTTP origin without path or credentials`},
		{"app url user", baseEnv("APP_URL=https://user:password@example.com"), `Invalid environment configuration: APP_URL: APP_URL must be an HTTP origin without path or credentials`},
		{"production url missing", baseEnv("APP_ENV=production", "CLIENT_SECRET="+goodSecret), `Invalid environment configuration: APP_URL: APP_URL is required in production`},
		{"production http", baseEnv("APP_ENV=production", "APP_URL=http://example.com"), `Invalid environment configuration: APP_URL: APP_URL must use HTTPS in production`},
		{"production short secret", baseEnv("APP_ENV=production", "APP_URL=https://app.example", "CLIENT_SECRET=short"), `Invalid environment configuration: CLIENT_SECRET: Use a random production secret of at least 32 characters, not a placeholder`},
		{"production empty secret", baseEnv("APP_ENV=production", "APP_URL=https://app.example", "CLIENT_SECRET="), `Invalid environment configuration: CLIENT_SECRET: Too small: expected string to have >=1 characters; CLIENT_SECRET: Use a random production secret of at least 32 characters, not a placeholder`},
		{"production repeated secret", baseEnv("APP_ENV=production", "APP_URL=https://app.example", "CLIENT_SECRET="+strings.Repeat("a", 64)), `Invalid environment configuration: CLIENT_SECRET: Use a random production secret of at least 32 characters, not a placeholder`},
		{"production placeholder", baseEnv("APP_ENV=production", "APP_URL=https://app.example", "CLIENT_SECRET=change-me-0123456789abcdef0123456789abcdef"), `Invalid environment configuration: CLIENT_SECRET: Use a random production secret of at least 32 characters, not a placeholder`},
		{"reset requires both", baseEnv("ADMIN_RESET_PASSWORD=true"), `Invalid environment configuration: ADMIN_EMAIL: Required for administrator password reset; ADMIN_PASSWORD: Required for administrator password reset`},
		{"reset email only", baseEnv("ADMIN_RESET_PASSWORD=true", "ADMIN_EMAIL=admin@example.com"), `Invalid environment configuration: ADMIN_PASSWORD: Required for administrator password reset`},
		{"s3 required", baseEnv("MEDIA_STORAGE_ENABLED=true", "MEDIA_STORAGE_DRIVER=s3"), `Invalid environment configuration: S3_BUCKET: Required when S3 persistence is enabled; S3_REGION: Required when S3 persistence is enabled; S3_ACCESS_KEY_ID: Required when S3 persistence is enabled; S3_SECRET_ACCESS_KEY: Required when S3 persistence is enabled`},
		{"s3 empty bucket", baseEnv("MEDIA_STORAGE_ENABLED=true", "MEDIA_STORAGE_DRIVER=s3", "S3_BUCKET=", "S3_REGION=region", "S3_ACCESS_KEY_ID=access", "S3_SECRET_ACCESS_KEY=secret"), `Invalid environment configuration: S3_BUCKET: Required when S3 persistence is enabled`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mustErr(t, tc.env); got != tc.want {
				t.Fatalf("\ngot  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestSecretsStayOutOfTheError(t *testing.T) {
	secrets := []string{
		"",
		"short",
		strings.Repeat("a", 64),
		"change-me-0123456789abcdef0123456789abcdef",
		"not-a-url-super-secret-pass",
	}
	for _, secret := range secrets {
		env := baseEnv("APP_ENV=production", "APP_URL=https://app.example", "CLIENT_SECRET="+secret, "DATABASE_URL=not-a-url-super-secret-pass")
		got := mustErr(t, env)
		if secret != "" && strings.Contains(got, secret) {
			t.Fatalf("error contains secret %q: %s", secret, got)
		}
		if strings.Contains(got, "super-secret-pass") {
			t.Fatalf("error contains database value: %s", got)
		}
		if !strings.Contains(got, "CLIENT_SECRET") || !strings.Contains(got, "DATABASE_URL") {
			t.Fatalf("missing key name: %s", got)
		}
	}
}

func TestParsesTypedSettings(t *testing.T) {
	cfg, err := load(baseEnv(
		"APP_ENV=production",
		"APP_URL=https://app.example/",
		"PORT=8080",
		"TRUST_PROXY=true",
		"SESSION_QUOTA_PER_USER=500",
		"MESSAGE_RETENTION_DAYS=off",
		"WEBHOOK_LOG_RETENTION_DAYS=7",
		"ADMIN_EMAIL=ADMIN@example.com",
		"ADMIN_PASSWORD=fixture-password",
		"ADMIN_RESET_PASSWORD=true",
		"MEDIA_STORAGE_ENABLED=true",
		"MEDIA_STORAGE_DRIVER=s3",
		"S3_BUCKET=private",
		"S3_REGION=auto",
		"S3_ENDPOINT=https://storage.example",
		"S3_ACCESS_KEY_ID=access",
		"S3_SECRET_ACCESS_KEY=secret",
		"S3_FORCE_PATH_STYLE=true",
		"S3_SUPPORTS_ACL=false",
	), nil)
	if err != nil {
		t.Fatal(err)
	}
	bytes, b64, multipart, request := mediaBudgets(25)
	want := &Config{
		DatabaseURL:             "postgresql://user:password@database:5432/zappaz",
		AppEnv:                  "production",
		IsProduction:            true,
		ClientSecret:            goodSecret,
		AppURL:                  "https://app.example",
		AllowedOrigins:          []string{"https://app.example"},
		Port:                    8080,
		TrustProxy:              true,
		MediaMaxFileSizeMB:      25,
		MediaMaxFileSizeBytes:   bytes,
		MediaMaxBase64Chars:     b64,
		MediaMultipartBodyBytes: multipart,
		MediaRequestBodyBytes:   request,
		SessionQuotaPerUser:     500,
		MessageRetentionDays:    nil,
		WebhookLogRetentionDays: intPtr(7),
		LogLevel:                slog.LevelInfo,
		AdminEmail:              "admin@example.com",
		AdminPassword:           "fixture-password",
		AdminResetPassword:      true,
		MediaStorage: MediaStorage{
			Enabled: true, Driver: "s3", Path: "./storage/media",
			Bucket: "private", Region: "auto", Endpoint: "https://storage.example",
			AccessKeyID: "access", SecretAccessKey: "secret", ForcePathStyle: true, SupportsACL: false,
		},
	}
	if diff := cmp.Diff(want, cfg); diff != "" {
		t.Fatal(diff)
	}
}

func TestDefaultsAndOrigins(t *testing.T) {
	cfg, err := load(baseEnv(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppEnv != "development" || cfg.IsProduction || cfg.Port != 3001 || cfg.TrustProxy {
		t.Fatalf("%+v", cfg)
	}
	if cfg.AppURL != "http://localhost:5173" || cfg.LogLevel != slog.LevelDebug {
		t.Fatalf("url %s level %s", cfg.AppURL, cfg.LogLevel)
	}
	if cfg.SessionQuotaPerUser != 20 {
		t.Fatalf("session quota %d", cfg.SessionQuotaPerUser)
	}
	if cfg.MessageRetentionDays == nil || *cfg.MessageRetentionDays != 90 {
		t.Fatalf("message retention %#v", cfg.MessageRetentionDays)
	}
	if cfg.WebhookLogRetentionDays == nil || *cfg.WebhookLogRetentionDays != 1 {
		t.Fatalf("webhook retention %#v", cfg.WebhookLogRetentionDays)
	}
	if diff := cmp.Diff([]string{
		"http://localhost:5173",
		"http://localhost:3001",
		"http://127.0.0.1:3001",
		"http://127.0.0.1:5173",
	}, cfg.AllowedOrigins); diff != "" {
		t.Fatal(diff)
	}
	if cfg.AdminEmail != "" || cfg.AdminPassword != "" || cfg.AdminResetPassword {
		t.Fatalf("admin %+v", cfg)
	}
	if cfg.MediaStorage.Enabled || cfg.MediaStorage.Driver != "fs" || cfg.MediaStorage.Path != "./storage/media" {
		t.Fatalf("storage %+v", cfg.MediaStorage)
	}

	local, err := load(baseEnv("APP_URL=http://localhost:3001/"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if local.AppURL != "http://localhost:3001" || len(local.AllowedOrigins) != 4 {
		t.Fatalf("%s %#v", local.AppURL, local.AllowedOrigins)
	}
	cased, err := load(baseEnv("APP_URL=https://App.Example:8443/"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cased.AppURL != "https://app.example:8443" {
		t.Fatal(cased.AppURL)
	}
	defPort, err := load(baseEnv("APP_URL=https://example.com:443"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if defPort.AppURL != "https://example.com" {
		t.Fatal(defPort.AppURL)
	}
	ipv6, err := load(baseEnv("APP_URL=http://[::1]:8080"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ipv6.AppURL != "http://[::1]:8080" {
		t.Fatal(ipv6.AppURL)
	}
	upper, err := load(baseEnv("APP_URL=HTTPS://Example.COM"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if upper.AppURL != "https://example.com" {
		t.Fatal(upper.AppURL)
	}
}

func TestMediaBudgets(t *testing.T) {
	for _, mb := range []int{1, 50, 1024} {
		cfg, err := load(baseEnv("MEDIA_MAX_FILE_SIZE_MB="+strconv.Itoa(mb)), nil)
		if err != nil {
			t.Fatal(mb, err)
		}
		bytes, b64, multipart, request := mediaBudgets(mb)
		if cfg.MediaMaxFileSizeMB != mb || cfg.MediaMaxFileSizeBytes != bytes || cfg.MediaMaxBase64Chars != b64 || cfg.MediaMultipartBodyBytes != multipart || cfg.MediaRequestBodyBytes != request {
			t.Fatalf("%d: %+v", mb, cfg)
		}
	}
}

func TestSessionQuotaUpperBound(t *testing.T) {
	cfg, err := load(baseEnv("SESSION_QUOTA_PER_USER=9007199254740991"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionQuotaPerUser != 9007199254740991 {
		t.Fatalf("session quota %d", cfg.SessionQuotaPerUser)
	}
}

func TestRetentionBoundaryMatchesJavaScriptDate(t *testing.T) {
	clock.Set(t, func() time.Time { return time.UnixMilli(1_764_633_600_000).UTC() })
	ok, err := load(baseEnv("MESSAGE_RETENTION_DAYS=100020424"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ok.MessageRetentionDays == nil || *ok.MessageRetentionDays != 100020424 {
		t.Fatalf("%#v", ok.MessageRetentionDays)
	}
	got := mustErr(t, baseEnv("MESSAGE_RETENTION_DAYS=100020425"))
	want := `Invalid environment configuration: MESSAGE_RETENTION_DAYS: Must be a positive integer of days within the supported date range or off`
	if got != want {
		t.Fatal(got)
	}
}

func TestEmptyS3CredentialsAreOptional(t *testing.T) {
	cfg, err := load(baseEnv("S3_BUCKET=", "S3_REGION=", "S3_ENDPOINT=", "S3_ACCESS_KEY_ID=", "S3_SECRET_ACCESS_KEY="), nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MediaStorage.Enabled || cfg.MediaStorage.Bucket != "" || cfg.MediaStorage.Endpoint != "" {
		t.Fatalf("%+v", cfg.MediaStorage)
	}
}

func TestPostgresURLShapes(t *testing.T) {
	for _, raw := range []string{"postgres://localhost/db", "postgresql://localhost", "postgres://", "postgresql://user:pass@host:5432/db?sslmode=disable"} {
		cfg, err := load(baseEnv("DATABASE_URL="+raw), nil)
		if err != nil {
			t.Fatal(raw, err)
		}
		if cfg.DatabaseURL != raw {
			t.Fatalf("stored %s", cfg.DatabaseURL)
		}
	}
}

func TestDotEnv(t *testing.T) {
	parsed, err := parseDotEnv("# comment\n\nPORT=4000\nSECRET=\"a b\"\nQUOTED='# not comment'\nEMPTY=\nexport CLIENT_SECRET=abc\n  # trailing\nNOEQUALS\n")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{
		"PORT": "4000", "SECRET": "a b", "QUOTED": "# not comment", "EMPTY": "", "CLIENT_SECRET": "abc",
	}, parsed); diff != "" {
		t.Fatal(diff)
	}

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(".env", []byte("PORT=3999\nDATABASE_URL=postgres://from-file/db\nCLIENT_SECRET=file-secret-value\nMARKER=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := readDotEnvFile()
	if err != nil {
		t.Fatal(err)
	}
	if file["PORT"] != "3999" || file["MARKER"] != "from-file" {
		t.Fatalf("%v", file)
	}

	called := false
	if _, err := load(baseEnv("APP_ENV=production", "APP_URL=https://app.example"), func() (map[string]string, error) {
		called = true
		return map[string]string{"PORT": "1"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("dotenv was read in production")
	}
	if _, err := load(baseEnv("APP_ENV=test"), func() (map[string]string, error) {
		t.Fatal("dotenv was read when APP_ENV=test")
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}

	cfg, err := load([]string{"APP_ENV=development", "CLIENT_SECRET=" + goodSecret}, func() (map[string]string, error) {
		return map[string]string{"DATABASE_URL": "postgres://from-file/db", "PORT": "3999", "CLIENT_SECRET": "ignored"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != "postgres://from-file/db" || cfg.Port != 3999 || cfg.ClientSecret != goodSecret {
		t.Fatalf("file/env merge: %+v", cfg)
	}
}
