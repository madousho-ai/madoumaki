package testvalkey

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

const envVar = "MADOUMAKI_TEST_VALKEY_URL"

// Real reports whether MADOUMAKI_TEST_VALKEY_URL names a real Valkey; unset or "miniredis" means
// tests run on an in-process miniredis.
func Real() bool {
	v := os.Getenv(envVar)
	return v != "" && v != "miniredis"
}

// RequireRealValkey skips a test that depends on behaviour miniredis does not have, such as the
// server clock moving or TTLs expiring on their own.
func RequireRealValkey(t testing.TB) {
	t.Helper()
	if !Real() {
		t.Skip("needs a real Valkey: set " + envVar)
	}
}

// URL returns the Valkey URL for a package that must not share a database with internal/app:
// go test runs packages in parallel and internal/app flushes its database for every test,
// so MADOUMAKI_TEST_VALKEY_URL keeps its server but gets the database db instead.
// It returns "miniredis" unchanged.
func URL(t testing.TB, db int) string {
	t.Helper()
	raw := os.Getenv(envVar)
	if raw == "miniredis" {
		return raw
	}
	if raw == "" {
		raw = "redis://127.0.0.1:6379"
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s: %v", envVar, err)
	}
	u.Path = "/" + strconv.Itoa(db)
	return u.String()
}

const (
	firstDB  = 1
	lastDB   = 15
	claimTTL = 30 * time.Minute
)

// Claim leases one database of the real Valkey for the test and returns its URL; the lease is
// released when the test ends. Each running app flushes its database, so go test's parallel
// packages (and t.Parallel tests) must never share one. Database 0 only holds the lease keys, and
// a lease outlives a crashed run by claimTTL at most. Valkey has 16 databases by default, so at most
// 15 apps run at once; further claims wait.
func Claim(t testing.TB) string {
	t.Helper()
	if !Real() {
		t.Fatalf("testvalkey.Claim needs %s", envVar)
	}
	ctrl := redis.NewClient(mustOptions(t, URL(t, 0)))
	t.Cleanup(func() { _ = ctrl.Close() })
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	owner := hex.EncodeToString(b)
	ctx := context.Background()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		for db := firstDB; db <= lastDB; db++ {
			key := "madoumaki-test:db:" + strconv.Itoa(db)
			ok, err := ctrl.SetNX(ctx, key, owner, claimTTL).Result()
			if err != nil {
				t.Fatalf("claim valkey database: %v", err)
			}
			if !ok {
				continue
			}
			t.Cleanup(func() {
				if v, _ := ctrl.Get(context.Background(), key).Result(); v == owner {
					ctrl.Del(context.Background(), key)
				}
			})
			return URL(t, db)
		}
		if time.Now().After(deadline) {
			t.Fatalf("no free valkey database in %d..%d", firstDB, lastDB)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func mustOptions(t testing.TB, raw string) *redis.Options {
	t.Helper()
	o, err := redis.ParseURL(raw)
	if err != nil {
		t.Fatalf("%s: %v", envVar, err)
	}
	return o
}
