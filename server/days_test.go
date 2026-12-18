package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAllowedDaysGating(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	// Thursday Dec 17, 2026, 10:00 AM ET
	st, now, calls := newTestStore(t, time.Date(2026, 12, 17, 10, 0, 0, 0, loc), "https://example.com/hook")

	cfg := st.Snapshot().Config
	if len(cfg.AllowedDays) != 7 {
		t.Fatalf("default should allow all 7 days, got %v", cfg.AllowedDays)
	}
	// Allow every day except Thursday (4).
	cfg.AllowedDays = []int{0, 1, 2, 3, 5, 6}
	if err := st.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}

	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = now.Add(1 * time.Minute)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	*now = now.Add(15 * time.Minute)
	res, _ := st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.Triggered || *calls != 0 {
		t.Fatalf("Thursday is disabled, should not trigger, got %+v calls=%d", res, *calls)
	}
	snap := st.Snapshot()
	if snap.TodayAllowed || snap.SkipReason == "" {
		t.Fatalf("expected today_allowed=false with a skip reason, got %+v / %q", snap.TodayAllowed, snap.SkipReason)
	}
	skips := 0
	for _, e := range snap.Events {
		if e.Kind == "state" && len(e.Message) > 18 && e.Message[:18] == "Auto clean skipped" {
			skips++
		}
	}
	if skips != 1 {
		t.Fatalf("expected exactly one skip event, got %d", skips)
	}

	// Friday Dec 18 is enabled: the pending departure should trigger.
	*now = time.Date(2026, 12, 18, 10, 0, 0, 0, loc)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if !res.Triggered || *calls != 1 {
		t.Fatalf("Friday is enabled, expected trigger, got %+v calls=%d", res, *calls)
	}
}

func TestAllowedDaysLegacyStateDefaultsToAllDays(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	path := filepath.Join(t.TempDir(), "state.json")
	legacy := `{"config":{"enabled":true,"threshold_cm":180,"hysteresis_minutes":10,"window_start":"09:00","window_end":"18:00","once_per_day":true,"alexa_webhook_url":"","alexa_webhook_method":"GET"},"bay_state":"unknown","events":[]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(path, DefaultConfig("", "GET"), loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Snapshot().Config.AllowedDays; len(got) != 7 {
		t.Fatalf("legacy state without allowed_days should default to all days, got %v", got)
	}

	// Explicit empty list stays empty (no days enabled).
	cfg := st.Snapshot().Config
	cfg.AllowedDays = []int{}
	if err := st.UpdateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	st2, err := NewStore(path, DefaultConfig("", "GET"), loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := st2.Snapshot().Config.AllowedDays; got == nil || len(got) != 0 {
		t.Fatalf("explicit empty allowed_days should persist as empty, got %#v", got)
	}
}
