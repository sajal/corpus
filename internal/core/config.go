package core

import (
	"fmt"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the single corpus.toml. corpus.example.toml at the repo root
// documents every option and must be kept in sync with this struct.
type Config struct {
	DataDir  string       `toml:"data_dir"`
	Timezone string       `toml:"timezone"`
	Server   ServerConfig `toml:"server"`
}

type ServerConfig struct {
	WebListen   string `toml:"web_listen"`
	MCPListen   string `toml:"mcp_listen"`
	BearerToken string `toml:"bearer_token"`
}

func DefaultConfig() *Config {
	return &Config{
		DataDir:  "data",
		Timezone: "UTC",
		Server: ServerConfig{
			WebListen: "127.0.0.1:8080",
			MCPListen: "127.0.0.1:8081",
		},
	}
}

func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	meta, err := toml.DecodeFile(path, cfg)
	if err != nil {
		return nil, fmt.Errorf("loading config %s: %w", path, err)
	}
	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("config %s: unknown option %q", path, undecoded[0].String())
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return cfg, nil
}

func (c *Config) Validate() error {
	if c.DataDir == "" {
		return fmt.Errorf("data_dir must not be empty")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("timezone: %w", err)
	}
	// The MCP endpoint is designed to be exposed publicly; it never runs
	// without authentication.
	if c.Server.MCPListen != "" && c.Server.BearerToken == "" {
		return fmt.Errorf("server.bearer_token is required when server.mcp_listen is set: the MCP endpoint has no unauthenticated mode")
	}
	return nil
}
