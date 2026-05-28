package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Hub     string `toml:"hub"`                // user@host used to SSH
	HubName string `toml:"hub_name,omitempty"` // remote `hostname`, captured at registration time
}

func path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "flok", "config.toml"), nil
}

func Load() (*Config, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return c, nil
	} else if err != nil {
		return nil, err
	}
	if _, err := toml.DecodeFile(p, c); err != nil {
		return nil, err
	}
	return c, nil
}

func Save(c *Config) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	defer f.Close()
	return toml.NewEncoder(f).Encode(c)
}

// RequireHub loads the config and fails with a clear message if no hub is set.
func RequireHub() (*Config, error) {
	c, err := Load()
	if err != nil {
		return nil, err
	}
	if c.Hub == "" {
		return nil, fmt.Errorf("no hub configured. run: flok hub set <user@host>")
	}
	return c, nil
}
