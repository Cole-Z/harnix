package cli

import (
	"os"
	"path/filepath"

	"github.com/Cole-Z/harnix/internal/config"
	"github.com/Cole-Z/harnix/internal/harness"
)

func loadConfigOrDefault() (*config.Config, error) {
	var cfg *config.Config
	var err error
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		cfg, err = config.Load(cfgPath)
		if err != nil {
			return nil, err
		}
	} else {
		cfg = config.Default()
		d := config.DetectProviderEnv()
		cfg.Provider.Name = d.Name
		cfg.Model = d.Model
		cfg.Provider.BaseURL = d.BaseURL
		if d.APIKeyEnv != "" {
			cfg.Provider.APIKey = os.Getenv(d.APIKeyEnv)
		}
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
	}
	resolveProviderCredentials(cfg)
	return cfg, nil
}

func workDirFrom(cfg *config.Config) string {
	if cfg != nil && cfg.WorkDir != "" {
		return cfg.WorkDir
	}
	wd, _ := os.Getwd()
	return wd
}

func harnixDirFrom(cfg *config.Config) string {
	return filepath.Join(workDirFrom(cfg), ".harnix")
}

func openStore(cfg *config.Config) (*harness.Store, error) {
	return harness.NewStore(harnixDirFrom(cfg))
}

func resolveRunID(store *harness.Store, id string) (string, error) {
	switch id {
	case "latest":
		ids, err := store.ListRuns()
		if err != nil {
			return "", err
		}
		if len(ids) == 0 {
			return "", exitErr(1, errString("no runs found"))
		}
		return ids[0], nil
	case "prev":
		ids, err := store.ListRuns()
		if err != nil {
			return "", err
		}
		if len(ids) < 2 {
			return "", exitErr(1, errString("need at least 2 runs for prev"))
		}
		return ids[1], nil
	}
	if err := store.ValidateRunID(id); err != nil {
		// allow prefix match for short ids
		ids, _ := store.ListRuns()
		for _, r := range ids {
			if len(id) > 0 && len(r) >= len(id) && r[:len(id)] == id {
				return r, nil
			}
		}
		return "", err
	}
	if _, err := store.LoadState(id); err == nil {
		return id, nil
	}
	ids, err := store.ListRuns()
	if err != nil {
		return id, nil
	}
	for _, r := range ids {
		if len(id) > 0 && len(r) >= len(id) && r[:len(id)] == id {
			return r, nil
		}
	}
	return id, nil
}

type errString string

func (e errString) Error() string { return string(e) }
