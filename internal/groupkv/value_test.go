package groupkv

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func run(t *testing.T, name, stored string, args ...string) (Result, error) {
	t.Helper()
	cmd, ok := Lookup(name)
	if !ok {
		t.Fatalf("no command %s", name)
	}
	bs := [][]byte{[]byte("k")}
	for _, a := range args {
		bs = append(bs, []byte(a))
	}
	r, _, _, err := apply(cmd, bs, &keyState{Type: typeString, Value: []byte(stored), Items: 1}, nil, now)
	return r, err
}

func reason(err error) string {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Reason
	}
	if err != nil {
		return "unexpected: " + err.Error()
	}
	return ""
}

func TestStoredValueAsNumberAndBool(t *testing.T) {
	cases := []struct {
		name, stored string
		number, bool any
	}{
		{"zero is the number 0 and false", "0", int64(0), false},
		{"one is the number 1 and true", "1", int64(1), true},
		{"leading zeros still read as a number", "007", int64(7), nil},
		{"a plus sign is not a number", "+5", nil, nil},
		{"a decimal is a float", "1.5", 1.5, nil},
		{"a trailing dot is not a number", "1.", nil, nil},
		{"the largest int64 is kept exactly", "9223372036854775807", int64(9223372036854775807), nil},
		{"true is a bool but not a number", "true", nil, true},
		{"TRUE is neither", "TRUE", nil, nil},
		{"FALSE is neither", "FALSE", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := run(t, "GET", c.stored)
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"exists": true, "value": c.stored, "number": c.number, "bool": c.bool, "full": false}
			if !reflect.DeepEqual(r.Fields, want) {
				t.Fatalf("GET %q = %#v, want %#v", c.stored, r.Fields, want)
			}
		})
	}
}

func TestIncrementStoredValue(t *testing.T) {
	cases := []struct {
		name, cmd, stored string
		args              []string
		want              any
		wantReason        string
	}{
		{"zero can be incremented", "INCR", "0", nil, int64(1), ""},
		{"leading zeros cannot be incremented", "INCR", "007", nil, nil, "kv_not_integer"},
		{"a single leading zero cannot be incremented", "INCR", "07", nil, nil, "kv_not_integer"},
		{"a plus sign cannot be incremented", "INCR", "+5", nil, nil, "kv_not_integer"},
		{"a decimal cannot be incremented", "INCR", "1.5", nil, nil, "kv_not_integer"},
		{"the largest int64 overflows on increment", "INCR", "9223372036854775807", nil, nil, "kv_overflow"},
		{"the largest int64 is an integer that can be decremented", "DECR", "9223372036854775807", nil, int64(9223372036854775806), ""},
		{"the smallest int64 overflows on decrement", "DECR", "-9223372036854775808", nil, nil, "kv_overflow"},
		{"DECRBY the smallest int64 overflows", "DECRBY", "0", []string{"-9223372036854775808"}, nil, "kv_overflow"},
		{"INCRBY a non-integer amount fails", "INCRBY", "1", []string{"2.0"}, nil, "kv_not_integer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := run(t, c.cmd, c.stored, c.args...)
			if got := reason(err); got != c.wantReason {
				t.Fatalf("%s %q error = %q, want %q", c.cmd, c.stored, got, c.wantReason)
			}
			if got := r.Fields["value"]; got != c.want {
				t.Fatalf("%s %q value = %#v, want %#v", c.cmd, c.stored, got, c.want)
			}
		})
	}
}

func TestParsePositive(t *testing.T) {
	cases := []struct {
		name, in string
		want     time.Duration
		wantOK   bool
	}{
		{"sixty seconds is a minute", "60", time.Minute, true},
		{"one is the smallest", "1", time.Second, true},
		{"zero is rejected", "0", 0, false},
		{"negative is rejected", "-1", 0, false},
		{"a plus sign is rejected", "+1", 0, false},
		{"leading zeros are rejected", "060", 0, false},
		{"text is rejected", "abc", 0, false},
		{"more seconds than fit the cap is rejected", "4611686019", 0, false},
		{"the most seconds that fit the cap is accepted", "4611686018", 4611686018 * time.Second, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := ParsePositive([]byte(c.in), time.Second)
			if got != c.want || ok != c.wantOK {
				t.Fatalf("ParsePositive(%q) = %v, %v, want %v, %v", c.in, got, ok, c.want, c.wantOK)
			}
		})
	}
}

func TestCheckParamKey(t *testing.T) {
	set, _ := Lookup("SET")
	cases := []struct {
		name, in, want string
	}{
		{"256 bytes is the maximum key", strings.Repeat("a", 256), ""},
		{"257 bytes is too large", strings.Repeat("a", 257), "kv_too_large"},
		{"a space is invalid", "a b", "kv_key_invalid"},
		{"a control character is invalid", "a\x00b", "kv_key_invalid"},
		{"invalid UTF-8 is invalid", "a\xff", "kv_key_invalid"},
		{"empty is rejected", "", "kv_key_empty"},
		{"Chinese is valid", "用户:42", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CheckParam(set, 0, []byte(c.in)); got != c.want {
				t.Fatalf("CheckParam(key %q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestCheckParamOtherParams(t *testing.T) {
	set, _ := Lookup("SET")
	incrby, _ := Lookup("INCRBY")
	cases := []struct {
		name string
		cmd  Command
		i    int
		in   string
		want string
	}{
		{"a 4096 byte value fits", set, 1, strings.Repeat("v", 4096), ""},
		{"a 4097 byte value is too large", set, 1, strings.Repeat("v", 4097), "kv_too_large"},
		{"a value may contain spaces", set, 1, "a b", ""},
		{"an amount must be an integer", incrby, 1, "1.5", "kv_not_integer"},
		{"a negative amount is an integer", incrby, 1, "-3", ""},
		{"a parameter index past the end is not checked", set, 2, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CheckParam(c.cmd, c.i, []byte(c.in)); got != c.want {
				t.Fatalf("CheckParam(%s, %d) = %q, want %q", c.cmd.Name, c.i, got, c.want)
			}
		})
	}
}
