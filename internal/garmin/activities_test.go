package garmin

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRecentActivitiesParsesRealResponseShape(t *testing.T) {
	fake := newFakeGarmin(t)
	client := New(fake.config(t))

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	activities, err := client.RecentActivities(testContext(t), start, end)
	if err != nil {
		t.Fatalf("RecentActivities: %v", err)
	}

	// The real endpoint filters with camelCase startDate/endDate. Snake_case
	// is accepted but silently ignored, so assert the form that works.
	query := fake.lastActivityQuery
	if got := query.Get("startDate"); got != "2026-12-01" {
		t.Errorf("startDate = %q, want 2026-12-01", got)
	}
	if got := query.Get("endDate"); got != "2026-12-11" {
		t.Errorf("endDate = %q, want 2026-12-11", got)
	}
	if got := query.Get("start"); got != "0" {
		t.Errorf("start = %q, want 0", got)
	}
	if got := query.Get("limit"); got != "100" {
		t.Errorf("limit = %q, want 100", got)
	}
	if got := query.Get("start_date"); got != "" {
		t.Errorf("start_date = %q, want no snake_case parameter", got)
	}

	if len(activities) != 2 {
		t.Fatalf("activities = %d, want 2", len(activities))
	}

	first := activities[0]
	if first.ID != 11111111111 {
		t.Errorf("ID = %d, want 11111111111 (int64 must not lose precision)", first.ID)
	}
	if first.Type != "tennis_v2" {
		t.Errorf("type = %q, want tennis_v2", first.Type)
	}
	if first.Date != "2026-12-10" || first.StartTime != "06:11" {
		t.Errorf("start = %q %q, want 2026-12-10 06:11", first.Date, first.StartTime)
	}
	if first.DurationSeconds != 5801 {
		t.Errorf("duration = %d, want 5801", first.DurationSeconds)
	}
	if first.Calories != 691 {
		t.Errorf("calories = %d, want 691", first.Calories)
	}
	if first.DistanceMeters != 2584.840087890625 {
		t.Errorf("distance = %v, want 2584.84", first.DistanceMeters)
	}
	if first.AverageHeartRate == nil || *first.AverageHeartRate != 126 {
		t.Errorf("average HR = %v, want 126", first.AverageHeartRate)
	}
	if first.MaxHeartRate == nil || *first.MaxHeartRate != 180 {
		t.Errorf("max HR = %v, want 180", first.MaxHeartRate)
	}
	if first.AerobicTrainingEffect == nil || *first.AerobicTrainingEffect != 2.5999999046325684 {
		t.Errorf("aerobic Training Effect = %v, want 2.6", first.AerobicTrainingEffect)
	}
	if first.AnaerobicTrainingEffect == nil || *first.AnaerobicTrainingEffect != 2.200000047683716 {
		t.Errorf("anaerobic Training Effect = %v, want 2.2", first.AnaerobicTrainingEffect)
	}
	if first.TrainingEffectLabel != "AEROBIC_BASE" {
		t.Errorf("Training Effect label = %q, want AEROBIC_BASE", first.TrainingEffectLabel)
	}
	if first.TrainingLoad == nil || *first.TrainingLoad != 103.8592529296875 {
		t.Errorf("training load = %v, want 103.86 when Garmin includes it", first.TrainingLoad)
	}
	if first.ModerateIntensityMinutes == nil || *first.ModerateIntensityMinutes != 60 {
		t.Errorf("moderate intensity = %v, want 60", first.ModerateIntensityMinutes)
	}
	if first.VigorousIntensityMinutes == nil || *first.VigorousIntensityMinutes != 21 {
		t.Errorf("vigorous intensity = %v, want 21", first.VigorousIntensityMinutes)
	}

	second := activities[1]
	if second.TrainingLoad != nil {
		t.Errorf("training load = %v, want nil when Garmin omits it", second.TrainingLoad)
	}
	if second.AerobicTrainingEffect == nil || *second.AerobicTrainingEffect != 2.5999999046325684 {
		t.Errorf("second aerobic Training Effect = %v, want 2.6", second.AerobicTrainingEffect)
	}
}

func TestRecentActivitiesNewestFirst(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.activitiesBody = `[
		{"activityId":1,"activityType":{"typeKey":"walking"},"startTimeLocal":"2026-12-05 08:00:00","duration":600},
		{"activityId":2,"activityType":{"typeKey":"walking"},"startTimeLocal":"2026-12-10 08:00:00","duration":600},
		{"activityId":3,"activityType":{"typeKey":"walking"},"startTimeLocal":"2026-12-10 18:00:00","duration":600}
	]`
	client := New(fake.config(t))

	activities, err := client.RecentActivities(testContext(t),
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("RecentActivities: %v", err)
	}
	want := []int64{3, 2, 1}
	for i, id := range want {
		if activities[i].ID != id {
			t.Errorf("activities[%d].ID = %d, want %d", i, activities[i].ID, id)
		}
	}
}

func TestRecentActivitiesSkipsUnusableEntries(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.activitiesBody = `[
		{"activityId":1,"startTimeLocal":"not-a-timestamp","duration":600},
		{"activityId":0,"startTimeLocal":"2026-12-10 08:00:00","duration":600},
		{"activityId":2,"startTimeLocal":"2026-12-10 08:00:00","duration":0}
	]`
	client := New(fake.config(t))

	_, err := client.RecentActivities(testContext(t),
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, ErrNoData) {
		t.Fatalf("error = %v, want ErrNoData when every entry is unusable", err)
	}
}

func TestRecentActivitiesEmptyIsNoData(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.noActivities = true
	client := New(fake.config(t))

	_, err := client.RecentActivities(testContext(t),
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	if !errors.Is(err, ErrNoData) {
		t.Fatalf("error = %v, want ErrNoData", err)
	}
}

func TestRecentActivitiesUnreadableResponse(t *testing.T) {
	fake := newFakeGarmin(t)
	fake.activitiesBody = `{"not":"a list"}`
	client := New(fake.config(t))

	_, err := client.RecentActivities(testContext(t),
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	if err == nil || !strings.Contains(err.Error(), "unreadable activity list") {
		t.Fatalf("error = %v, want an unreadable-list error", err)
	}
}

func TestRecentActivitiesWithoutKey(t *testing.T) {
	client := New(Config{})
	_, err := client.RecentActivities(context.Background(), time.Now().AddDate(0, 0, -7), time.Now())
	if !errors.Is(err, ErrNoAPIKey) {
		t.Fatalf("error = %v, want ErrNoAPIKey", err)
	}
}

func TestParseActivityStartAcceptsDetailFormat(t *testing.T) {
	date, clock, ok := parseActivityStart("2026-12-10T06:11:51.0")
	if !ok || date != "2026-12-10" || clock != "06:11" {
		t.Errorf("parseActivityStart = %q %q %v, want 2026-12-10 06:11 true", date, clock, ok)
	}
}
