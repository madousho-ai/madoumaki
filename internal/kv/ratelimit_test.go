package kv

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// data-model §2: the check rate limit counts per group and per user.
func TestCheckRateKey(t *testing.T) {
	for _, c := range []struct {
		group, user int64
		want        string
	}{
		{7, 42, "mdm:rl:check:7:42"},
		{42, 7, "mdm:rl:check:42:7"},
		{1, -1001234567890, "mdm:rl:check:1:-1001234567890"},
	} {
		if got := CheckRateKey(c.group, c.user); got != c.want {
			t.Errorf("CheckRateKey(%d, %d) = %q, want %q", c.group, c.user, got, c.want)
		}
	}
}

// research R13: the check limit is the fixed window of AllowKey, 10 per 5 seconds; the 11th is refused
// with the rest of the window, and each key counts on its own.
func TestCheckRateIsAFixedWindowOfTenPerFiveSeconds(t *testing.T) {
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { c.Close() })
	s := NewStore(c)
	allow := func(key string) (bool, time.Duration) {
		t.Helper()
		ok, retry, err := s.AllowKey(t.Context(), key, 10, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return ok, retry
	}
	key := CheckRateKey(7, 42)
	for i := 1; i <= 10; i++ {
		if ok, retry := allow(key); !ok || retry != 0 {
			t.Fatalf("check %d = %v, %v; want allowed", i, ok, retry)
		}
	}
	if ok, retry := allow(key); ok || retry != 5*time.Second {
		t.Fatalf("check 11 = %v, %v; want refused with 5s", ok, retry)
	}
	if ok, _ := allow(CheckRateKey(7, 43)); !ok {
		t.Fatal("another user's first check refused")
	}
	if ok, _ := allow(CheckRateKey(8, 42)); !ok {
		t.Fatal("the user's first check in another group refused")
	}
	mr.FastForward(2 * time.Second)
	if ok, retry := allow(key); ok || retry != 3*time.Second {
		t.Fatalf("check 12, 2s later = %v, %v; want refused with 3s", ok, retry)
	}
	mr.FastForward(3 * time.Second)
	if ok, _ := allow(key); !ok {
		t.Fatal("first check of the next window refused")
	}
}
