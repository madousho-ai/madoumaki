package kv

import (
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestTakeTurn(t *testing.T) {
	mr := miniredis.RunT(t)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { c.Close() })
	s := NewStore(c)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	take := func() TurnResult {
		t.Helper()
		r, err := s.TakeTurn(t.Context(), 7, now, 10, 30, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	want := map[int]TurnResult{
		1:  {Status: TurnOK, N: 1, Wait: 0},
		30: {Status: TurnOK, N: 30, Wait: 0},
		31: {Status: TurnOK, N: 31, Wait: 100 * time.Millisecond},
		32: {Status: TurnOK, N: 32, Wait: 200 * time.Millisecond},
		50: {Status: TurnOK, N: 50, Wait: 2 * time.Second},
		51: {Status: TurnBusy, N: 0, Wait: 2100 * time.Millisecond},
		52: {Status: TurnBusy, N: 0, Wait: 2100 * time.Millisecond},
	}
	for call := 1; call <= 52; call++ {
		got := take()
		if w, ok := want[call]; ok && got != w {
			t.Errorf("call %d = %+v, want %+v", call, got, w)
		}
	}
}

func TestTakeTurnRefillsWithTime(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		later time.Duration
		calls int
		want  TurnResult
	}{
		{"100ms at 10 per second refills one turn", 100 * time.Millisecond, 1, TurnResult{Status: TurnOK, N: 31, Wait: 0}},
		{"100ms refills only one turn", 100 * time.Millisecond, 2, TurnResult{Status: TurnOK, N: 32, Wait: 100 * time.Millisecond}},
		{"an idle hour refills no more than the burst", time.Hour, 30, TurnResult{Status: TurnOK, N: 60, Wait: 0}},
		{"after an idle hour the 31st turn waits", time.Hour, 31, TurnResult{Status: TurnOK, N: 61, Wait: 100 * time.Millisecond}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mr := miniredis.RunT(t)
			rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { rc.Close() })
			s := NewStore(rc)
			for range 30 {
				if _, err := s.TakeTurn(t.Context(), 7, now, 10, 30, 2*time.Second); err != nil {
					t.Fatal(err)
				}
			}
			var got TurnResult
			for range c.calls {
				r, err := s.TakeTurn(t.Context(), 7, now.Add(c.later), 10, 30, 2*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				got = r
			}
			if got != c.want {
				t.Fatalf("last of %d calls %s later = %+v, want %+v", c.calls, c.later, got, c.want)
			}
		})
	}
}

func TestTakeTurnRejectsBadLimits(t *testing.T) {
	s := NewStore(redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"}))
	cases := []struct {
		name        string
		rate, burst int
		wantErr     string
	}{
		{"zero rate", 0, 30, "turn: rate 0, burst 30"},
		{"zero burst", 10, 0, "turn: rate 10, burst 0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := s.TakeTurn(t.Context(), 7, time.Unix(0, 0), c.rate, c.burst, time.Second)
			if err == nil || err.Error() != c.wantErr {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
		})
	}
}
