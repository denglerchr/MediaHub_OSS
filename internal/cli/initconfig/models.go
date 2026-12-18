package initconfig

import (
	"fmt"
	"mediahub_oss/internal/media"
	"mediahub_oss/internal/repository"
	"mediahub_oss/internal/shared"
	"strings"
)

// InitConfig is the root struct for parsing the TOML initialization file.
type InitConfig struct {
	Users     []InitUser     `toml:"user"`
	Databases []InitDatabase `toml:"database"`
}

// InitUser represents a user entry in the TOML config file.
type InitUser struct {
	Name        string               `toml:"name"`
	IsAdmin     bool                 `toml:"is_admin"`
	AccountType string               `toml:"account_type,omitempty"`
	Password    string               `toml:"password"`
	Permissions []InitUserPermission `toml:"permissions"`
}

// InitUserPermission defines the explicit database access rights for a user.
type InitUserPermission struct {
	DatabaseName string `toml:"database_name"`
	CanView      bool   `toml:"can_view"`
	CanCreate    bool   `toml:"can_create"`
	CanEdit      bool   `toml:"can_edit"`
	CanDelete    bool   `toml:"can_delete"`
	CanAdmin     bool   `toml:"can_admin"`
}

type InitCustomField struct {
	Name      string `toml:"name"`
	Type      string `toml:"type"`
	IsIndexed *bool  `toml:"is_indexed"`
}

// InitDatabase represents a database entry to be created.
type InitDatabase struct {
	Name         string             `toml:"name"`
	NMaxQueued   int                `toml:"n_max_queued"`
	Config       InitDatabaseConfig `toml:"config"`
	Housekeeping InitHousekeeping   `toml:"housekeeping"`
	CustomFields []InitCustomField  `toml:"custom_fields"`
}

// InitMediaTypeConfig defines TOML configuration for convertible media types.
type InitMediaTypeConfig struct {
	Allowed        *bool  `toml:"allowed"`
	CreatePreview  *bool  `toml:"create_preview"`
	AutoConversion string `toml:"auto_conversion"`
}

// InitGenericConfig defines TOML configuration for generic files.
type InitGenericConfig struct {
	Allowed *bool `toml:"allowed"`
}

// InitDatabaseConfig maps to the repository.DatabaseConfig.
type InitDatabaseConfig struct {
	Image   InitMediaTypeConfig `toml:"image"`
	Audio   InitMediaTypeConfig `toml:"audio"`
	Video   InitMediaTypeConfig `toml:"video"`
	Generic InitGenericConfig   `toml:"generic"`
}

func resolveInitMediaTypeConfig(mt repository.MediaType, in InitMediaTypeConfig, def repository.MediaTypeConfig) (repository.MediaTypeConfig, error) {
	cfg := def
	if in.Allowed != nil {
		cfg.Allowed = *in.Allowed
	}
	if in.CreatePreview != nil {
		cfg.CreatePreview = *in.CreatePreview
	}
	if trimmed := strings.TrimSpace(in.AutoConversion); trimmed != "" {
		normalized := media.NormalizeMimeType(trimmed)
		if media.ClassifyMimeType(normalized) != mt {
			return repository.MediaTypeConfig{}, fmt.Errorf("invalid auto_conversion MIME type %q for media type %s", in.AutoConversion, mt.String())
		}
		cfg.AutoConversion = normalized
	}
	return cfg, nil
}

// ToRepoConfig converts the TOML database config into repository.DatabaseConfig,
// applying defaults and validating per-media-type auto_conversion MIME targets.
func (c InitDatabaseConfig) ToRepoConfig() (repository.DatabaseConfig, error) {
	cfg := repository.DefaultDatabaseConfig()
	var err error
	if cfg.Image, err = resolveInitMediaTypeConfig(repository.MediaTypeImage, c.Image, cfg.Image); err != nil {
		return repository.DatabaseConfig{}, err
	}
	if cfg.Audio, err = resolveInitMediaTypeConfig(repository.MediaTypeAudio, c.Audio, cfg.Audio); err != nil {
		return repository.DatabaseConfig{}, err
	}
	if cfg.Video, err = resolveInitMediaTypeConfig(repository.MediaTypeVideo, c.Video, cfg.Video); err != nil {
		return repository.DatabaseConfig{}, err
	}
	if c.Generic.Allowed != nil {
		cfg.Generic.Allowed = *c.Generic.Allowed
	}
	return cfg, nil
}

// InitHousekeeping uses strings for values that need parsing (e.g., "100G", "30d").
type InitHousekeeping struct {
	Interval  string `toml:"interval"`
	DiskSpace string `toml:"disk_space"`
	MaxAge    string `toml:"max_age"`
}

// GetHousekeeping converts the string-based TOML values into the required formats.
// It returns a repository.DatabaseHK which uses nanoseconds for durations and bytes for size.
func (initdb *InitDatabase) GetHousekeeping() (repository.DatabaseHK, error) {
	// Parse the interval duration
	interval, err := shared.ParseDuration(initdb.Housekeeping.Interval)
	if err != nil {
		return repository.DatabaseHK{}, err
	}

	// Parse the disk space string into bytes
	diskSpace, err := shared.ParseSize(initdb.Housekeeping.DiskSpace)
	if err != nil {
		return repository.DatabaseHK{}, err
	}

	// Parse the max age duration
	maxAge, err := shared.ParseDuration(initdb.Housekeeping.MaxAge)
	if err != nil {
		return repository.DatabaseHK{}, err
	}

	return repository.DatabaseHK{
		Interval:  interval,
		DiskSpace: diskSpace,
		MaxAge:    maxAge,
	}, nil
}
