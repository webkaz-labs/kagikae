package codex

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/webkaz-labs/kagikae/internal/adapter"
	"github.com/webkaz-labs/kagikae/internal/artifact"
)

func codexConfigPath(env adapter.Env) string {
	return filepath.Join(codexHome(env), "config.toml")
}

func decodeCodexConfig(data []byte) (codexConfig, toml.MetaData, error) {
	var cfg codexConfig
	meta, err := toml.Decode(string(data), &cfg)
	return cfg, meta, err
}

// LocalFileCredentialSpec resolves the authoritative file-only store using the
// caller's confined config reader. Only fs.ErrNotExist for the config leaf
// permits the absent-file default.
func (Codex) LocalFileCredentialSpec(env adapter.Env, readConfig func(string) ([]byte, error)) (artifact.Spec, error) {
	data, err := readConfig(codexConfigPath(env))
	if errors.Is(err, fs.ErrNotExist) {
		return fileSpec(env), nil
	}
	if err != nil {
		return artifact.Spec{}, err
	}
	cfg, meta, err := decodeCodexConfig(data)
	if err != nil || cfg.Features.SecretAuthStorage {
		return artifact.Spec{}, adapter.ErrUnsupported
	}
	for _, key := range meta.Keys() {
		for _, setting := range []string{"cli_auth_credentials_store", "features.secret_auth_storage"} {
			if name := strings.Join(key, "."); strings.EqualFold(name, setting) && name != setting {
				return artifact.Spec{}, adapter.ErrUnsupported
			}
		}
	}
	if meta.IsDefined("cli_auth_credentials_store") && cfg.Store != storeFile {
		return artifact.Spec{}, adapter.ErrUnsupported
	}
	return fileSpec(env), nil
}
