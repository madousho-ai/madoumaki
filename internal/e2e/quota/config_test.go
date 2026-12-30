//go:build integration

package quota_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/madousho-ai/madoumaki/internal/app"
	"github.com/madousho-ai/madoumaki/internal/config"
	"github.com/madousho-ai/madoumaki/internal/testutil"
)

// QUO-11: quota.timezone must name an IANA zone; anything else refuses to start with exit code 2.
func TestQUO11_TimezoneRefusesToStart(t *testing.T) {
	t.Parallel()
	cases := []struct {
		tz, stderr string
	}{
		{"", `config error: quota.timezone (MADOUMAKI_QUOTA_TIMEZONE) must be an IANA time zone name such as UTC or Asia/Shanghai, got ""` + "\n"},
		{"Local", `config error: quota.timezone (MADOUMAKI_QUOTA_TIMEZONE) must be an IANA time zone name such as UTC or Asia/Shanghai, got "Local"` + "\n"},
		{"Mars/X", `config error: quota.timezone (MADOUMAKI_QUOTA_TIMEZONE) unknown time zone "Mars/X"` + "\n"},
	}
	for _, c := range cases {
		t.Run(c.tz, func(t *testing.T) {
			t.Parallel()
			cfg := config.Default()
			cfg.App.PublicURL = "http://127.0.0.1:1"
			cfg.Telegram.Token = "123456:fake-token"
			cfg.Auth.RootIDs = []int64{1}
			cfg.Valkey.URL = "redis://" + miniredis.RunT(t).Addr()
			cfg.Secrets.Key = testutil.RandomSecretsKey(t)
			cfg.Images.Dir = t.TempDir()
			cfg.Quota.Timezone = c.tz
			var stderr syncBuffer
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := app.Run(ctx, cfg, nil, app.Options{DB: testutil.OpenTestDB(t), Stderr: &stderr})
			exit, ok := errors.AsType[*app.ExitError](err)
			if !ok || exit.Code != 2 || stderr.String() != c.stderr {
				t.Fatalf("app.Run = %v, stderr %q; want exit 2 with %q", err, stderr.String(), c.stderr)
			}
		})
	}
}
