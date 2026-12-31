// Package configset loads named SEARCH_* overrides for a sweep.
package configset

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Config is one named set of search overrides. An empty field keeps the searchapi default.
type Config struct {
	Name                string `json:"name"`
	SearchDefaultFrom   string `json:"SEARCH_DEFAULT_FROM,omitempty"`
	SearchDefaultSize   string `json:"SEARCH_DEFAULT_SIZE,omitempty"`
	SearchMaxSize       string `json:"SEARCH_MAX_SIZE,omitempty"`
	SearchDefaultK      string `json:"SEARCH_DEFAULT_K,omitempty"`
	SearchMaxK          string `json:"SEARCH_MAX_K,omitempty"`
	SearchNumCandidates string `json:"SEARCH_NUM_CANDIDATES,omitempty"`
	SearchTitleBoost    string `json:"SEARCH_TITLE_BOOST,omitempty"`
	SearchBodyBoost     string `json:"SEARCH_BODY_BOOST,omitempty"`
}

// Load reads a JSON array of configs from path.
func Load(path string) ([]Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var configs []Config
	if err := json.Unmarshal(raw, &configs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("%s: no configs", path)
	}
	seen := make(map[string]struct{}, len(configs))
	for i, cfg := range configs {
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			return nil, fmt.Errorf("%s: config %d has empty name", path, i)
		}
		if _, ok := seen[name]; ok {
			return nil, fmt.Errorf("%s: duplicate name %q", path, name)
		}
		seen[name] = struct{}{}
		configs[i].Name = name
	}
	return configs, nil
}

// Env returns SEARCH_* overrides that are set on the config.
func (c Config) Env() map[string]string {
	out := make(map[string]string)
	set := func(key, value string) {
		value = strings.TrimSpace(value)
		if value != "" {
			out[key] = value
		}
	}
	set("SEARCH_DEFAULT_FROM", c.SearchDefaultFrom)
	set("SEARCH_DEFAULT_SIZE", c.SearchDefaultSize)
	set("SEARCH_MAX_SIZE", c.SearchMaxSize)
	set("SEARCH_DEFAULT_K", c.SearchDefaultK)
	set("SEARCH_MAX_K", c.SearchMaxK)
	set("SEARCH_NUM_CANDIDATES", c.SearchNumCandidates)
	set("SEARCH_TITLE_BOOST", c.SearchTitleBoost)
	set("SEARCH_BODY_BOOST", c.SearchBodyBoost)
	return out
}
