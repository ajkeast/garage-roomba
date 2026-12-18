package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxEvents        = 50
	OfflineThreshold = 5 * time.Minute
	BayUnknown       = "unknown"
	BayCarPresent    = "car_present"
	BayEmpty         = "bay_empty"
)

type Config struct {
	Enabled            bool    `json:"enabled"`
	ThresholdCm        float64 `json:"threshold_cm"`
	HysteresisMinutes  int     `json:"hysteresis_minutes"`
	WindowStart        string  `json:"window_start"`
	WindowEnd          string  `json:"window_end"`
	OncePerDay         bool    `json:"once_per_day"`
	AlexaWebhookURL    string  `json:"alexa_webhook_url"`
	AlexaWebhookMethod string  `json:"alexa_webhook_method"`
	// Weekdays auto clean may run, 0 = Sunday .. 6 = Saturday (Go time.Weekday).
	// nil means not set and is treated as every day; an empty list means no days.
	AllowedDays []int `json:"allowed_days"`
}

type Event struct {
	Time    time.Time `json:"time"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
}

type PersistedState struct {
	Config                 Config     `json:"config"`
	BayState               string     `json:"bay_state"`
	HadCarSinceLastTrigger bool       `json:"had_car_since_last_trigger"`
	EmptySince             *time.Time `json:"empty_since,omitempty"`
	LastReadingAt          *time.Time `json:"last_reading_at,omitempty"`
	LastDistanceCm         *float64   `json:"last_distance_cm,omitempty"`
	SensorMode             string     `json:"sensor_mode,omitempty"`
	RSSI                   int        `json:"rssi"`
	WiFiSSID               string     `json:"wifi_ssid,omitempty"`
	UptimeS                int64      `json:"uptime_s"`
	LastCleanAt            *time.Time `json:"last_clean_at,omitempty"`
	LastAutoTriggerDate    string     `json:"last_auto_trigger_date,omitempty"`
	LastDaySkipLogDate     string     `json:"last_day_skip_log_date,omitempty"`
	Events                 []Event    `json:"events"`
}

type ReadingInput struct {
	DistanceCm *float64 `json:"distance_cm"`
	SensorMode string   `json:"sensor_mode"`
	RSSI       int      `json:"rssi"`
	WiFiSSID   string   `json:"wifi_ssid"`
	UptimeS    int64    `json:"uptime_s"`
}

type ReadingResult struct {
	BayState            string  `json:"bay_state"`
	Triggered           bool    `json:"triggered"`
	DryRun              bool    `json:"dry_run"`
	Enabled             bool    `json:"enabled"`
	ThresholdCm         float64 `json:"threshold_cm"`
	HysteresisRemaining int     `json:"hysteresis_remaining_s"`
	TriggerError        string  `json:"trigger_error,omitempty"`
}

type TriggerFunc func(method, url string) error

type Store struct {
	mu        sync.Mutex
	path      string
	loc       *time.Location
	nowFn     func() time.Time
	triggerFn TriggerFunc
	state     PersistedState
}

func allDays() []int { return []int{0, 1, 2, 3, 4, 5, 6} }

func dayAllowed(days []int, wd time.Weekday) bool {
	if days == nil {
		return true
	}
	for _, d := range days {
		if d == int(wd) {
			return true
		}
	}
	return false
}

func normalizeDays(days []int) ([]int, error) {
	if days == nil {
		return allDays(), nil
	}
	seen := map[int]bool{}
	out := []int{}
	for _, d := range days {
		if d < 0 || d > 6 {
			return nil, fmt.Errorf("allowed_days values must be 0 (Sunday) through 6 (Saturday)")
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Ints(out)
	return out, nil
}

func DefaultConfig(webhookURL, webhookMethod string) Config {
	m := strings.ToUpper(strings.TrimSpace(webhookMethod))
	if m != http.MethodPost {
		m = http.MethodGet
	}
	return Config{
		Enabled:            true,
		ThresholdCm:        180,
		HysteresisMinutes:  10,
		WindowStart:        "09:00",
		WindowEnd:          "18:00",
		OncePerDay:         true,
		AllowedDays:        allDays(),
		AlexaWebhookURL:    strings.TrimSpace(webhookURL),
		AlexaWebhookMethod: m,
	}
}

func DefaultTriggerFunc(client *http.Client) TriggerFunc {
	return func(method, url string) error {
		if client == nil {
			client = &http.Client{Timeout: 10 * time.Second}
		}
		req, err := http.NewRequest(method, url, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
		}
		return nil
	}
}

func NewStore(path string, defaultCfg Config, loc *time.Location) (*Store, error) {
	if loc == nil {
		var err error
		loc, err = time.LoadLocation("America/New_York")
		if err != nil {
			return nil, fmt.Errorf("load timezone: %w", err)
		}
	}
	s := &Store{
		path:      path,
		loc:       loc,
		nowFn:     time.Now,
		triggerFn: DefaultTriggerFunc(nil),
		state: PersistedState{
			Config:   defaultCfg,
			BayState: BayUnknown,
			Events:   []Event{},
		},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	if s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read state: %w", err)
	}
	var loaded PersistedState
	if err := json.Unmarshal(data, &loaded); err != nil {
		return fmt.Errorf("parse state: %w", err)
	}
	if loaded.BayState == "" {
		loaded.BayState = BayUnknown
	}
	if loaded.Config.ThresholdCm <= 0 {
		loaded.Config.ThresholdCm = 180
	}
	if loaded.Config.WindowStart == "" {
		loaded.Config.WindowStart = "09:00"
	}
	if loaded.Config.WindowEnd == "" {
		loaded.Config.WindowEnd = "18:00"
	}
	if loaded.Config.AlexaWebhookMethod == "" {
		loaded.Config.AlexaWebhookMethod = http.MethodGet
	}
	if loaded.Config.AllowedDays == nil {
		loaded.Config.AllowedDays = allDays()
	}
	// If env supplied a webhook URL and saved config is blank, seed it.
	if loaded.Config.AlexaWebhookURL == "" && s.state.Config.AlexaWebhookURL != "" {
		loaded.Config.AlexaWebhookURL = s.state.Config.AlexaWebhookURL
	}
	if loaded.Events == nil {
		loaded.Events = []Event{}
	}
	s.state = loaded
	return nil
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) addEventLocked(now time.Time, kind, msg string) {
	ev := Event{Time: now.UTC(), Kind: kind, Message: msg}
	s.state.Events = append([]Event{ev}, s.state.Events...)
	if len(s.state.Events) > MaxEvents {
		s.state.Events = s.state.Events[:MaxEvents]
	}
}

func parseHHMM(hhmm string) (int, error) {
	parts := strings.Split(strings.TrimSpace(hhmm), ":")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid time %q (want HH:MM)", hhmm)
	}
	var h, m int
	if _, err := fmt.Sscanf(parts[0], "%d", &h); err != nil || len(parts[0]) != 2 || h < 0 || h > 23 {
		return 0, fmt.Errorf("invalid hour in %q", hhmm)
	}
	if _, err := fmt.Sscanf(parts[1], "%d", &m); err != nil || len(parts[1]) != 2 || m < 0 || m > 59 {
		return 0, fmt.Errorf("invalid minute in %q", hhmm)
	}
	return h*60 + m, nil
}

func inTimeWindow(t time.Time, startStr, endStr string) bool {
	startMin, err1 := parseHHMM(startStr)
	endMin, err2 := parseHHMM(endStr)
	if err1 != nil || err2 != nil {
		return true
	}
	cur := t.Hour()*60 + t.Minute()
	if startMin == endMin {
		return true
	}
	if startMin < endMin {
		return cur >= startMin && cur < endMin
	}
	// Wrap-around window (e.g. 22:00 to 06:00)
	return cur >= startMin || cur < endMin
}

func (s *Store) hysteresisRemainingLocked(now time.Time) int {
	if s.state.BayState != BayEmpty || !s.state.HadCarSinceLastTrigger || s.state.EmptySince == nil || !s.state.Config.Enabled {
		return 0
	}
	need := time.Duration(s.state.Config.HysteresisMinutes) * time.Minute
	rem := need - now.Sub(*s.state.EmptySince)
	if rem <= 0 {
		return 0
	}
	return int(rem.Seconds() + 0.999)
}

func (s *Store) fireWebhookLocked(now time.Time, reason string) (dryRun bool, err error) {
	url := strings.TrimSpace(s.state.Config.AlexaWebhookURL)
	method := strings.ToUpper(strings.TrimSpace(s.state.Config.AlexaWebhookMethod))
	if method != http.MethodPost {
		method = http.MethodGet
	}
	if url == "" {
		s.addEventLocked(now, "dry_run", fmt.Sprintf("[DRY-RUN] %s (no Alexa webhook URL configured)", reason))
		return true, nil
	}
	if err := s.triggerFn(method, url); err != nil {
		s.addEventLocked(now, "error", fmt.Sprintf("%s webhook failed: %v", reason, err))
		return false, err
	}
	s.addEventLocked(now, "trigger", fmt.Sprintf("%s triggered Alexa webhook (%s)", reason, method))
	return false, nil
}

func (s *Store) ProcessReading(in ReadingInput) (ReadingResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	nowET := now.In(s.loc)

	s.state.LastReadingAt = &now
	s.state.LastDistanceCm = in.DistanceCm
	if in.SensorMode != "" {
		s.state.SensorMode = in.SensorMode
	}
	s.state.RSSI = in.RSSI
	if in.WiFiSSID != "" {
		s.state.WiFiSSID = in.WiFiSSID
	}
	s.state.UptimeS = in.UptimeS

	res := ReadingResult{
		BayState:    s.state.BayState,
		Enabled:     s.state.Config.Enabled,
		ThresholdCm: s.state.Config.ThresholdCm,
	}

	if in.DistanceCm == nil {
		// Sensor read error: keep existing bay state so a single glitch doesn't break hysteresis.
		res.HysteresisRemaining = s.hysteresisRemainingLocked(now)
		_ = s.saveLocked()
		return res, nil
	}

	dist := *in.DistanceCm
	carPresent := dist < s.state.Config.ThresholdCm

	if carPresent {
		if s.state.BayState != BayCarPresent {
			s.state.BayState = BayCarPresent
			s.addEventLocked(now, "state", fmt.Sprintf("Car detected (%.1f cm < %.0f cm)", dist, s.state.Config.ThresholdCm))
		}
		s.state.EmptySince = nil
		s.state.HadCarSinceLastTrigger = true
	} else {
		if s.state.BayState != BayEmpty {
			s.state.BayState = BayEmpty
			t := now
			s.state.EmptySince = &t
			s.addEventLocked(now, "state", fmt.Sprintf("Bay empty (%.1f cm >= %.0f cm)", dist, s.state.Config.ThresholdCm))
		}
		// Check auto-trigger conditions
		if s.state.Config.Enabled && s.state.HadCarSinceLastTrigger && s.state.EmptySince != nil {
			elapsed := now.Sub(*s.state.EmptySince)
			needed := time.Duration(s.state.Config.HysteresisMinutes) * time.Minute
			todayET := nowET.Format("2006-01-02")
			alreadyToday := s.state.Config.OncePerDay && s.state.LastAutoTriggerDate == todayET
			inWin := inTimeWindow(nowET, s.state.Config.WindowStart, s.state.Config.WindowEnd)

			dayOK := dayAllowed(s.state.Config.AllowedDays, nowET.Weekday())

			if elapsed >= needed && inWin && !alreadyToday && !dayOK && s.state.LastDaySkipLogDate != todayET {
				s.state.LastDaySkipLogDate = todayET
				s.addEventLocked(now, "state", fmt.Sprintf("Auto clean skipped: %s is not an enabled day", nowET.Weekday()))
			}
			if elapsed >= needed && inWin && !alreadyToday && dayOK {
				s.state.HadCarSinceLastTrigger = false
				s.state.LastAutoTriggerDate = todayET
				t := now
				s.state.LastCleanAt = &t
				dryRun, err := s.fireWebhookLocked(now, "Auto clean")
				res.Triggered = true
				res.DryRun = dryRun
				if err != nil {
					res.TriggerError = err.Error()
				}
			}
		}
	}

	res.BayState = s.state.BayState
	res.HysteresisRemaining = s.hysteresisRemainingLocked(now)
	if err := s.saveLocked(); err != nil {
		return res, err
	}
	return res, nil
}

func (s *Store) TriggerManualClean() (dryRun bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	t := now
	s.state.LastCleanAt = &t
	dryRun, trigErr := s.fireWebhookLocked(now, "Manual clean")
	_ = s.saveLocked()
	return dryRun, trigErr
}

func (s *Store) SetEnabled(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	if s.state.Config.Enabled != enabled {
		s.state.Config.Enabled = enabled
		label := "OFF (paused)"
		if enabled {
			label = "ON (active)"
		}
		s.addEventLocked(now, "config", fmt.Sprintf("Master switch turned %s", label))
	}
	return s.saveLocked()
}

func (s *Store) UpdateConfig(next Config) error {
	if next.ThresholdCm < 10 || next.ThresholdCm > 600 {
		return fmt.Errorf("threshold_cm must be between 10 and 600")
	}
	if next.HysteresisMinutes < 0 || next.HysteresisMinutes > 180 {
		return fmt.Errorf("hysteresis_minutes must be between 0 and 180")
	}
	if _, err := parseHHMM(next.WindowStart); err != nil {
		return fmt.Errorf("window_start: %w", err)
	}
	if _, err := parseHHMM(next.WindowEnd); err != nil {
		return fmt.Errorf("window_end: %w", err)
	}
	method := strings.ToUpper(strings.TrimSpace(next.AlexaWebhookMethod))
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return fmt.Errorf("alexa_webhook_method must be GET or POST")
	}
	next.AlexaWebhookMethod = method
	next.AlexaWebhookURL = strings.TrimSpace(next.AlexaWebhookURL)
	days, err := normalizeDays(next.AllowedDays)
	if err != nil {
		return err
	}
	next.AllowedDays = days

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	next.Enabled = s.state.Config.Enabled // Keep master switch controlled by toggle endpoint
	s.state.Config = next
	s.addEventLocked(now, "config", fmt.Sprintf("Settings updated (threshold %.0f cm, hysteresis %d min, window %s-%s ET)",
		next.ThresholdCm, next.HysteresisMinutes, next.WindowStart, next.WindowEnd))
	return s.saveLocked()
}

type StatusSnapshot struct {
	Config                 Config     `json:"config"`
	BayState               string     `json:"bay_state"`
	SensorOffline          bool       `json:"sensor_offline"`
	HadCarSinceLastTrigger bool       `json:"had_car_since_last_trigger"`
	EmptySinceET           string     `json:"empty_since_et"`
	HysteresisRemainingS   int        `json:"hysteresis_remaining_s"`
	InWindow               bool       `json:"in_window"`
	AlreadyTriggeredToday  bool       `json:"already_triggered_today"`
	TodayAllowed           bool       `json:"today_allowed"`
	SkipReason             string     `json:"skip_reason,omitempty"`
	LastReadingAtET        string     `json:"last_reading_at_et"`
	LastReadingAgeS        int        `json:"last_reading_age_s"`
	LastDistanceCm         *float64   `json:"last_distance_cm"`
	SensorMode             string     `json:"sensor_mode"`
	RSSI                   int        `json:"rssi"`
	WiFiSSID               string     `json:"wifi_ssid"`
	UptimeS                int64      `json:"uptime_s"`
	LastCleanAtET          string     `json:"last_clean_at_et"`
	ServerTimeET           string     `json:"server_time_et"`
	Events                 []EventOut `json:"events"`
}

type EventOut struct {
	TimeET  string `json:"time_et"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (s *Store) Snapshot() StatusSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.nowFn().UTC()
	nowET := now.In(s.loc)
	const tsFmt = "Jan 2, 3:04:05 PM MST"

	offline := true
	lastAge := -1
	lastReadingET := ""
	if s.state.LastReadingAt != nil {
		age := now.Sub(*s.state.LastReadingAt)
		lastAge = int(age.Seconds())
		offline = age > OfflineThreshold
		lastReadingET = s.state.LastReadingAt.In(s.loc).Format(tsFmt)
	}

	emptySinceET := ""
	if s.state.EmptySince != nil {
		emptySinceET = s.state.EmptySince.In(s.loc).Format(tsFmt)
	}

	lastCleanET := ""
	if s.state.LastCleanAt != nil {
		lastCleanET = s.state.LastCleanAt.In(s.loc).Format(tsFmt)
	}

	events := make([]EventOut, 0, len(s.state.Events))
	for _, e := range s.state.Events {
		events = append(events, EventOut{
			TimeET:  e.Time.In(s.loc).Format(tsFmt),
			Kind:    e.Kind,
			Message: e.Message,
		})
	}

	todayET := nowET.Format("2006-01-02")
	skipReason := ""
	if !dayAllowed(s.state.Config.AllowedDays, nowET.Weekday()) {
		skipReason = nowET.Weekday().String() + " is not an enabled day for auto clean"
	}
	return StatusSnapshot{
		Config:                 s.state.Config,
		BayState:               s.state.BayState,
		SensorOffline:          offline,
		HadCarSinceLastTrigger: s.state.HadCarSinceLastTrigger,
		EmptySinceET:           emptySinceET,
		HysteresisRemainingS:   s.hysteresisRemainingLocked(now),
		InWindow:               inTimeWindow(nowET, s.state.Config.WindowStart, s.state.Config.WindowEnd),
		AlreadyTriggeredToday:  s.state.Config.OncePerDay && s.state.LastAutoTriggerDate == todayET,
		TodayAllowed:           dayAllowed(s.state.Config.AllowedDays, nowET.Weekday()),
		SkipReason:             skipReason,
		LastReadingAtET:        lastReadingET,
		LastReadingAgeS:        lastAge,
		LastDistanceCm:         s.state.LastDistanceCm,
		SensorMode:             s.state.SensorMode,
		RSSI:                   s.state.RSSI,
		WiFiSSID:               s.state.WiFiSSID,
		UptimeS:                s.state.UptimeS,
		LastCleanAtET:          lastCleanET,
		ServerTimeET:           nowET.Format(tsFmt),
		Events:                 events,
	}
}
