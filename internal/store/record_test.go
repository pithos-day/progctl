package store

import (
	"testing"
	"time"
)

func TestETA(t *testing.T) {
	start := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	total := func(n int64) *int64 { return &n }
	for _, c := range []struct {
		name    string
		state   string
		done    int64
		total   *int64
		elapsed time.Duration
		want    *int64
	}{
		{"平均の速さで残りを割る", StateRunning, 1, total(4), 100 * time.Second, total(300)},
		{"四捨五入する", StateRunning, 3, total(4), 10 * time.Second, total(3)},
		{"done が total 以上なら 0", StateRunning, 5, total(4), 10 * time.Second, total(0)},
		{"total がなければ null", StateRunning, 1, nil, 10 * time.Second, nil},
		{"done が 0 なら null", StateRunning, 0, total(4), 10 * time.Second, nil},
		{"1 秒未満なら null", StateRunning, 1, total(4), 500 * time.Millisecond, nil},
		{"running 以外なら null", StateStale, 1, total(4), 10 * time.Second, nil},
		{"桁あふれするなら null", StateRunning, 1, total(1 << 62), 1000 * time.Hour, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &Record{State: c.state, Done: c.done, Total: c.total, StartedAt: start}
			got := eta(r, start.Add(c.elapsed))
			switch {
			case c.want == nil && got != nil:
				t.Errorf("eta = %d, want null", *got)
			case c.want != nil && (got == nil || *got != *c.want):
				t.Errorf("eta = %v, want %d", got, *c.want)
			}
		})
	}
}
