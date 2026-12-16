package config

import (
	"fmt"
	"mediahub_oss/internal/shared"
	"runtime"
	"strconv"
	"strings"
	"time"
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
	AllowedHosts           []string `toml:"allowed_hosts" mapstructure:"allowed_hosts"`
	InstanceID             string   `toml:"instance_id" mapstructure:"instance_id"`
	Timeout                string   `toml:"timeout" mapstructure:"timeout"`
	MaxConcurrencyPerTarget int     `toml:"max_concurrency_per_target" mapstructure:"max_concurrency_per_target"`
	PollInterval           string   `toml:"poll_interval" mapstructure:"poll_interval"`
}

// WebhooksConfig holds validated webhook runtime settings.
type WebhooksConfig struct {
	AllowedHosts   []string
	Timeout        time.Duration
	MaxConcurrency int
	QueueSize      int
}

// SyncConfig holds validated Edge -> Central sync runtime settings.
type SyncConfig struct {
	AllowedHosts            []string
	InstanceID              string
	Timeout                 time.Duration
	MaxConcurrencyPerTarget int
	PollInterval            time.Duration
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

// GetWebhooksConfig parses and applies defaults to webhook settings.
func (cfg *Config) GetWebhooksConfig() (WebhooksConfig, error) {
	timeout := 10 * time.Second
	if raw := strings.TrimSpace(cfg.Webhooks.Timeout); raw != "" {
		parsed, err := shared.ParseDuration(raw)
		if err != nil {
			return WebhooksConfig{}, fmt.Errorf("invalid webhooks.timeout '%s': %w", cfg.Webhooks.Timeout, err)
		}
		if parsed <= 0 {
			return WebhooksConfig{}, fmt.Errorf("invalid webhooks.timeout '%s': must be greater than 0", cfg.Webhooks.Timeout)
		}
		timeout = parsed
	}

	maxConcurrency := cfg.Webhooks.MaxConcurrency
	if maxConcurrency == 0 {
		maxConcurrency = 2
	} else if maxConcurrency < 0 {
		return WebhooksConfig{}, fmt.Errorf("invalid webhooks.max_concurrency (%d): must be at least 1", maxConcurrency)
	}

	queueSize := cfg.Webhooks.QueueSize
	if queueSize == 0 {
		queueSize = 128
	} else if queueSize < 0 {
		return WebhooksConfig{}, fmt.Errorf("invalid webhooks.queue_size (%d): must be at least 1", queueSize)
	}

	return WebhooksConfig{
		AllowedHosts:   append([]string(nil), cfg.Webhooks.AllowedHosts...),
		Timeout:        timeout,
		MaxConcurrency: maxConcurrency,
		QueueSize:      queueSize,
	}, nil
}

// GetSyncConfig parses and applies defaults to Edge -> Central sync settings.
func (cfg *Config) GetSyncConfig() (SyncConfig, error) {
	timeout := 10 * time.Second
	if raw := strings.TrimSpace(cfg.Sync.Timeout); raw != "" {
		parsed, err := shared.ParseDuration(raw)
		if err != nil {
			return SyncConfig{}, fmt.Errorf("invalid sync.timeout '%s': %w", cfg.Sync.Timeout, err)
		}
		if parsed <= 0 {
			return SyncConfig{}, fmt.Errorf("invalid sync.timeout '%s': must be greater than 0", cfg.Sync.Timeout)
		}
		timeout = parsed
	}

	maxPerTarget := cfg.Sync.MaxConcurrencyPerTarget
	if maxPerTarget == 0 {
		maxPerTarget = 2
	} else if maxPerTarget < 0 {
		return SyncConfig{}, fmt.Errorf("invalid sync.max_concurrency_per_target (%d): must be at least 1", maxPerTarget)
	}

	pollInterval := 30 * time.Second
	if raw := strings.TrimSpace(cfg.Sync.PollInterval); raw != "" {
		parsed, err := shared.ParseDuration(raw)
		if err != nil {
			return SyncConfig{}, fmt.Errorf("invalid sync.poll_interval '%s': %w", cfg.Sync.PollInterval, err)
		}
		if parsed <= 0 {
			return SyncConfig{}, fmt.Errorf("invalid sync.poll_interval '%s': must be greater than 0", cfg.Sync.PollInterval)
		}
		pollInterval = parsed
	}

	return SyncConfig{
		AllowedHosts:            append([]string(nil), cfg.Sync.AllowedHosts...),
		InstanceID:              strings.TrimSpace(cfg.Sync.InstanceID),
		Timeout:                 timeout,
		MaxConcurrencyPerTarget: maxPerTarget,
		PollInterval:            pollInterval,
	}, nil
}
