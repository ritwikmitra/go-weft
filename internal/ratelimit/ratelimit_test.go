package ratelimit

import "testing"

func TestNew(t *testing.T) {
	if New(0, 5) != nil || New(-1, 5) != nil {
		t.Fatal("non-positive rate built a limiter")
	}
	for _, tc := range []struct {
		rate  float64
		burst int
		want  int
	}{{0.5, 0, 1}, {1, 0, 1}, {50, 0, 50}, {50, 7, 7}, {50, -1, 50}} {
		if got := New(tc.rate, tc.burst).Burst(); got != tc.want {
			t.Errorf("New(%v, %d).Burst() = %d, want %d", tc.rate, tc.burst, got, tc.want)
		}
	}
}
