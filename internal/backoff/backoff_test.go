package backoff

import (
	"testing"
	"time"
)

func TestDelay(t *testing.T) {
	cases := []struct {
		name  string
		retry int
		want  time.Duration
	}{
		{"first retry waits the base", 1, time.Second},
		{"second retry doubles", 2, 2 * time.Second},
		{"third retry doubles again", 3, 4 * time.Second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Delay(time.Second, c.retry); got != c.want {
				t.Errorf("Delay(1s, %d) = %v, want %v", c.retry, got, c.want)
			}
		})
	}
}
