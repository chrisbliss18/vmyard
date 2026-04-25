package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/chrisbliss18/vmyard/internal/catalog"
	"gopkg.in/yaml.v3"
)

type Config struct {
	ImagesDir        string          `yaml:"images_dir"`
	SeedDir          string          `yaml:"seed_dir"`
	ZvolParent       string          `yaml:"zvol_parent"`
	DefaultBridge    string          `yaml:"default_bridge"`
	DefaultUser      string          `yaml:"default_user"`
	DefaultDisk      string          `yaml:"default_disk"`
	DefaultMemoryMB  int             `yaml:"default_memory_mb"`
	DefaultVCPUs     int             `yaml:"default_vcpus"`
	DefaultTimezone  string          `yaml:"default_timezone"`
	SSHKeyCandidates []string        `yaml:"ssh_key_candidates"`
	CustomCatalog    []catalog.Entry `yaml:"custom_catalog"`
}

func Default() *Config {
	return &Config{
		ImagesDir:       "/var/lib/vmyard/images",
		SeedDir:         "/var/lib/vmyard/seed",
		ZvolParent:      "pool/vmyard/zvols",
		DefaultBridge:   "br0",
		DefaultUser:     "ubuntu",
		DefaultDisk:     "40G",
		DefaultMemoryMB: 4096,
		DefaultVCPUs:    2,
		DefaultTimezone: "UTC",
		SSHKeyCandidates: []string{
			"~/.ssh/id_ed25519.pub",
			"~/.ssh/id_rsa.pub",
			"~/.ssh/id_ecdsa.pub",
		},
	}
}

func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "vmyard", "config.yaml"), nil
}

func Load() (*Config, error) {
	path, err := Path()
	if err != nil {
		return nil, err
	}

	cfg := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if err := save(path, cfg); err != nil {
				return nil, fmt.Errorf("write default config: %w", err)
			}
			return cfg, nil
		}
		return nil, err
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for i := range cfg.CustomCatalog {
		if err := cfg.CustomCatalog[i].Validate(); err != nil {
			return nil, fmt.Errorf("custom_catalog[%d]: %w", i, err)
		}
	}
	return cfg, nil
}

func save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Save writes cfg back to its canonical path, first copying the existing file
// to a `.bak` sibling so a bad write is recoverable.
func Save(cfg *Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	if existing, err := os.ReadFile(path); err == nil {
		bak := path + ".bak"
		if werr := os.WriteFile(bak, existing, 0o644); werr != nil {
			return fmt.Errorf("write backup %s: %w", bak, werr)
		}
	}
	return save(path, cfg)
}

func ExpandTilde(p string) string {
	if len(p) == 0 || p[0] != '~' {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[1:])
}
