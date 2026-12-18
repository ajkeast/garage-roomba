package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

func newTestStore(t *testing.T, start time.Time, webhookURL string) (*Store, *time.Time, *int) {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	now := start
	calls := 0
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := NewStore(path, DefaultConfig(webhookURL, "GET"), loc)
	if err != nil {
		t.Fatal(err)
	}
	st.nowFn = func() time.Time { return now }
	st.triggerFn = func(method, u string) error {
		calls++
		return nil
	}
	return st, &now, &calls
}

func TestHysteresisAndGlitchRecovery(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	// 10:00 AM ET
	st, now, calls := newTestStore(t, time.Date(2026, 12, 17, 10, 0, 0, 0, loc), "https://example.com/hook")

	// Car present
	res, err := st.ProcessReading(ReadingInput{DistanceCm: f64(120), SensorMode: "i2c"})
	if err != nil || res.BayState != BayCarPresent || res.Triggered {
		t.Fatalf("expected car_present, got %+v err=%v", res, err)
	}

	// Bay becomes empty at 10:05
	*now = now.Add(5 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.BayState != BayEmpty || res.Triggered || res.HysteresisRemaining != 600 {
		t.Fatalf("expected bay_empty with 600s remaining, got %+v", res)
	}

	// 5 minutes later: glitch shows car back at 10:10 -> resets hysteresis
	*now = now.Add(5 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	if res.BayState != BayCarPresent || res.HysteresisRemaining != 0 {
		t.Fatalf("expected glitch recovery to car_present, got %+v", res)
	}

	// Empty again at 10:11
	*now = now.Add(1 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(260)})
	if res.Triggered {
		t.Fatalf("should not trigger immediately after glitch")
	}

	// Null read error at 10:15 should NOT reset hysteresis
	*now = now.Add(4 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: nil})
	if res.BayState != BayEmpty || res.HysteresisRemaining != 360 {
		t.Fatalf("null reading should preserve empty state and countdown, got %+v", res)
	}

	// 9m 59s since 10:11 -> still not triggered
	*now = now.Add(5*time.Minute + 59*time.Second)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(260)})
	if res.Triggered || *calls != 0 {
		t.Fatalf("should not trigger before 10m elapsed, got %+v calls=%d", res, *calls)
	}

	// 10m 00s since 10:11 -> triggers!
	*now = now.Add(1 * time.Second)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(260)})
	if !res.Triggered || res.DryRun || *calls != 1 {
		t.Fatalf("expected trigger at 10m, got %+v calls=%d", res, *calls)
	}
}

func TestTimeWindowBoundariesET(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	// 8:45 AM ET (before 09:00 window)
	st, now, calls := newTestStore(t, time.Date(2026, 12, 17, 8, 45, 0, 0, loc), "https://example.com/hook")

	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = time.Date(2026, 12, 17, 8, 46, 0, 0, loc)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})

	// 8:59 AM ET (13 min empty, still outside 09:00-18:00)
	*now = time.Date(2026, 12, 17, 8, 59, 0, 0, loc)
	res, _ := st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.Triggered || *calls != 0 {
		t.Fatalf("should not trigger before 09:00 ET")
	}

	// 9:00 AM ET (inclusive start) -> triggers
	*now = time.Date(2026, 12, 17, 9, 0, 0, 0, loc)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if !res.Triggered || *calls != 1 {
		t.Fatalf("expected trigger at 09:00 ET, got %+v", res)
	}

	// Test exclusive end at 18:00 ET (next day)
	*now = time.Date(2026, 12, 18, 17, 45, 0, 0, loc)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = time.Date(2026, 12, 18, 17, 46, 0, 0, loc)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	*now = time.Date(2026, 12, 18, 18, 0, 0, 0, loc)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.Triggered || *calls != 1 {
		t.Fatalf("should not trigger at 18:00 ET (end of window)")
	}
}

func TestOncePerDayAndKillSwitch(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	st, now, calls := newTestStore(t, time.Date(2026, 12, 17, 10, 0, 0, 0, loc), "")

	// First trip -> dry run trigger
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = now.Add(1 * time.Minute)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	*now = now.Add(10 * time.Minute)
	res, _ := st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if !res.Triggered || !res.DryRun || *calls != 0 {
		t.Fatalf("expected dry-run trigger, got %+v", res)
	}

	// Second trip same day -> blocked by once_per_day
	*now = now.Add(30 * time.Minute)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = now.Add(1 * time.Minute)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	*now = now.Add(10 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.Triggered {
		t.Fatalf("expected once_per_day to block second auto trigger")
	}

	// Next day, with master switch OFF -> blocked
	_ = st.SetEnabled(false)
	*now = time.Date(2026, 12, 18, 10, 0, 0, 0, loc)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(100)})
	*now = now.Add(1 * time.Minute)
	_, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	*now = now.Add(15 * time.Minute)
	res, _ = st.ProcessReading(ReadingInput{DistanceCm: f64(250)})
	if res.Triggered {
		t.Fatalf("expected kill switch OFF to block trigger")
	}
}

func TestHTTPAuthAndWebhook(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	webhookHits := 0
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits++
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	st, err := NewStore(filepath.Join(t.TempDir(), "state.json"), DefaultConfig(wh.URL, "GET"), loc)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(st, "dev-secret", "admin-pass", "session-key")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Routes()

	// Health is open
	req := httptest.NewRequest("GET", "/health", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("health expected 200, got %d", rr.Code)
	}

	// Reading without token -> 401
	req = httptest.NewRequest("POST", "/api/reading", strings.NewReader(`{"distance_cm":150}`))
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rr.Code)
	}

	// Reading with valid token -> 200
	req = httptest.NewRequest("POST", "/api/reading", strings.NewReader(`{"distance_cm":150,"sensor_mode":"i2c","rssi":-52,"wifi_ssid":"HomeWiFi","uptime_s":42}`))
	req.Header.Set("Authorization", "Bearer dev-secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d body=%s", rr.Code, rr.Body.String())
	}

	// Dashboard without session -> redirect to /login
	req = httptest.NewRequest("GET", "/", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther || rr.Header().Get("Location") != "/login" {
		t.Fatalf("expected redirect to /login, got %d %s", rr.Code, rr.Header().Get("Location"))
	}

	// Login with valid password -> cookie
	form := url.Values{"password": {"admin-pass"}}
	req = httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusSeeOther || len(rr.Result().Cookies()) == 0 {
		t.Fatalf("expected login cookie, got %d", rr.Code)
	}
	cookie := rr.Result().Cookies()[0]

	// Manual clean triggers real HTTP webhook
	req = httptest.NewRequest("POST", "/api/clean-now", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || webhookHits != 1 {
		t.Fatalf("expected manual clean 200 + 1 webhook hit, got %d hits=%d", rr.Code, webhookHits)
	}

	// Verify status endpoint returns snapshot
	req = httptest.NewRequest("GET", "/api/status", nil)
	req.AddCookie(cookie)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rr.Code)
	}
	var snap StatusSnapshot
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	if snap.WiFiSSID != "HomeWiFi" || snap.BayState != BayCarPresent {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}
