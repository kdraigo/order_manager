// Package config reads the order manager's own file, manager.yaml: its name,
// where it keeps its state, how it reaches kdraigo, and where the orders
// file is (dev_sdk/ordermanager's format: the exchange, its key and the
// user's limits).
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// The defaults of the kdraigo section.
const (
	DefaultEndpoint     = "https://kdraigo.com"
	DefaultTelemetryURL = "https://api.kdraigo.com"
)

// Config is manager.yaml.
type Config struct {
	// Name is how the Chart page and the Live page show this manager.
	Name string `yaml:"name"`
	// StateDir keeps the journal (what was placed, so nothing is placed
	// twice), the resting limit entries it follows, the live-console session
	// and the one-manager-per-account lock.
	StateDir string `yaml:"state_dir"`
	// Orders is the orders file: venue, network, the exchange key file,
	// auto_allowed, require_stop, limits and tolerance.
	Orders  string `yaml:"orders"`
	Kdraigo struct {
		// Endpoint is kdraigo's address (research_service is under it).
		Endpoint string `yaml:"endpoint"`
		// TelemetryURL is where the live console's session goes.
		TelemetryURL string `yaml:"telemetry_url"`
		// KeyFile holds the kdraigo API key: key_id and private_key (hex
		// Ed25519), readable by this service's user only.
		KeyFile string `yaml:"key_file"`
	} `yaml:"kdraigo"`

	dir string
}

// Key is a kdraigo API key.
type Key struct {
	KeyID      string `yaml:"key_id"`
	PrivateKey string `yaml:"private_key"`
}

// Load reads the file. Paths in it are relative to its own folder.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.dir = filepath.Dir(path)
	if c.Kdraigo.Endpoint == "" {
		c.Kdraigo.Endpoint = DefaultEndpoint
	}
	if c.Kdraigo.TelemetryURL == "" {
		c.Kdraigo.TelemetryURL = DefaultTelemetryURL
	}
	c.StateDir, c.Orders, c.Kdraigo.KeyFile = c.abs(c.StateDir), c.abs(c.Orders), c.abs(c.Kdraigo.KeyFile)
	return &c, nil
}

func (c *Config) abs(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.dir, p)
}

// Problems is what keeps the manager from starting, in words to fix.
func (c *Config) Problems() []string {
	var out []string
	if strings.TrimSpace(c.Name) == "" {
		out = append(out, "name is not set: how the Chart page shows this manager")
	} else if len(c.Name) > 60 || strings.ContainsAny(c.Name, "\n\r") {
		out = append(out, "name: one line, at most 60 bytes")
	}
	if c.StateDir == "" {
		out = append(out, "state_dir is not set")
	}
	if c.Orders == "" {
		out = append(out, "orders is not set: the orders file (venue, network, exchange key, limits)")
	}
	if c.Kdraigo.KeyFile == "" {
		out = append(out, "kdraigo.key_file is not set")
	} else if err := private(c.Kdraigo.KeyFile); err != nil {
		out = append(out, "kdraigo.key_file: "+err.Error())
	}
	return out
}

// KdraigoKey reads the kdraigo API key.
func (c *Config) KdraigoKey() (Key, error) {
	var k Key
	if err := private(c.Kdraigo.KeyFile); err != nil {
		return k, err
	}
	raw, err := os.ReadFile(c.Kdraigo.KeyFile)
	if err != nil {
		return k, err
	}
	if err := yaml.Unmarshal(raw, &k); err != nil {
		return k, fmt.Errorf("%s: %w", c.Kdraigo.KeyFile, err)
	}
	if k.KeyID == "" || k.PrivateKey == "" {
		return k, fmt.Errorf("%s: key_id and private_key are both needed", c.Kdraigo.KeyFile)
	}
	if b, err := hex.DecodeString(k.PrivateKey); err != nil || len(b) != 64 {
		return k, fmt.Errorf("%s: private_key is not a hex Ed25519 private key", c.Kdraigo.KeyFile)
	}
	return k, nil
}

// private refuses a key file others can read.
func private(path string) error {
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s does not exist", path)
	}
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by other users (mode %o): run chmod 600 on it", path, st.Mode().Perm())
	}
	return nil
}
