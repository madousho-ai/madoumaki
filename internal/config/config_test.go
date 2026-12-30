package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrecedence(t *testing.T) {
	cases := []struct {
		name       string
		file       string
		env        map[string]string
		wantLevel  string
		wantSecret string
	}{
		{
			name:      "env beats the file for an ordinary key",
			file:      "[log]\nlevel = \"debug\"\n",
			env:       map[string]string{"MADOUMAKI_LOG_LEVEL": "warn"},
			wantLevel: "warn",
		},
		{
			// 2a7f135: the key can never be rotated, so a stray env value must not replace the pinned one.
			name:       "file beats the env for secrets.key",
			file:       "[secrets]\nkey = \"from-file\"\n",
			env:        map[string]string{"MADOUMAKI_SECRETS_KEY": "from-env"},
			wantLevel:  "info",
			wantSecret: "from-file",
		},
		{
			name:       "env secrets.key is used when the file has none",
			file:       "",
			env:        map[string]string{"MADOUMAKI_SECRETS_KEY": "from-env"},
			wantLevel:  "info",
			wantSecret: "from-env",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("MADOUMAKI_LOG_LEVEL", "")
			os.Unsetenv("MADOUMAKI_LOG_LEVEL")
			t.Setenv("MADOUMAKI_SECRETS_KEY", "")
			os.Unsetenv("MADOUMAKI_SECRETS_KEY")
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Log.Level != c.wantLevel || cfg.Secrets.Key != c.wantSecret {
				t.Errorf("Load = (log.level %q, secrets.key %q), want (%q, %q)", cfg.Log.Level, cfg.Secrets.Key, c.wantLevel, c.wantSecret)
			}
		})
	}
}
