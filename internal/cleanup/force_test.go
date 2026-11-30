package cleanup

import (
	"testing"
	"time"
)

func TestFileAgeLowersTheConfiguredAgeOnlyWhenForced(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		name       string
		configured time.Duration
		force      bool
		want       time.Duration
	}{
		{"not forced keeps the configured age", day, false, day},
		{"forced lowers a long age to the minimum", day, true, forceFileAge},
		{"forced never raises a short age", 10 * time.Minute, true, 10 * time.Minute},
		{"forced with no age configured keeps 0", 0, true, 0},
	} {
		if got := fileAge(c.configured, c.force); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
