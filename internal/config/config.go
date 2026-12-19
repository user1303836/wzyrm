package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	ConfigPath string          `toml:"-"`
	DataDir    string          `toml:"data_dir"`
	Server     ServerConfig    `toml:"server"`
	Tailscale  TailscaleConfig `toml:"tailscale"`
	Storage    StorageConfig   `toml:"storage"`
	Media      MediaConfig     `toml:"media"`
	TTL        TTLConfig       `toml:"ttl"`
	Watch      []WatchConfig   `toml:"watch"`
}

type WatchConfig struct {
	Path            string   `toml:"path"`
	Channel         string   `toml:"channel"`
	Tags            []string `toml:"tags"`
	Mode            string   `toml:"mode"` // "cow" | "linked"
	IntervalSeconds int      `toml:"interval_seconds"`
}

type ServerConfig struct {
	Listen            string `toml:"listen"`
	BaseURL           string `toml:"base_url"`
	ShareBaseURL      string `toml:"share_base_url"`
	MaxDirectUploadMB int64  `toml:"max_direct_upload_mb"`
	Role              string `toml:"role"`          // "desktop" | "nas"
	LANDiscovery      *bool  `toml:"lan_discovery"` // nil defaults to true on "nas", false on "desktop"
}

type TailscaleConfig struct {
	Mode              string `toml:"mode"` // "serve", "tsnet", "none"
	TrustServeHeaders bool   `toml:"trust_serve_headers"`
	Hostname          string `toml:"hostname"`
	ControlURL        string `toml:"control_url"`
	AuthKey           string `toml:"auth_key"`
	StateDir          string `toml:"state_dir"`
}

type StorageConfig struct {
	Backend           string   `toml:"backend"` // "local" or "s3"
	BlobDir           string   `toml:"blob_dir"`
	VolumeID          string   `toml:"volume_id"`
	VolumeLabel       string   `toml:"volume_label"`
	EnableViewsMirror bool     `toml:"enable_views_mirror"`
	EnableCoWClone    bool     `toml:"enable_cow_clone"`
	S3                S3Config `toml:"s3"`
}

type S3Config struct {
	Endpoint        string `toml:"endpoint"`
	Region          string `toml:"region"`
	Bucket          string `toml:"bucket"`
	Prefix          string `toml:"prefix"`
	AccessKeyID     string `toml:"access_key_id"`
	SecretAccessKey string `toml:"secret_access_key"`
	ForcePathStyle  bool   `toml:"force_path_style"`
	LocalCacheMaxMB int64  `toml:"local_cache_max_mb"`
}

type MediaConfig struct {
	FFmpegPath              string          `toml:"ffmpeg_path"`
	FFprobePath             string          `toml:"ffprobe_path"`
	YtdlpPath               string          `toml:"ytdlp_path"`
	FlickrAPIKey            string          `toml:"flickr_api_key" json:"-"`
	FreesoundToken          string          `toml:"freesound_token" json:"-"`
	ArenaToken              string          `toml:"arena_token" json:"-"`
	EnableProcessing        bool            `toml:"enable_processing"`
	EnableUnfurl            bool            `toml:"enable_unfurl"`
	AutoDownloadDirectFiles bool            `toml:"auto_download_direct_files"`
	AutoDownloadMedia       bool            `toml:"auto_download_media"`
	AutoDownloadXMedia      bool            `toml:"auto_download_x_media"`
	MediaPlatforms          map[string]bool `toml:"media_platforms"`
	MaxDownloadMB           int64           `toml:"max_download_mb"`
}

type TTLConfig struct {
	SweepIntervalSeconds int `toml:"sweep_interval_seconds"`
}

func Default() *Config {
	return &Config{
		DataDir: "~/.wzyrm",
		Server: ServerConfig{
			Listen:            "127.0.0.1:7433",
			MaxDirectUploadMB: 64,
		},
		Tailscale: TailscaleConfig{
			Mode:              "serve",
			TrustServeHeaders: true,
			Hostname:          "wzyrm",
		},
		Storage: StorageConfig{
			Backend:           "local",
			EnableViewsMirror: true,
			EnableCoWClone:    true,
			S3: S3Config{
				Region:          "auto",
				Prefix:          "wzyrm/blobs/",
				ForcePathStyle:  true,
				LocalCacheMaxMB: 4096,
			},
		},
		Media: MediaConfig{
			EnableProcessing:        true,
			EnableUnfurl:            true,
			AutoDownloadDirectFiles: true,
			AutoDownloadMedia:       true,
			AutoDownloadXMedia:      true,
			MediaPlatforms:          map[string]bool{"arena": true},
			MaxDownloadMB:           500,
		},
		TTL: TTLConfig{
			SweepIntervalSeconds: 300,
		},
	}
}

func Load(path string) (*Config, error) {
	cfg := Default()

	if path == "" {
		if envPath := os.Getenv("WZYRM_CONFIG"); envPath != "" {
			path = envPath
		} else if envData := strings.TrimSpace(os.Getenv("WZYRM_DATA_DIR")); envData != "" {
			cand := filepath.Join(expandHome(envData), "config.toml")
			if _, err := os.Stat(cand); err == nil {
				path = cand
			}
		} else {
			defaultPath := expandHome("~/.wzyrm/config.toml")
			if _, err := os.Stat(defaultPath); err == nil {
				path = defaultPath
			}
		}
	}

	if path != "" {
		path = expandHome(path)
		cfg.ConfigPath = path
		if _, err := toml.DecodeFile(path, cfg); err != nil {
			return nil, fmt.Errorf("decode config %s: %w", path, err)
		}
	}

	applyEnv(cfg)
	cfg.Normalize()
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("WZYRM_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("WZYRM_LISTEN"); v != "" {
		cfg.Server.Listen = v
	}
	if v := os.Getenv("WZYRM_BASE_URL"); v != "" {
		cfg.Server.BaseURL = v
	}
	if v := os.Getenv("WZYRM_SHARE_BASE_URL"); v != "" {
		cfg.Server.ShareBaseURL = v
	}
	if v := strings.TrimSpace(strings.ToLower(os.Getenv("WZYRM_SERVER_ROLE"))); v != "" {
		cfg.Server.Role = v
	}
	if v := strings.TrimSpace(strings.ToLower(os.Getenv("WZYRM_LAN_DISCOVERY"))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			b := true
			cfg.Server.LANDiscovery = &b
		case "0", "false", "no", "off":
			b := false
			cfg.Server.LANDiscovery = &b
		}
	}
	if v := os.Getenv("WZYRM_TS_MODE"); v != "" {
		cfg.Tailscale.Mode = v
	}
	if v := os.Getenv("WZYRM_TS_HOSTNAME"); v != "" {
		cfg.Tailscale.Hostname = v
	}
	if v := os.Getenv("WZYRM_TS_CONTROL_URL"); v != "" {
		cfg.Tailscale.ControlURL = v
	}
	if v := os.Getenv("WZYRM_TS_AUTHKEY"); v != "" {
		cfg.Tailscale.AuthKey = v
	}
	if v := os.Getenv("WZYRM_STORAGE_BACKEND"); v != "" {
		cfg.Storage.Backend = v
	}
	if v := os.Getenv("WZYRM_BLOB_DIR"); v != "" {
		cfg.Storage.BlobDir = v
	}
	if v := os.Getenv("WZYRM_STORAGE_VOLUME_ID"); v != "" {
		cfg.Storage.VolumeID = v
	}
	if v := os.Getenv("WZYRM_STORAGE_VOLUME_LABEL"); v != "" {
		cfg.Storage.VolumeLabel = v
	}
	if v := os.Getenv("WZYRM_S3_ENDPOINT"); v != "" {
		cfg.Storage.S3.Endpoint = v
	}
	if v := os.Getenv("WZYRM_S3_BUCKET"); v != "" {
		cfg.Storage.S3.Bucket = v
	}
	if v := os.Getenv("WZYRM_S3_ACCESS_KEY_ID"); v != "" {
		cfg.Storage.S3.AccessKeyID = v
	}
	if v := os.Getenv("WZYRM_S3_SECRET_ACCESS_KEY"); v != "" {
		cfg.Storage.S3.SecretAccessKey = v
	}
	if v := os.Getenv("WZYRM_YTDLP_PATH"); v != "" {
		cfg.Media.YtdlpPath = v
	}
	if v := strings.TrimSpace(os.Getenv("WZYRM_FLICKR_API_KEY")); v != "" {
		cfg.Media.FlickrAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("WZYRM_FREESOUND_TOKEN")); v != "" {
		cfg.Media.FreesoundToken = v
	}
	if v := strings.TrimSpace(os.Getenv("WZYRM_ARENA_TOKEN")); v != "" {
		cfg.Media.ArenaToken = v
	}
	if v := strings.TrimSpace(strings.ToLower(os.Getenv("WZYRM_AUTO_DOWNLOAD_MEDIA"))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			cfg.Media.AutoDownloadMedia = true
		case "0", "false", "no", "off":
			cfg.Media.AutoDownloadMedia = false
		}
	}
	if v := strings.TrimSpace(strings.ToLower(os.Getenv("WZYRM_AUTO_DOWNLOAD_X_MEDIA"))); v != "" {
		switch v {
		case "1", "true", "yes", "on":
			cfg.Media.AutoDownloadXMedia = true
		case "0", "false", "no", "off":
			cfg.Media.AutoDownloadXMedia = false
		}
	}
}

func (c *Config) Normalize() {
	c.DataDir = expandHome(c.DataDir)
	if c.Storage.BlobDir == "" {
		c.Storage.BlobDir = filepath.Join(c.DataDir, "blobs")
	} else {
		c.Storage.BlobDir = expandHome(c.Storage.BlobDir)
	}
	if c.Tailscale.StateDir == "" {
		c.Tailscale.StateDir = filepath.Join(c.DataDir, "tsnet")
	} else {
		c.Tailscale.StateDir = expandHome(c.Tailscale.StateDir)
	}
	if c.Server.MaxDirectUploadMB <= 0 {
		c.Server.MaxDirectUploadMB = 64
	}
	role := strings.ToLower(strings.TrimSpace(c.Server.Role))
	if role != "nas" {
		role = "desktop"
	}
	c.Server.Role = role
	if c.TTL.SweepIntervalSeconds <= 0 {
		c.TTL.SweepIntervalSeconds = 300
	}
	if c.Storage.Backend == "" {
		c.Storage.Backend = "local"
	}
	if c.Tailscale.Mode == "" {
		c.Tailscale.Mode = "serve"
	}
	if c.Media.MaxDownloadMB <= 0 {
		c.Media.MaxDownloadMB = 500
	}
	for i := range c.Watch {
		c.Watch[i].Path = expandHome(strings.TrimSpace(c.Watch[i].Path))
		if strings.TrimSpace(c.Watch[i].Channel) == "" {
			c.Watch[i].Channel = "_"
		}
		mode := strings.ToLower(strings.TrimSpace(c.Watch[i].Mode))
		if mode != "linked" {
			mode = "cow"
		}
		c.Watch[i].Mode = mode
		if c.Watch[i].IntervalSeconds <= 0 {
			c.Watch[i].IntervalSeconds = 5
		}
	}
}

// SetDataDir overrides DataDir and re-derives BlobDir and Tailscale.StateDir whenever they
// were using the previous DataDir's default subdirectories, while preserving custom overrides.
func (c *Config) SetDataDir(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	prevDir := expandHome(c.DataDir)
	prevDefaultBlob := filepath.Join(prevDir, "blobs")
	prevDefaultState := filepath.Join(prevDir, "tsnet")

	c.DataDir = expandHome(dir)
	if c.ConfigPath != "" && filepath.Clean(c.ConfigPath) == filepath.Clean(filepath.Join(prevDir, "config.toml")) {
		c.ConfigPath = ""
	}
	if c.Storage.BlobDir == "" || filepath.Clean(c.Storage.BlobDir) == filepath.Clean(prevDefaultBlob) {
		c.Storage.BlobDir = ""
	}
	if c.Tailscale.StateDir == "" || filepath.Clean(c.Tailscale.StateDir) == filepath.Clean(prevDefaultState) {
		c.Tailscale.StateDir = ""
	}
	c.Normalize()
}

func (c *Config) ConfigFilePath() string {
	if strings.TrimSpace(c.ConfigPath) != "" {
		return expandHome(c.ConfigPath)
	}
	return filepath.Join(expandHome(c.DataDir), "config.toml")
}

// Save atomically persists Config to ConfigFilePath() (never modifying unrelated directories).
func (c *Config) Save() error {
	dst := c.ConfigFilePath()
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "config-*.toml.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	enc := toml.NewEncoder(tmp)
	if err := enc.Encode(c); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func (c *Config) LANDiscoveryDefault() bool {
	if c.Server.LANDiscovery != nil {
		return *c.Server.LANDiscovery
	}
	return strings.EqualFold(c.Server.Role, "nas")
}

func (c *Config) DBPath() string          { return filepath.Join(c.DataDir, "wzyrm.db") }
func (c *Config) DerivedDir() string      { return filepath.Join(c.DataDir, "derived") }
func (c *Config) ViewsDir() string        { return filepath.Join(c.DataDir, "views") }
func (c *Config) TempDir() string         { return filepath.Join(c.DataDir, "tmp") }
func (c *Config) SpoolDir() string        { return filepath.Join(c.DataDir, "spool") }
func (c *Config) OfflineCacheDir() string { return filepath.Join(c.DataDir, "offline_cache") }
func (c *Config) PluginsDir() string      { return filepath.Join(c.DataDir, "plugins") }
func (c *Config) ThemesDir() string       { return filepath.Join(c.DataDir, "themes") }
func (c *Config) BinDir() string          { return filepath.Join(c.DataDir, "bin") }

func (c *Config) IsExternalBlobDir() bool {
	if strings.TrimSpace(c.Storage.BlobDir) == "" {
		return false
	}
	defaultBlobDir := filepath.Clean(filepath.Join(expandHome(c.DataDir), "blobs"))
	actualBlobDir := filepath.Clean(expandHome(c.Storage.BlobDir))
	return actualBlobDir != defaultBlobDir
}

// ExpandHome expands a leading "~" or "~/" into the current user's home directory.
func ExpandHome(p string) string {
	return expandHome(p)
}

func expandHome(p string) string {
	if p == "" {
		return p
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
