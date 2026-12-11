package garmin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testDate = "2026-12-10"

type fakeGarmin struct {
	server     *httptest.Server
	exchanges  atomic.Int32
	token      atomic.Value
	rejectKey  bool
	failSleep  bool
	noSleep    bool
	noHRV      bool
	failHR     bool
	noHR       bool
	noSummary  bool
	noBattery  bool
	altFormats bool

	noActivities      bool
	activitiesBody    string
	lastActivityQuery url.Values
}

func newFakeGarmin(t *testing.T) *fakeGarmin {
	t.Helper()
	f := &fakeGarmin{}
	f.token.Store("not-issued-yet")
	mux := http.NewServeMux()
	mux.HandleFunc("/", f.handle)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGarmin) config(t *testing.T) Config {
	t.Helper()
	return Config{
		APIKey:    "test-personal-api-key",
		BaseURL:   f.server.URL,
		TokenFile: filepath.Join(t.TempDir(), "token.json"),
		Timeout:   5 * time.Second,
		UserAgent: "garmin-coach/test",
	}
}

func (f *fakeGarmin) rotateToken() {
	f.token.Store(testJWT(time.Now().Add(24 * time.Hour)))
}

func (f *fakeGarmin) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == tokenPath {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "ApiKey test-personal-api-key" {
			http.Error(w, `{"message":"bad key"}`, http.StatusUnauthorized)
			return
		}
		if f.rejectKey {
			http.Error(w, `{"message":"expired key"}`, http.StatusUnauthorized)
			return
		}
		f.exchanges.Add(1)
		f.token.Store(testJWT(time.Now().Add(24 * time.Hour)))
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, f.token.Load().(string))
		return
	}

	if r.Method != http.MethodGet {
		http.Error(w, "read only", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+f.token.Load().(string) {
		http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	write := func(body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}

	switch {
	case r.URL.Path == "/usersummary-service/v2/dailysummaries":
		if f.noSummary {
			write(`{"data":[]}`)
			return
		}
		write(`{"data":[{"calendarDate":"` + testDate + `","movement":{"steps":{"value":4321,"goal":10000,"distanceInMeters":3120.5}},"heartRate":{"restingValue":53},"bodyBattery":{"minValue":20,"maxValue":85,"chargedValue":61,"drainedValue":45,"latestValue":71}}]}`)
	case r.URL.Path == "/sleep-service/sleep/dailySleep":
		if f.failSleep {
			http.Error(w, `{"message":"sleep unavailable"}`, http.StatusInternalServerError)
			return
		}
		if f.noSleep {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		start := time.Date(2026, 12, 9, 23, 14, 0, 0, time.UTC).UnixMilli()
		end := time.Date(2026, 12, 10, 7, 2, 0, 0, time.UTC).UnixMilli()
		if f.altFormats {
			write(fmt.Sprintf(`{"dailySleepDTO":{
				"calendarDate":%q,
				"sleepTimeSeconds":27720,
				"deepSleepSeconds":5400,
				"lightSleepSeconds":14400,
				"remSleepSeconds":5400,
				"awakeSleepSeconds":2520,
				"avgHeartRate":54.5,
				"sleepStartTimestampLocal":"2026-12-09T23:14:00",
				"sleepEndTimestampLocal":"2026-12-10T07:02:00",
				"sleepScores":{"overall":{"value":82,"qualifierKey":"GOOD"}}
			}}`, testDate))
			return
		}
		write(fmt.Sprintf(`{"dailySleepDTO":{
			"calendarDate":%q,
			"sleepTimeSeconds":27720,
			"napTimeSeconds":0,
			"deepSleepSeconds":5400,
			"lightSleepSeconds":14400,
			"remSleepSeconds":5400,
			"awakeSleepSeconds":2520,
			"awakeCount":3,
			"avgSleepStress":18.5,
			"avgHeartRate":54,
			"sleepStartTimestampLocal":%d,
			"sleepEndTimestampLocal":%d,
			"sleepScores":{"overall":{"value":82,"qualifierKey":"GOOD"}}
		}}`, testDate, start, end))
	case strings.HasPrefix(r.URL.Path, "/hrv-service/hrv/"):
		if f.noHRV {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		write(`{"hrvSummary":{"calendarDate":"` + testDate + `","weeklyAvg":47,"lastNightAvg":48,"lastNight5MinHigh":65,"status":"BALANCED","baseline":{"balancedLow":41,"balancedUpper":55}}}`)
	case r.URL.Path == "/wellness-service/wellness/dailyHeartRate":
		if f.noHR {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if f.failHR {
			http.Error(w, `{"message":"heart rate unavailable"}`, http.StatusInternalServerError)
			return
		}
		write(`{"calendarDate":"` + testDate + `","restingHeartRate":52,"lastSevenDaysAvgRestingHeartRate":54,"minHeartRate":44,"maxHeartRate":130}`)
	case r.URL.Path == "/wellness-service/wellness/bodyBattery/reports/daily":
		if f.noBattery {
			write(`[]`)
			return
		}
		if f.altFormats {
			// Quoted numeric levels and an extra string column: both appear in
			// real reports and must not break the row scan.
			write(`[{"date":"` + testDate + `","charged":61,"drained":45,"bodyBatteryValuesArray":[[1,"BATTERY_LEVEL","80",0],[2,"BATTERY_LEVEL","95",1]],"bodyBatteryValueDescriptorDTOList":[{"bodyBatteryValueDescriptorIndex":0,"bodyBatteryValueDescriptorKey":"timestamp"},{"bodyBatteryValueDescriptorIndex":1,"bodyBatteryValueDescriptorKey":"status"},{"bodyBatteryValueDescriptorIndex":2,"bodyBatteryValueDescriptorKey":"bodyBatteryLevel"},{"bodyBatteryValueDescriptorIndex":3,"bodyBatteryValueDescriptorKey":"version"}]}]`)
			return
		}
		write(`[{"date":"` + testDate + `","charged":61,"drained":45,"bodyBatteryValuesArray":[[1,50],[2,72]],"bodyBatteryValueDescriptorDTOList":[{"bodyBatteryValueDescriptorIndex":0,"bodyBatteryValueDescriptorKey":"timestamp"},{"bodyBatteryValueDescriptorIndex":1,"bodyBatteryValueDescriptorKey":"bodyBatteryLevel"}]}]`)
	case r.URL.Path == "/activitylist-service/activities/search/activities":
		f.lastActivityQuery = r.URL.Query()
		if f.noActivities {
			write(`[]`)
			return
		}
		if f.activitiesBody != "" {
			write(f.activitiesBody)
			return
		}
		// Shape copied from a real Personal API response: durations, calories
		// and HRs are JSON floats, activityType is a nested object, and
		// activityTrainingLoad is present on only one of the two activities.
		write(`[
			{"activityId":11111111111,"activityName":"Example Tennis","activityType":{"typeId":227,"typeKey":"tennis_v2"},"startTimeLocal":"2026-12-10 06:11:51","duration":5801.4267578125,"distance":2584.840087890625,"calories":691,"averageHR":126,"maxHR":180,"aerobicTrainingEffect":2.5999999046325684,"anaerobicTrainingEffect":2.200000047683716,"trainingEffectLabel":"AEROBIC_BASE","activityTrainingLoad":103.8592529296875,"moderateIntensityMinutes":60,"vigorousIntensityMinutes":21},
			{"activityId":11111111112,"activityName":"Example Cardio","activityType":{"typeId":11,"typeKey":"indoor_cardio"},"startTimeLocal":"2026-12-09 06:14:40","duration":4666.77294921875,"distance":0,"calories":630,"averageHR":134,"maxHR":164,"aerobicTrainingEffect":2.5999999046325684,"anaerobicTrainingEffect":0,"moderateIntensityMinutes":48,"vigorousIntensityMinutes":22}
		]`)
	default:
		http.NotFound(w, r)
	}
}

func testJWT(expiry time.Time) string {
	encode := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return encode(map[string]any{"alg": "none"}) + "." +
		encode(map[string]any{"exp": expiry.Unix(), "jti": time.Now().UnixNano()}) + ".signature"
}

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestStatsParsesAllMetrics(t *testing.T) {
	fake := newFakeGarmin(t)
	cfg := fake.config(t)
	client := New(cfg)

	stats, err := client.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Date != testDate {
		t.Errorf("date = %q, want %q", stats.Date, testDate)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Errorf("token exchanges = %d, want 1", got)
	}

	if stats.Sleep == nil {
		t.Fatal("sleep is nil")
	}
	if stats.Sleep.DurationSeconds != 27720 {
		t.Errorf("sleep duration = %d, want 27720", stats.Sleep.DurationSeconds)
	}
	if stats.Sleep.Score == nil || *stats.Sleep.Score != 82 {
		t.Errorf("sleep score = %v, want 82", stats.Sleep.Score)
	}
	if stats.Sleep.ScoreQualifier != "GOOD" {
		t.Errorf("sleep qualifier = %q, want GOOD", stats.Sleep.ScoreQualifier)
	}
	if stats.Sleep.Bedtime != "23:14" || stats.Sleep.WakeTime != "07:02" {
		t.Errorf("sleep window = %q → %q, want 23:14 → 07:02", stats.Sleep.Bedtime, stats.Sleep.WakeTime)
	}
	if stats.Sleep.AvgSleepStress == nil || *stats.Sleep.AvgSleepStress != 18.5 {
		t.Errorf("sleep stress = %v, want 18.5", stats.Sleep.AvgSleepStress)
	}

	if stats.Steps == nil || stats.Steps.Value != 4321 || stats.Steps.Goal != 10000 {
		t.Errorf("steps = %+v, want 4321/10000", stats.Steps)
	}
	if stats.Steps.DistanceMeters != 3120.5 {
		t.Errorf("distance = %v, want 3120.5", stats.Steps.DistanceMeters)
	}

	if stats.RestingHeartRate == nil || stats.RestingHeartRate.Value != 52 {
		t.Fatalf("resting HR = %+v, want 52", stats.RestingHeartRate)
	}
	if stats.RestingHeartRate.SevenDayAvg == nil || *stats.RestingHeartRate.SevenDayAvg != 54 {
		t.Errorf("7-day HR = %v, want 54", stats.RestingHeartRate.SevenDayAvg)
	}

	if stats.HRV == nil || stats.HRV.LastNightAvg != 48 || stats.HRV.Status != "BALANCED" {
		t.Errorf("HRV = %+v, want 48 BALANCED", stats.HRV)
	}
	if stats.HRV.WeeklyAvg == nil || *stats.HRV.WeeklyAvg != 47 {
		t.Errorf("weekly HRV = %v, want 47", stats.HRV.WeeklyAvg)
	}

	if stats.BodyBattery == nil || stats.BodyBattery.Latest == nil || *stats.BodyBattery.Latest != 72 {
		t.Errorf("body battery latest = %+v, want 72", stats.BodyBattery)
	}
	if stats.BodyBattery.Charged == nil || *stats.BodyBattery.Charged != 61 {
		t.Errorf("body battery charged = %v, want 61", stats.BodyBattery.Charged)
	}
	if len(stats.Warnings) != 0 {
		t.Errorf("warnings = %v, want none", stats.Warnings)
	}
}

func TestTokenCacheIsReusedAndDoesNotContainKey(t *testing.T) {
	fake := newFakeGarmin(t)
	cfg := fake.config(t)

	first := New(cfg)
	if _, err := first.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("first Stats: %v", err)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Fatalf("exchanges after first client = %d, want 1", got)
	}

	info, err := os.Stat(cfg.TokenFile)
	if err != nil {
		t.Fatalf("token cache: %v", err)
	}
	if got, want := info.Mode().Perm(), os.FileMode(0o600); got != want {
		t.Errorf("token cache mode = %o, want %o", got, want)
	}
	cached, err := os.ReadFile(cfg.TokenFile)
	if err != nil {
		t.Fatalf("read token cache: %v", err)
	}
	if strings.Contains(string(cached), cfg.APIKey) {
		t.Error("API key was written into the token cache")
	}
	if strings.Contains(string(cached), "test-personal-api-key") {
		t.Error("API key was written into the token cache")
	}

	// A fresh client with the same cache must not exchange the key again.
	second := New(cfg)
	if _, err := second.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("second Stats: %v", err)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Errorf("exchanges after cached restart = %d, want 1", got)
	}
}

func TestRecentStatsBuildsPerDayHistory(t *testing.T) {
	fake := newFakeGarmin(t)
	client := New(fake.config(t))

	history, err := client.RecentStats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), 7)
	if err != nil {
		t.Fatalf("RecentStats: %v", err)
	}
	if got := fake.exchanges.Load(); got != 1 {
		t.Errorf("token exchanges = %d, want 1", got)
	}
	if len(history) != 7 {
		t.Fatalf("history length = %d, want 7", len(history))
	}
	if history[0].Date != "2026-12-03" || history[6].Date != "2026-12-09" {
		t.Errorf("history dates = %q … %q, want 2026-12-03 … 2026-12-09", history[0].Date, history[6].Date)
	}
	for _, day := range history {
		if day.Date == testDate {
			t.Errorf("history includes today (%s); it should contain prior days only", testDate)
		}
		if day.Sleep == nil || day.Sleep.Score == nil || *day.Sleep.Score != 82 {
			t.Errorf("%s sleep = %+v, want score 82", day.Date, day.Sleep)
		}
		if day.HRV == nil || day.HRV.LastNightAvg != 48 {
			t.Errorf("%s HRV = %+v, want 48", day.Date, day.HRV)
		}
	}
}

func TestStatsWithoutKey(t *testing.T) {
	client := New(Config{})
	_, err := client.Stats(context.Background(), time.Now())
	if !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("error = %v, want ErrNoAPIKey", err)
	}
}

func TestRejectedKeyIsClear(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.rejectKey = true
	client := New(fake.config(t))

	_, err := client.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if err == nil {
		t.Fatal("expected an error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", apiErr.StatusCode)
	}
	if !strings.Contains(strings.ToLower(apiErr.Message), "personal api key") {
		t.Errorf("message %q should explain the key problem", apiErr.Message)
	}
}

func TestPartialDataStillRenders(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.failSleep = true
	fake.noHRV = true
	client := New(fake.config(t))

	stats, err := client.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Stats should tolerate missing metrics: %v", err)
	}
	if stats.Sleep != nil {
		t.Errorf("sleep = %+v, want nil", stats.Sleep)
	}
	if stats.HRV != nil {
		t.Errorf("HRV = %+v, want nil", stats.HRV)
	}
	if stats.Steps == nil || stats.Steps.Value != 4321 {
		t.Errorf("steps should still be present: %+v", stats.Steps)
	}
	if len(stats.Warnings) == 0 {
		t.Error("expected a warning about the failed sleep request")
	}
}

func TestNoDataIsAnError(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.noSleep = true
	fake.noHRV = true
	fake.noHR = true
	fake.noSummary = true
	fake.noBattery = true
	client := New(fake.config(t))

	stats, err := client.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if err == nil {
		t.Fatal("expected an error when every source is empty")
	}
	if !strings.Contains(err.Error(), "no usable Garmin data") {
		t.Errorf("error = %v, want a no-data explanation", err)
	}
	if len(stats.Warnings) == 0 {
		t.Error("expected warnings describing what was missing")
	}
}

func TestStatsParsesAlternateGarminFormats(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.altFormats = true
	client := New(fake.config(t))

	stats, err := client.Stats(testContext(t), time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Sleep == nil {
		t.Fatal("sleep is nil")
	}
	if stats.Sleep.Bedtime != "23:14" || stats.Sleep.WakeTime != "07:02" {
		t.Errorf("string timestamps parsed as %q → %q, want 23:14 → 07:02", stats.Sleep.Bedtime, stats.Sleep.WakeTime)
	}
	if stats.Sleep.AvgHeartRate == nil || *stats.Sleep.AvgHeartRate != 54.5 {
		t.Errorf("decimal avg heart rate = %v, want 54.5", stats.Sleep.AvgHeartRate)
	}
	if stats.BodyBattery == nil || stats.BodyBattery.Latest == nil || *stats.BodyBattery.Latest != 95 {
		t.Errorf("body battery = %+v, want latest 95 from a mixed-type array", stats.BodyBattery)
	}
}

func TestRevokedTokenIsRefreshedOnlyOnce(t *testing.T) {
	fake := newFakeGarmin(t)
	client := New(fake.config(t))
	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	if _, err := client.Stats(testContext(t), day); err != nil {
		t.Fatalf("first Stats: %v", err)
	}

	// Simulate Garmin invalidating the cached token before it expires.
	fake.rotateToken()

	if _, err := client.Stats(testContext(t), day); err != nil {
		t.Fatalf("Stats after token rotation: %v", err)
	}
	if got := fake.exchanges.Load(); got != 2 {
		t.Errorf("token exchanges = %d, want 2 (initial + one refresh for five parallel 401s)", got)
	}
}

func TestFlexTimestampWithOffsetKeepsWallClock(t *testing.T) {
	var stamp flexInt64
	if err := json.Unmarshal([]byte(`"2026-12-09T23:14:00+01:00"`), &stamp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got := formatClock(stamp); got != "23:14" {
		t.Errorf("formatClock = %q, want 23:14", got)
	}
}
