package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
	"github.com/rafaeltamara/garmin-coach/internal/recommend"
)

func testServer(t *testing.T, client *garmin.Client) *Server {
	t.Helper()
	if client == nil {
		client = garmin.New(garmin.Config{})
	}
	return New(client, time.UTC)
}

func get(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	s.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestDashboardShellRenders(t *testing.T) {
	response := get(t, testServer(t, nil), "/")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("content type = %q, want text/html", got)
	}
	body := response.Body.String()
	for _, want := range []string{
		"REST COACH",
		"BODY BATTERY",
		"RESTING HR",
		"HRV",
		"TODAY’S READ",
		"insight-grid",
		"apple-mobile-web-app-capable",
		"manifest.webmanifest",
		"sleep-duration",
		"SYNCING WITH GARMIN",
		"workoutNote",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard shell is missing %q", want)
		}
	}
}

func TestStatsWithoutKeyExplainsSetup(t *testing.T) {
	response := get(t, testServer(t, nil), "/api/stats")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("content type = %q, want application/json", got)
	}

	var payload struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Hint  string `json:"hint"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.OK {
		t.Error("ok = true, want false")
	}
	if !strings.Contains(payload.Hint, "GARMIN_PERSONAL_API_KEY") {
		t.Errorf("hint %q should name the env var", payload.Hint)
	}
	if !strings.Contains(payload.Error, "Garmin") {
		t.Errorf("error %q should be friendly", payload.Error)
	}
}

func TestHealthAndAssets(t *testing.T) {
	s := testServer(t, nil)

	health := get(t, s, "/healthz")
	if health.Code != http.StatusOK {
		t.Fatalf("health status = %d", health.Code)
	}
	var healthBody struct {
		OK               bool `json:"ok"`
		GarminConfigured bool `json:"garminConfigured"`
	}
	if err := json.Unmarshal(health.Body.Bytes(), &healthBody); err != nil {
		t.Fatalf("health decode: %v", err)
	}
	if !healthBody.OK || healthBody.GarminConfigured {
		t.Errorf("health = %+v, want ok without Garmin", healthBody)
	}

	manifest := get(t, s, "/manifest.webmanifest")
	if manifest.Code != http.StatusOK {
		t.Fatalf("manifest status = %d", manifest.Code)
	}
	if got := manifest.Header().Get("Content-Type"); !strings.Contains(got, "manifest+json") {
		t.Errorf("manifest content type = %q", got)
	}
	if !strings.Contains(manifest.Body.String(), `"short_name": "Rest Coach"`) {
		t.Error("manifest is missing the short name")
	}

	robots := get(t, s, "/robots.txt")
	if robots.Code != http.StatusOK || !strings.Contains(robots.Body.String(), "Disallow: /") {
		t.Errorf("robots = %d %q", robots.Code, robots.Body.String())
	}

	for _, path := range []string{"/favicon.png", "/apple-touch-icon.png", "/icon-192.png", "/icon-512.png"} {
		icon := get(t, s, path)
		if icon.Code != http.StatusOK {
			t.Errorf("%s status = %d", path, icon.Code)
			continue
		}
		if got := icon.Header().Get("Content-Type"); got != "image/png" {
			t.Errorf("%s content type = %q", path, got)
		}
		if !strings.HasPrefix(icon.Body.String(), "\x89PNG\r\n\x1a\n") {
			t.Errorf("%s is not a PNG", path)
		}
	}
}

func TestSecurityHeadersAndUnknownPaths(t *testing.T) {
	s := testServer(t, nil)
	response := get(t, s, "/")
	if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("nosniff = %q", got)
	}
	if got := response.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("frame options = %q", got)
	}
	if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'self'") {
		t.Errorf("CSP = %q", got)
	}
	if got := response.Header().Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
		t.Errorf("robots tag = %q", got)
	}

	notFound := get(t, s, "/not-a-real-page")
	if notFound.Code != http.StatusNotFound {
		t.Errorf("unknown path status = %d, want 404", notFound.Code)
	}
}

func TestStatsWithFakeGarmin(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/personalapitoken-service/personal-api/personal-api-key/token":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "test-bearer-token")
		case r.URL.Path == "/usersummary-service/v2/dailysummaries":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"calendarDate":"2026-12-10","movement":{"steps":{"value":1234,"goal":10000,"distanceInMeters":880}},"heartRate":{"restingValue":51}}]}`))
		case r.URL.Path == "/wellness-service/wellness/bodyBattery/reports/daily":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case r.URL.Path == "/activitylist-service/activities/search/activities":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{"activityId":4,"activityType":{"typeKey":"indoor_cardio"},"startTimeLocal":"2026-12-10 06:15:00","duration":4200,"averageHR":155,"aerobicTrainingEffect":4.2},
				{"activityId":3,"activityType":{"typeKey":"indoor_cardio"},"startTimeLocal":"2026-12-09 06:15:00","duration":3000,"averageHR":140,"aerobicTrainingEffect":3.0},
				{"activityId":2,"activityType":{"typeKey":"indoor_cardio"},"startTimeLocal":"2026-12-08 06:15:00","duration":3000,"averageHR":140,"aerobicTrainingEffect":3.0},
				{"activityId":1,"activityType":{"typeKey":"indoor_cardio"},"startTimeLocal":"2026-12-07 06:15:00","duration":3000,"averageHR":140,"aerobicTrainingEffect":3.0}
			]`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(fake.Close)

	client := garmin.New(garmin.Config{
		APIKey:    "test-key",
		BaseURL:   fake.URL,
		TokenFile: filepath.Join(t.TempDir(), "token.json"),
		Timeout:   5 * time.Second,
	})
	s := testServer(t, client)
	s.now = func() time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC) }
	response := get(t, s, "/api/stats")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}

	var payload statsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !payload.OK || payload.Stats == nil {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.Stats.Steps == nil || payload.Stats.Steps.Value != 1234 {
		t.Errorf("steps = %+v, want 1234", payload.Stats.Steps)
	}
	if payload.Stats.RestingHeartRate == nil || payload.Stats.RestingHeartRate.Value != 51 {
		t.Errorf("heart rate = %+v, want 51", payload.Stats.RestingHeartRate)
	}
	if payload.Recommendation == nil {
		t.Fatal("recommendation is missing from /api/stats")
	}
	if payload.Recommendation.Headline == "" || payload.Recommendation.Body == "" || payload.Recommendation.Tier == "" {
		t.Errorf("recommendation = %+v, want a full readout", payload.Recommendation)
	}
	if !strings.Contains(payload.Recommendation.WorkoutNote, "harder than usual") {
		t.Errorf("workout note = %q, want the activity comparison", payload.Recommendation.WorkoutNote)
	}
	if !strings.Contains(payload.Recommendation.Body, payload.Recommendation.WorkoutNote) {
		t.Errorf("body %q should include the workout note", payload.Recommendation.Body)
	}
	if len(payload.Recommendation.Insights) < 2 {
		t.Fatalf("insights = %+v, want a workout card and a verdict", payload.Recommendation.Insights)
	}
	var workoutInsight *recommend.Insight
	for i := range payload.Recommendation.Insights {
		insight := &payload.Recommendation.Insights[i]
		if insight.Kind == "" || insight.Headline == "" || insight.Body == "" || insight.Tier == "" {
			t.Errorf("insight is missing a field: %+v", insight)
		}
		if insight.Kind == "workout" {
			workoutInsight = insight
		}
	}
	if workoutInsight == nil {
		t.Fatal("insights are missing the workout card")
	}
	if !strings.Contains(workoutInsight.Body, "1h 10m at 155 bpm average") {
		t.Errorf("workout insight %q should include the session's actual numbers", workoutInsight.Body)
	}
	if !strings.Contains(response.Body.String(), `"insights"`) {
		t.Error("/api/stats JSON should include the insights field")
	}
}
