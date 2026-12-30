package recordexports

import (
	"reflect"
	"testing"
	"time"
)

func TestInWindow(t *testing.T) {
	cases := []struct {
		name       string
		now        time.Time
		start, end string
		want       bool
	}{
		{"one minute before the window opens is outside", time.Date(2026, 12, 22, 2, 59, 0, 0, time.UTC), "03:00", "06:00", false},
		{"the opening minute is inside", time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC), "03:00", "06:00", true},
		{"the closing minute is outside", time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC), "03:00", "06:00", false},
		{"a window across midnight covers the small hours", time.Date(2026, 12, 22, 0, 30, 0, 0, time.UTC), "23:00", "05:00", true},
		{"a window across midnight closes at its end", time.Date(2026, 12, 22, 5, 0, 0, 0, time.UTC), "23:00", "05:00", false},
		{"a window across midnight is closed at noon", time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), "23:00", "05:00", false},
		{"equal start and end is open all day", time.Date(2026, 12, 22, 17, 45, 0, 0, time.UTC), "04:00", "04:00", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := inWindow(c.now, c.start, c.end, time.UTC); got != c.want {
				t.Fatalf("inWindow(%s, %s, %s) = %v, want %v", c.now.Format(time.RFC3339), c.start, c.end, got, c.want)
			}
		})
	}
}

func TestInWindowUsesTheGivenZone(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if got := inWindow(time.Date(2026, 12, 21, 19, 30, 0, 0, time.UTC), "03:00", "06:00", shanghai); got != true {
		t.Fatalf("19:30Z is 03:30 in Shanghai, inWindow = %v, want true", got)
	}
}

func TestNextOpen(t *testing.T) {
	cases := []struct {
		name       string
		now        time.Time
		start, end string
		want       *time.Time
	}{
		{"after today's window closes, the next opening is tomorrow", time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC), "03:00", "06:00",
			new(time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC))},
		{"before today's window, the next opening is today", time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC), "03:00", "06:00",
			new(time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC))},
		{"at the opening minute, the next opening is tomorrow", time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC), "03:00", "06:00",
			new(time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC))},
		{"an all-day window never opens", time.Date(2026, 12, 22, 7, 0, 0, 0, time.UTC), "04:00", "04:00", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := nextOpen(c.now, c.start, c.end, time.UTC)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("nextOpen = %v, want %v", got, c.want)
			}
		})
	}
}

func TestPeriodBounds(t *testing.T) {
	cases := []struct {
		name             string
		now              time.Time
		period           string
		wantStart, wantN time.Time
	}{
		{"a week runs Monday to Monday", time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC), PeriodWeek,
			time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)},
		{"a day runs midnight to midnight", time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC), PeriodDay,
			time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start, next := periodBounds(c.now, c.period, time.UTC)
			if !start.Equal(c.wantStart) || !next.Equal(c.wantN) {
				t.Fatalf("periodBounds = %s .. %s, want %s .. %s", start.Format(time.RFC3339), next.Format(time.RFC3339),
					c.wantStart.Format(time.RFC3339), c.wantN.Format(time.RFC3339))
			}
		})
	}
}

func TestSafeFileName(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"path and shell characters become underscores", "a/b:c*?", "a_b_c__"},
		{"backslash, quote, angle brackets and pipe become underscores", `a\b"c<d>e|f`, "a_b_c_d_e_f"},
		{"control characters become underscores", "a\nb\x7fc", "a_b_c"},
		{"other text is kept", "测试群 2026-12-30.zip", "测试群 2026-12-30.zip"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := safeFileName(c.in); got != c.want {
				t.Fatalf("safeFileName(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestCheckSettings(t *testing.T) {
	valid := Settings{WindowStart: "03:00", WindowEnd: "06:00", Concurrency: 1, BatchGapMinutes: 5,
		LimitCount: 1, LimitPeriod: "day", TTLDays: 7, MaxBytes: 2147483648}
	with := func(f func(*Settings)) Settings {
		s := valid
		f(&s)
		return s
	}
	cases := []struct {
		name string
		in   Settings
		want []FieldError
	}{
		{"valid settings have no errors", valid, nil},
		{"concurrency 8 is the maximum", with(func(s *Settings) { s.Concurrency = 8 }), nil},
		{"concurrency 9 is out of range", with(func(s *Settings) { s.Concurrency = 9 }),
			[]FieldError{{Field: "concurrency", Code: "out_of_range"}}},
		{"a one-digit hour is an invalid format", with(func(s *Settings) { s.WindowStart = "3:00" }),
			[]FieldError{{Field: "window_start", Code: "invalid_format"}}},
		{"hour 24 is an invalid format", with(func(s *Settings) { s.WindowEnd = "24:00" }),
			[]FieldError{{Field: "window_end", Code: "invalid_format"}}},
		{"unlimited export count is allowed", with(func(s *Settings) { s.LimitCount = -1 }), nil},
		{"an unknown period is out of range", with(func(s *Settings) { s.LimitPeriod = "month" }),
			[]FieldError{{Field: "limit_period", Code: "out_of_range"}}},
		{"every bad field is reported in order", Settings{WindowStart: "x", WindowEnd: "y", Concurrency: 0, BatchGapMinutes: 121,
			LimitCount: 101, LimitPeriod: "", TTLDays: 31, MaxBytes: 104857599},
			[]FieldError{
				{Field: "window_start", Code: "invalid_format"},
				{Field: "window_end", Code: "invalid_format"},
				{Field: "concurrency", Code: "out_of_range"},
				{Field: "batch_gap_minutes", Code: "out_of_range"},
				{Field: "limit_count", Code: "out_of_range"},
				{Field: "limit_period", Code: "out_of_range"},
				{Field: "ttl_days", Code: "out_of_range"},
				{Field: "max_bytes", Code: "out_of_range"},
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := checkSettings(c.in); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("checkSettings = %#v, want %#v", got, c.want)
			}
		})
	}
}
