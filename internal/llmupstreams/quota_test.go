package llmupstreams

import (
	"reflect"
	"testing"
	"time"

	// The zones below must load on machines and images without system zoneinfo.
	_ "time/tzdata"

	"github.com/madousho-ai/madoumaki/internal/store"
)

func mustLoadLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load location %s: %v", name, err)
	}
	return loc
}

func TestPeriodBounds(t *testing.T) {
	cases := []struct {
		name      string
		now       time.Time
		period    string
		zone      string
		wantStart string
		wantNext  string
	}{
		{
			name:      "last minute of Sunday still belongs to the week that started on Monday",
			now:       time.Date(2026, 12, 27, 23, 59, 0, 0, time.UTC),
			period:    QuotaPeriodWeek,
			zone:      "UTC",
			wantStart: "2026-12-21T00:00:00Z",
			wantNext:  "2026-12-28T00:00:00Z",
		},
		{
			name:      "Monday midnight opens a new week that crosses the year end",
			now:       time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC),
			period:    QuotaPeriodWeek,
			zone:      "UTC",
			wantStart: "2026-12-28T00:00:00Z",
			wantNext:  "2027-01-04T00:00:00Z",
		},
		{
			name:      "week is cut at local midnight, not UTC midnight",
			now:       time.Date(2026, 12, 27, 16, 30, 0, 0, time.UTC),
			period:    QuotaPeriodWeek,
			zone:      "Asia/Shanghai",
			wantStart: "2026-12-28T00:00:00+08:00",
			wantNext:  "2027-01-04T00:00:00+08:00",
		},
		{
			name:      "month runs from the 1st to the 1st of the next year",
			now:       time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
			period:    QuotaPeriodMonth,
			zone:      "UTC",
			wantStart: "2026-12-01T00:00:00Z",
			wantNext:  "2027-01-01T00:00:00Z",
		},
		{
			name:      "week spanning a DST start keeps both offsets",
			now:       time.Date(2026, 3, 29, 10, 0, 0, 0, time.UTC),
			period:    QuotaPeriodWeek,
			zone:      "Europe/Berlin",
			wantStart: "2026-03-23T00:00:00+01:00",
			wantNext:  "2026-03-30T00:00:00+02:00",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, next := PeriodBounds(c.now, c.period, mustLoadLocation(t, c.zone))
			if got := start.Format(time.RFC3339); got != c.wantStart {
				t.Errorf("start = %s, want %s", got, c.wantStart)
			}
			if got := next.Format(time.RFC3339); got != c.wantNext {
				t.Errorf("next = %s, want %s", got, c.wantNext)
			}
		})
	}
}

func TestDayStart(t *testing.T) {
	cases := []struct {
		name string
		y    int
		m    time.Month
		d    int
		zone string
		want string
	}{
		{
			name: "day whose midnight is skipped by DST starts at 01:00",
			y:    2026, m: time.March, d: 8,
			zone: "America/Havana",
			want: "2026-03-08T01:00:00-04:00",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DayStart(c.y, c.m, c.d, mustLoadLocation(t, c.zone)).Format(time.RFC3339)
			if got != c.want {
				t.Errorf("DayStart = %s, want %s", got, c.want)
			}
		})
	}
}

func TestEffectiveQuota(t *testing.T) {
	defaultCalls100 := store.LLMUpstream{QuotaUnit: new(QuotaUnitCalls), QuotaPeriod: new(QuotaPeriodWeek), QuotaLimit: new(int64(100))}
	cases := []struct {
		name     string
		upstream store.LLMUpstream
		ex       *store.LLMUpstreamGroupQuota
		want     QuotaLimit
	}{
		{
			name:     "exception with limit 0 blocks the group",
			upstream: defaultCalls100,
			ex:       &store.LLMUpstreamGroupQuota{QuotaUnit: new(QuotaUnitCalls), QuotaPeriod: new(QuotaPeriodWeek), QuotaLimit: new(int64(0))},
			want:     QuotaLimit{Kind: QuotaKindZero},
		},
		{
			name:     "exception with every field empty is unlimited and does not fall back to the default",
			upstream: defaultCalls100,
			ex:       &store.LLMUpstreamGroupQuota{},
			want:     QuotaLimit{Kind: QuotaKindUnlimited},
		},
		{
			name:     "default limit 0 without exception is a limited quota of 0",
			upstream: store.LLMUpstream{QuotaUnit: new(QuotaUnitCalls), QuotaPeriod: new(QuotaPeriodWeek), QuotaLimit: new(int64(0))},
			ex:       nil,
			want:     QuotaLimit{Kind: QuotaKindLimited, Unit: QuotaUnitCalls, Period: QuotaPeriodWeek, Limit: 0},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EffectiveQuota(c.upstream, c.ex); got != c.want {
				t.Errorf("EffectiveQuota = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestExhaustedMeters(t *testing.T) {
	tokens := QuotaLimit{Kind: QuotaKindLimited, Unit: QuotaUnitTokens, Period: QuotaPeriodWeek, InputTokens: 100, OutputTokens: -1, CacheTokens: 50}
	cases := []struct {
		name          string
		used          store.UsageTotals
		wantMeters    []QuotaMeter
		wantExhausted *QuotaMeter
	}{
		{
			name:       "one below every limit and unlimited output is not exhausted",
			used:       store.UsageTotals{InputTokens: 99, OutputTokens: 9999, CacheTokens: 49},
			wantMeters: []QuotaMeter{{"input_tokens", 100, 99}, {"cache_tokens", 50, 49}},
		},
		{
			name:          "reaching the input limit exhausts input_tokens",
			used:          store.UsageTotals{InputTokens: 100},
			wantMeters:    []QuotaMeter{{"input_tokens", 100, 100}, {"cache_tokens", 50, 0}},
			wantExhausted: &QuotaMeter{"input_tokens", 100, 100},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ms := tokens.Meters(c.used)
			if !reflect.DeepEqual(ms, c.wantMeters) {
				t.Errorf("Meters = %+v, want %+v", ms, c.wantMeters)
			}
			if got := exhausted(ms); !reflect.DeepEqual(got, c.wantExhausted) {
				t.Errorf("exhausted = %+v, want %+v", got, c.wantExhausted)
			}
		})
	}
}
