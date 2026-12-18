package config

import (
	"fmt"
	"mediahub_oss/internal/shared"
	"mediahub_oss/internal/shared/outbound"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultWebhookTimeout              = 10 * time.Second
	DefaultWebhookTimeoutStr           = "10s"
	DefaultWebhookMaxConcurrency       = 2
	DefaultWebhookQueueSize            = 128
	DefaultSyncTimeout                 = 10 * time.Second
	DefaultSyncTimeoutStr              = "10s"
	DefaultSyncMaxConcurrencyPerTarget = 2
	DefaultSyncPollInterval            = 30 * time.Second
	DefaultSyncPollIntervalStr         = "30s"
)

// Config holds the application's configuration.
type Config struct {
	Server   serverConfigInternal   `toml:"server" mapstructure:"server"`
	Database DatabaseConfig         `toml:"database" mapstructure:"database"`
	Storage  StorageConfig          `toml:"storage" mapstructure:"storage"`
	Logging  LoggingConfig          `toml:"logging" mapstructure:"logging"`
	Media    MediaConfig            `toml:"media" mapstructure:"media"`
	Auth     AuthConfig             `toml:"auth" mapstructure:"auth"`
	Webhooks webhooksConfigInternal `toml:"webhooks" mapstructure:"webhooks"`
	Sync     syncConfigInternal     `toml:"sync" mapstructure:"sync"`
}

//--------------------
// Public Structs (No conversion required)
//--------------------

// DatabaseConfig holds the database connection settings.
type DatabaseConfig struct {
	Driver       string `toml:"driver" mapstructure:"driver"`
	Source       string `toml:"source" mapstructure:"source"`
	MaxOpenConns int    `toml:"max_open_conns" mapstructure:"max_open_conns"`
	MaxIdleConns int    `toml:"max_idle_conns" mapstructure:"max_idle_conns"`
}

// StorageConfig holds settings for file storage.
type StorageConfig struct {
	Type  string      `toml:"type" mapstructure:"type"` // "local" or "s3"
	Local LocalConfig `toml:"local" mapstructure:"local"`
	S3    S3Config    `toml:"s3" mapstructure:"s3"`
}

type LocalConfig struct {
	Root string `toml:"root" mapstructure:"root"`
}

type S3Config struct {
	Endpoint  string `toml:"endpoint" mapstructure:"endpoint"`
	Region    string `toml:"region" mapstructure:"region"`
	Bucket    string `toml:"bucket" mapstructure:"bucket"`
	AccessKey string `toml:"access_key" mapstructure:"access_key"`
	SecretKey string `toml:"secret_key" mapstructure:"secret_key"`
	UseSSL    bool   `toml:"use_ssl" mapstructure:"use_ssl"`
}

// LoggingConfig holds application logging settings.
type LoggingConfig struct {
	Level string      `toml:"level" mapstructure:"level"`
	Audit AuditConfig `toml:"audit" mapstructure:"audit"`
}

type AuditConfig struct {
	Type      string `toml:"type" mapstructure:"type"` // "stdio" or "database"
	Enabled   bool   `toml:"enabled" mapstructure:"enabled"`
	Retention string `toml:"retention" mapstructure:"retention"` // How long to keep audit logs (e.g., "7d" for 7 days)
}

// MediaConfig holds media processing settings.
type MediaConfig struct {
	FFmpegPath  string `toml:"ffmpeg_path" mapstructure:"ffmpeg_path"`
	FFprobePath string `toml:"ffprobe_path" mapstructure:"ffprobe_path"`
}

//--------------------
// Internal Structs (Fields require conversion)
//--------------------

type serverConfigInternal struct {
	Host               string                   `toml:"host" mapstructure:"host"`
	Port               int                      `toml:"port" mapstructure:"port"`
	Basepath           string                   `toml:"basepath" mapstructure:"basepath"`
	MaxSyncUploadSize  string                   `toml:"max_sync_upload_size" mapstructure:"max_sync_upload_size"`
	CorsAllowedOrigins []string                 `toml:"cors_allowed_origins" mapstructure:"cors_allowed_origins"`
	Processing         processingConfigInternal `toml:"processing" mapstructure:"processing"`
}

type processingConfigInternal struct {
	NFfmpegAsync string `toml:"n_ffmpeg_async" mapstructure:"n_ffmpeg_async"`
	NFfmpegTotal string `toml:"n_ffmpeg_total" mapstructure:"n_ffmpeg_total"`
}

type AuthConfig struct {
	OIDC oidcConfigInternal `toml:"oidc" mapstructure:"oidc"`
	JWT  jwtConfigInternal  `toml:"jwt" mapstructure:"jwt"`
}

type oidcConfigInternal struct {
	Enabled           bool   `toml:"enabled" mapstructure:"enabled"`
	DisableLoginPage  bool   `toml:"disable_login_page" mapstructure:"disable_login_page"`
	DefaultUserRights string `toml:"default_user_rights" mapstructure:"default_user_rights"`
	IssuerURL         string `toml:"issuer_url" mapstructure:"issuer_url"`
	ClientID          string `toml:"client_id" mapstructure:"client_id"`
	ClientSecret      string `toml:"client_secret" mapstructure:"client_secret"`
	RedirectURL       string `toml:"redirect_url" mapstructure:"redirect_url"`
}

type jwtConfigInternal struct {
	AccessDuration  string `toml:"access_duration" mapstructure:"access_duration"`
	RefreshDuration string `toml:"refresh_duration" mapstructure:"refresh_duration"`
	Secret          string `toml:"secret" mapstructure:"secret"`
}

type webhooksConfigInternal struct {
	AllowedHosts   []string `toml:"allowed_hosts" mapstructure:"allowed_hosts"`
	Timeout        string   `toml:"timeout" mapstructure:"timeout"`
	MaxConcurrency int      `toml:"max_concurrency" mapstructure:"max_concurrency"`
	QueueSize      int      `toml:"queue_size" mapstructure:"queue_size"`
}

type syncConfigInternal struct {
	AllowedHosts            []string `toml:"allowed_hosts" mapstructure:"allowed_hosts"`
	InstanceID              string   `toml:"instance_id" mapstructure:"instance_id"`
	Timeout                 string   `toml:"timeout" mapstructure:"timeout"`
	MaxConcurrencyPerTarget int      `toml:"max_concurrency_per_target" mapstructure:"max_concurrency_per_target"`
	PollInterval            string   `toml:"poll_interval" mapstructure:"poll_interval"`
}

// --------------------
// Converted Public Structs (Return types of getters)
// --------------------

type ServerConfig struct {
	Host               string
	Port               int
	Basepath           string
	MaxSyncUploadSize  uint64 // Threshold in bytes
	CorsAllowedOrigins []string
	NFfmpegAsync       int
	NFfmpegTotal       int
}

type JWTConfig struct {
	AccessDuration  time.Duration
	RefreshDuration time.Duration
	Secret          string
}

// WebhooksConfig holds validated webhook runtime settings.
type WebhooksConfig struct {
	AllowedHosts   []string
	HostPolicy     *outbound.HostPolicy
	Timeout        time.Duration
	MaxConcurrency int
	QueueSize      int
}

// SyncConfig holds validated Edge -> Central sync runtime settings.
type SyncConfig struct {
	AllowedHosts            []string
	HostPolicy              *outbound.HostPolicy
	InstanceID              string
	Timeout                 time.Duration
	MaxConcurrencyPerTarget int
	PollInterval            time.Duration
}

// --------------------
// Getter functions
// --------------------

func (cfg *Config) GetServerConfig() (ServerConfig, error) {
	maxsyncsize_int, err := shared.ParseSize(cfg.Server.MaxSyncUploadSize)
	if err != nil {
		return ServerConfig{}, err
	}

	// Parse n_ffmpeg_async
	nAsync := 0
	valAsync := strings.TrimSpace(strings.ToLower(cfg.Server.Processing.NFfmpegAsync))
	if valAsync == "auto" || valAsync == "" {
		nAsync = runtime.NumCPU() / 2
		if nAsync < 1 {
			nAsync = 1
		}
	} else {
		parsed, err := strconv.Atoi(valAsync)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("invalid n_ffmpeg_async value '%s': %w", cfg.Server.Processing.NFfmpegAsync, err)
		}
		nAsync = parsed
	}

	// Parse n_ffmpeg_total
	nTotal := 0
	valTotal := strings.TrimSpace(strings.ToLower(cfg.Server.Processing.NFfmpegTotal))
	if valTotal == "auto" || valTotal == "" {
		nTotal = runtime.NumCPU()
	} else {
		parsed, err := strconv.Atoi(valTotal)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("invalid n_ffmpeg_total value '%s': %w", cfg.Server.Processing.NFfmpegTotal, err)
		}
		nTotal = parsed
	}

	if nAsync < 1 {
		return ServerConfig{}, fmt.Errorf("invalid processing configuration: n_ffmpeg_async (%d) must be at least 1", nAsync)
	}

	if nTotal < 1 {
		return ServerConfig{}, fmt.Errorf("invalid processing configuration: n_ffmpeg_total (%d) must be at least 1", nTotal)
	}

	if nTotal < nAsync {
		return ServerConfig{}, fmt.Errorf("invalid processing configuration: n_ffmpeg_total (%d) must be greater than or equal to n_ffmpeg_async (%d)", nTotal, nAsync)
	}

	return ServerConfig{
		Host:               cfg.Server.Host,
		Port:               cfg.Server.Port,
		Basepath:           cfg.Server.Basepath,
		MaxSyncUploadSize:  maxsyncsize_int,
		CorsAllowedOrigins: cfg.Server.CorsAllowedOrigins,
		NFfmpegAsync:       nAsync,
		NFfmpegTotal:       nTotal,
	}, nil
}

func (cfg *Config) GetJWTConfig() (JWTConfig, error) {
	accessDuration, err := shared.ParseDuration(cfg.Auth.JWT.AccessDuration)
	if err != nil {
		return JWTConfig{}, err
	}

	refreshDuration, err := shared.ParseDuration(cfg.Auth.JWT.RefreshDuration)
	if err != nil {
		return JWTConfig{}, err
	}

	return JWTConfig{
		AccessDuration:  accessDuration,
		RefreshDuration: refreshDuration,
		Secret:          cfg.Auth.JWT.Secret,
	}, nil
}

func parsePositiveDuration(raw, fieldName string, defaultVal time.Duration) (time.Duration, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	parsed, err := shared.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("invalid %s '%s': %w", fieldName, raw, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("invalid %s '%s': must be greater than 0", fieldName, raw)
	}
	return parsed, nil
}

func resolvePositiveInt(val int, fieldName string, defaultVal int) (int, error) {
	if val == 0 {
		return defaultVal, nil
	}
	if val < 0 {
		return 0, fmt.Errorf("invalid %s (%d): must be at least 1", fieldName, val)
	}
	return val, nil
}

// GetWebhooksConfig parses and applies defaults to webhook settings.
func (cfg *Config) GetWebhooksConfig() (WebhooksConfig, error) {
	timeout, err := parsePositiveDuration(cfg.Webhooks.Timeout, "webhooks.timeout", DefaultWebhookTimeout)
	if err != nil {
		return WebhooksConfig{}, err
	}
	maxConcurrency, err := resolvePositiveInt(cfg.Webhooks.MaxConcurrency, "webhooks.max_concurrency", DefaultWebhookMaxConcurrency)
	if err != nil {
		return WebhooksConfig{}, err
	}
	queueSize, err := resolvePositiveInt(cfg.Webhooks.QueueSize, "webhooks.queue_size", DefaultWebhookQueueSize)
	if err != nil {
		return WebhooksConfig{}, err
	}
	allowedHosts := append([]string(nil), cfg.Webhooks.AllowedHosts...)
	policy, err := outbound.NewHostPolicy(allowedHosts)
	if err != nil {
		return WebhooksConfig{}, fmt.Errorf("webhooks.allowed_hosts: %w", err)
	}

	return WebhooksConfig{
		AllowedHosts:   allowedHosts,
		HostPolicy:     policy,
		Timeout:        timeout,
		MaxConcurrency: maxConcurrency,
		QueueSize:      queueSize,
	}, nil
}

// GetSyncConfig parses and applies defaults to Edge -> Central sync settings.
func (cfg *Config) GetSyncConfig() (SyncConfig, error) {
	timeout, err := parsePositiveDuration(cfg.Sync.Timeout, "sync.timeout", DefaultSyncTimeout)
	if err != nil {
		return SyncConfig{}, err
	}
	maxPerTarget, err := resolvePositiveInt(cfg.Sync.MaxConcurrencyPerTarget, "sync.max_concurrency_per_target", DefaultSyncMaxConcurrencyPerTarget)
	if err != nil {
		return SyncConfig{}, err
	}
	pollInterval, err := parsePositiveDuration(cfg.Sync.PollInterval, "sync.poll_interval", DefaultSyncPollInterval)
	if err != nil {
		return SyncConfig{}, err
	}
	allowedHosts := append([]string(nil), cfg.Sync.AllowedHosts...)
	policy, err := outbound.NewHostPolicy(allowedHosts)
	if err != nil {
		return SyncConfig{}, fmt.Errorf("sync.allowed_hosts: %w", err)
	}

	return SyncConfig{
		AllowedHosts:            allowedHosts,
		HostPolicy:              policy,
		InstanceID:              strings.TrimSpace(cfg.Sync.InstanceID),
		Timeout:                 timeout,
		MaxConcurrencyPerTarget: maxPerTarget,
		PollInterval:            pollInterval,
	}, nil
}
