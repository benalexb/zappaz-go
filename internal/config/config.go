// Package config loads process configuration once at startup.
// Nothing else reads the environment. Error text names the variable and never its value.
package config

import (
	"errors"
	"log/slog"
	"math"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

const (
	msgExpectedString    = "Invalid input: expected string, received undefined"
	msgBool              = `Invalid option: expected one of "true"|"false"`
	msgAppEnv            = `Invalid option: expected one of "development"|"test"|"production"`
	msgPositivePattern   = "Invalid string: must match pattern /^[1-9]\\d*$/"
	msgInvalidURL        = "Invalid URL"
	msgPostgres          = "Must be a PostgreSQL URL"
	msgMediaSize         = "Must be a positive integer of MiB within the supported request buffer size"
	msgRetention         = "Must be a positive integer of days within the supported date range or off"
	msgSessionQuota      = "Must be a positive integer"
	msgRetentionFormat   = "Invalid input"
	msgClientPlaceholder = "Use a random production secret of at least 32 characters, not a placeholder"
	msgAppURLRequired    = "APP_URL is required in production"
	msgAppURLOrigin      = "APP_URL must be an HTTP origin without path or credentials"
	msgAppURLHTTPS       = "APP_URL must use HTTPS in production"
	msgReset             = "Required for administrator password reset"
	msgS3                = "Required when S3 persistence is enabled"
	msgEmail             = "Invalid email address"
	msgDriver            = `Invalid option: expected one of "fs"|"s3"`
	msgPortTooBig        = "Too big: expected number to be <=65535"
	msgAdminTooShort     = "Too small: expected string to have >=8 characters"
	msgAdminTooLong      = "Too big: expected string to have <=128 characters"
	msgClientTooShort    = "Too small: expected string to have >=1 characters"
	msgPathShort         = "Too small: expected string to have >=1 characters"

	defaultAppURL = "http://localhost:5173"
	mediaCapMiB   = 1024
	maxSafeInt    = 9007199254740991 // Number.MAX_SAFE_INTEGER, the bound of the TypeScript checks
	jsDateLimit   = 8640000000000000.0
)

var (
	positiveInt       = regexp.MustCompile(`^[1-9]\d*$`)
	postgresURL       = regexp.MustCompile(`^postgres(?:ql)?://`)
	appURLPattern     = regexp.MustCompile(`(?i)^https?://[^/?#\\\s]+/?$`)
	emailPattern      = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)
	placeholderSecret = regexp.MustCompile(`(?i)change.?me|replace.?me|your.?secret|example|password|fixture`)
)

// MediaStorage is the private media store. Empty S3 fields mean unset.
type MediaStorage struct {
	Enabled         bool
	Driver          string
	Path            string
	Bucket          string
	Region          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
	SupportsACL     bool
}

// Config is the immutable process configuration.
type Config struct {
	DatabaseURL             string
	AppEnv                  string
	IsProduction            bool
	ClientSecret            string
	AppURL                  string
	AllowedOrigins          []string
	Port                    int
	TrustProxy              bool
	MediaMaxFileSizeMB      int
	MediaMaxFileSizeBytes   int64
	MediaMaxBase64Chars     int64
	MediaMultipartBodyBytes int64
	MediaRequestBodyBytes   int64
	SessionQuotaPerUser     int64
	MessageRetentionDays    *int
	WebhookLogRetentionDays *int
	LogLevel                slog.Level
	AdminEmail              string
	AdminPassword           string
	AdminResetPassword      bool
	MediaStorage            MediaStorage
}

type issue struct{ key, msg string }

type parser struct {
	env    map[string]string
	issues []issue
}

func (p *parser) add(key, msg string) { p.issues = append(p.issues, issue{key, msg}) }

// Load reads the process environment. In development it also reads .env from the
// working directory; variables already set in the environment win.
func Load() (*Config, error) {
	return load(os.Environ(), readDotEnvFile)
}

func load(environ []string, dotenv func() (map[string]string, error)) (*Config, error) {
	env := splitEnviron(environ)
	if dotenv != nil && dotenvEnabled(env) {
		fileEnv, err := dotenv()
		if err != nil {
			return nil, err
		}
		env = mergeEnv(fileEnv, env)
	}
	return parse(env)
}

func dotenvEnabled(env map[string]string) bool {
	v, ok := env["APP_ENV"]
	return !ok || v == "" || v == "development"
}

func splitEnviron(environ []string) map[string]string {
	out := make(map[string]string, len(environ))
	for _, entry := range environ {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		out[key] = val
	}
	return out
}

func mergeEnv(file, real map[string]string) map[string]string {
	out := make(map[string]string, len(file)+len(real))
	for key, val := range file {
		out[key] = val
	}
	for key, val := range real {
		out[key] = val
	}
	return out
}

func parse(env map[string]string) (*Config, error) {
	p := &parser{env: env}
	production := env["APP_ENV"] == "production"
	cfg := &Config{
		DatabaseURL:             p.databaseURL(),
		AppEnv:                  p.appEnv(),
		ClientSecret:            p.clientSecret(production),
		AppURL:                  p.appURL(production),
		Port:                    p.port(),
		TrustProxy:              p.boolean("TRUST_PROXY", false),
		MediaMaxFileSizeMB:      p.mediaMB(),
		MessageRetentionDays:    p.retention("MESSAGE_RETENTION_DAYS", 90),
		SessionQuotaPerUser:     p.sessionQuota(),
		WebhookLogRetentionDays: p.retention("WEBHOOK_LOG_RETENTION_DAYS", 1),
		AdminResetPassword:      p.boolean("ADMIN_RESET_PASSWORD", false),
	}
	cfg.AdminEmail = p.adminEmail(cfg.AdminResetPassword)
	cfg.AdminPassword = p.adminPassword(cfg.AdminResetPassword)
	cfg.MediaStorage = p.mediaStorage()
	if len(p.issues) > 0 {
		return nil, validationError(p.issues)
	}
	cfg.IsProduction = cfg.AppEnv == "production"
	cfg.AllowedOrigins = allowedOrigins(cfg.AppURL, cfg.IsProduction)
	cfg.LogLevel = slog.LevelDebug
	if cfg.IsProduction {
		cfg.LogLevel = slog.LevelInfo
	}
	bytes, b64, multipart, request := mediaBudgets(cfg.MediaMaxFileSizeMB)
	cfg.MediaMaxFileSizeBytes = bytes
	cfg.MediaMaxBase64Chars = b64
	cfg.MediaMultipartBodyBytes = multipart
	cfg.MediaRequestBodyBytes = request
	return cfg, nil
}

func validationError(issues []issue) error {
	parts := make([]string, len(issues))
	for i, item := range issues {
		parts[i] = item.key + ": " + item.msg
	}
	// Operator-facing text is fixed to match the TypeScript startup error, including the capital letter.
	return errors.New("Invalid environment configuration: " + strings.Join(parts, "; ")) //nolint:staticcheck // verbatim TS message
}

func (p *parser) databaseURL() string {
	v, ok := p.env["DATABASE_URL"]
	if !ok {
		p.add("DATABASE_URL", msgExpectedString)
		return ""
	}
	valid := isURL(v)
	postgres := postgresURL.MatchString(v)
	if !valid {
		p.add("DATABASE_URL", msgInvalidURL)
	}
	if !postgres {
		p.add("DATABASE_URL", msgPostgres)
	}
	if !valid || !postgres {
		return ""
	}
	return v
}

func (p *parser) appEnv() string {
	v, ok := p.env["APP_ENV"]
	if !ok {
		return "development"
	}
	switch v {
	case "development", "test", "production":
		return v
	default:
		p.add("APP_ENV", msgAppEnv)
		return ""
	}
}

func (p *parser) clientSecret(production bool) string {
	v, ok := p.env["CLIENT_SECRET"]
	if !ok {
		p.add("CLIENT_SECRET", msgExpectedString)
		return ""
	}
	if v == "" {
		p.add("CLIENT_SECRET", msgClientTooShort)
	}
	if production && !strongSecret(v) {
		p.add("CLIENT_SECRET", msgClientPlaceholder)
	}
	if v == "" || (production && !strongSecret(v)) {
		return ""
	}
	return v
}

func strongSecret(s string) bool {
	return jsutil.LenUTF16(s) >= 32 && distinctRunes(s) >= 10 && !placeholderSecret.MatchString(s)
}

func distinctRunes(s string) int {
	seen := map[rune]struct{}{}
	for _, r := range s {
		seen[r] = struct{}{}
	}
	return len(seen)
}

func (p *parser) appURL(production bool) string {
	v, ok := p.env["APP_URL"]
	if !ok {
		if production {
			p.add("APP_URL", msgAppURLRequired)
			return ""
		}
		return defaultAppURL
	}
	origin, msg := normalizeAppURL(v, production)
	if msg != "" {
		p.add("APP_URL", msg)
		return ""
	}
	return origin
}

func normalizeAppURL(value string, production bool) (string, string) {
	if value == "" {
		if production {
			return "", msgAppURLRequired
		}
		return "", msgAppURLOrigin
	}
	if !appURLPattern.MatchString(value) {
		return "", msgAppURLOrigin
	}
	u, err := url.Parse(value)
	if err != nil || !originShape(u) {
		return "", msgAppURLOrigin
	}
	if production && u.Scheme != "https" {
		return "", msgAppURLHTTPS
	}
	return originOf(u), ""
}

func originShape(u *url.URL) bool {
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.User != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.Atoi(port); err != nil {
			return false
		}
	}
	return true
}

func originOf(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	origin := u.Scheme + "://" + host
	port := u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return origin
	}
	return origin + ":" + port
}

func allowedOrigins(appURL string, production bool) []string {
	if production {
		return []string{appURL}
	}
	seeds := []string{appURL, "http://localhost:3001", defaultAppURL, "http://127.0.0.1:3001", "http://127.0.0.1:5173"}
	out := make([]string, 0, len(seeds))
	seen := map[string]bool{}
	for _, seed := range seeds {
		if seen[seed] {
			continue
		}
		seen[seed] = true
		out = append(out, seed)
	}
	return out
}

func (p *parser) port() int {
	v, ok := p.env["PORT"]
	if !ok {
		return 3001
	}
	n, ok := p.positive("PORT", v)
	if !ok {
		return 0
	}
	if n > 65535 {
		p.add("PORT", msgPortTooBig)
		return 0
	}
	return int(n)
}

func (p *parser) mediaMB() int {
	v, ok := p.env["MEDIA_MAX_FILE_SIZE_MB"]
	if !ok {
		return 25
	}
	if !positiveInt.MatchString(v) {
		p.add("MEDIA_MAX_FILE_SIZE_MB", msgPositivePattern)
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > mediaCapMiB {
		p.add("MEDIA_MAX_FILE_SIZE_MB", msgMediaSize)
		return 0
	}
	return int(n)
}

func mediaBudgets(mb int) (bytes, b64, multipart, request int64) {
	bytes = int64(mb) * 1024 * 1024
	b64 = 4 * ((bytes + 2) / 3)
	multipart = bytes + 1024*1024
	request = b64 + 1024*1024
	return bytes, b64, multipart, request
}

func (p *parser) sessionQuota() int64 {
	const key = "SESSION_QUOTA_PER_USER"
	v, ok := p.env[key]
	if !ok {
		return 20
	}
	if !positiveInt.MatchString(v) {
		p.add(key, msgPositivePattern)
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > maxSafeInt {
		p.add(key, msgSessionQuota)
		return 0
	}
	return n
}

func (p *parser) retention(key string, def int) *int {
	v, ok := p.env[key]
	if !ok {
		return intPtr(def)
	}
	if v == "off" {
		return nil
	}
	if !positiveInt.MatchString(v) {
		p.add(key, msgRetentionFormat)
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n > maxSafeInt || !retentionInRange(n) {
		p.add(key, msgRetention)
		return nil
	}
	return intPtr(int(n))
}

// retentionInRange matches the TypeScript check: Date.now() minus days must be a finite JS Date.
func retentionInRange(days int64) bool {
	now := float64(clock.Now().UnixMilli())
	t := now - float64(days)*86400000
	if math.IsNaN(t) || math.IsInf(t, 0) {
		return false
	}
	return t >= -jsDateLimit && t <= jsDateLimit
}

func (p *parser) adminEmail(reset bool) string {
	v, ok := p.present("ADMIN_EMAIL")
	if !ok {
		if reset {
			p.add("ADMIN_EMAIL", msgReset)
		}
		return ""
	}
	if !emailPattern.MatchString(v) {
		p.add("ADMIN_EMAIL", msgEmail)
		return ""
	}
	return strings.ToLower(v)
}

func (p *parser) adminPassword(reset bool) string {
	v, ok := p.present("ADMIN_PASSWORD")
	if !ok {
		if reset {
			p.add("ADMIN_PASSWORD", msgReset)
		}
		return ""
	}
	n := jsutil.LenUTF16(v)
	if n < 8 {
		p.add("ADMIN_PASSWORD", msgAdminTooShort)
		return ""
	}
	if n > 128 {
		p.add("ADMIN_PASSWORD", msgAdminTooLong)
		return ""
	}
	return v
}

func (p *parser) mediaStorage() MediaStorage {
	enabled := p.boolean("MEDIA_STORAGE_ENABLED", false)
	driver := p.driver()
	store := MediaStorage{
		Enabled:         enabled,
		Driver:          driver,
		Path:            p.mediaPath(),
		Bucket:          p.optional("S3_BUCKET"),
		Region:          p.optional("S3_REGION"),
		Endpoint:        p.optionalURL("S3_ENDPOINT"),
		AccessKeyID:     p.optional("S3_ACCESS_KEY_ID"),
		SecretAccessKey: p.optional("S3_SECRET_ACCESS_KEY"),
		ForcePathStyle:  p.boolean("S3_FORCE_PATH_STYLE", false),
		SupportsACL:     p.boolean("S3_SUPPORTS_ACL", false),
	}
	if enabled && driver == "s3" {
		p.requireS3("S3_BUCKET", store.Bucket)
		p.requireS3("S3_REGION", store.Region)
		p.requireS3("S3_ACCESS_KEY_ID", store.AccessKeyID)
		p.requireS3("S3_SECRET_ACCESS_KEY", store.SecretAccessKey)
	}
	return store
}

func (p *parser) requireS3(key, val string) {
	if val == "" {
		p.add(key, msgS3)
	}
}

func (p *parser) driver() string {
	v, ok := p.env["MEDIA_STORAGE_DRIVER"]
	if !ok {
		return "fs"
	}
	if v != "fs" && v != "s3" {
		p.add("MEDIA_STORAGE_DRIVER", msgDriver)
		return ""
	}
	return v
}

func (p *parser) mediaPath() string {
	v, ok := p.env["MEDIA_STORAGE_PATH"]
	if !ok {
		return "./storage/media"
	}
	if v == "" {
		p.add("MEDIA_STORAGE_PATH", msgPathShort)
		return ""
	}
	return v
}

func (p *parser) optionalURL(key string) string {
	v, ok := p.present(key)
	if !ok {
		return ""
	}
	if !isURL(v) {
		p.add(key, msgInvalidURL)
		return ""
	}
	return v
}

func (p *parser) optional(key string) string {
	v, ok := p.present(key)
	if !ok {
		return ""
	}
	return v
}

// present treats an empty string as unset, matching the TypeScript optionalString preprocess.
func (p *parser) present(key string) (string, bool) {
	v, ok := p.env[key]
	if !ok || v == "" {
		return "", false
	}
	return v, true
}

func (p *parser) boolean(key string, def bool) bool {
	v, ok := p.env[key]
	if !ok {
		return def
	}
	switch v {
	case "true":
		return true
	case "false":
		return false
	default:
		p.add(key, msgBool)
		return def
	}
}

func (p *parser) positive(key, v string) (int64, bool) {
	if !positiveInt.MatchString(v) {
		p.add(key, msgPositivePattern)
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		p.add(key, msgPositivePattern)
		return 0, false
	}
	return n, true
}

func isURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || !strings.Contains(s, ":") {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Host != ""
	default:
		return true
	}
}

func intPtr(n int) *int { return &n }
