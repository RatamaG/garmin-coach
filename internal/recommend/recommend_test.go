package recommend

import (
	"strings"
	"testing"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
)

func ptr(v int) *int { return &v }

func dayWith(date string, sleepScore, battery int) garmin.Stats {
	stats := garmin.Stats{Date: date}
	if sleepScore > 0 {
		stats.Sleep = &garmin.SleepStats{Score: ptr(sleepScore)}
	}
	if battery > 0 {
		stats.BodyBattery = &garmin.BodyBatteryStats{Latest: ptr(battery)}
	}
	return stats
}

func historyDay(date string, sleepScore, hrv, rhr int) garmin.Stats {
	stats := garmin.Stats{Date: date}
	if sleepScore > 0 {
		stats.Sleep = &garmin.SleepStats{Score: ptr(sleepScore)}
	}
	if hrv > 0 {
		stats.HRV = &garmin.HRVStats{LastNightAvg: hrv}
	}
	if rhr > 0 {
		stats.RestingHeartRate = &garmin.HeartRateStats{Value: rhr}
	}
	return stats
}

func TestRecommendTiers(t *testing.T) {
	tests := []struct {
		name       string
		stats      garmin.Stats
		wantTier   Tier
		wantPhrase string
	}{
		{
			name:       "low battery and poor sleep is a rest day",
			stats:      dayWith("2026-12-10", 52, 18),
			wantTier:   TierRest,
			wantPhrase: "Sleep scored 52 (Poor) and Body Battery is at 18/100.",
		},
		{
			name:       "excellent sleep and very high battery is great",
			stats:      dayWith("2026-12-10", 94, 88),
			wantTier:   TierGreat,
			wantPhrase: "Sleep scored 94 (Excellent) and Body Battery is at 88/100.",
		},
		{
			name:       "good sleep and very high battery is good",
			stats:      dayWith("2026-12-10", 84, 80),
			wantTier:   TierGood,
			wantPhrase: "Sleep scored 84 (Good)",
		},
		{
			name:       "fair sleep and medium battery is cautious",
			stats:      dayWith("2026-12-10", 70, 40),
			wantTier:   TierCaution,
			wantPhrase: "Sleep scored 70 (Fair) and Body Battery is at 40/100.",
		},
		{
			name: "poor sleep is not called good just because HRV looks balanced",
			stats: garmin.Stats{
				Date:        "2026-12-10",
				Sleep:       &garmin.SleepStats{Score: ptr(55)},
				BodyBattery: &garmin.BodyBatteryStats{Latest: ptr(90)},
				HRV:         &garmin.HRVStats{LastNightAvg: 55, Status: "BALANCED"},
			},
			wantTier:   TierCaution,
			wantPhrase: "Sleep scored 55 (Poor)",
		},
		{
			name: "very low battery is not called good just because sleep and HRV are strong",
			stats: garmin.Stats{
				Date:        "2026-12-10",
				Sleep:       &garmin.SleepStats{Score: ptr(95)},
				BodyBattery: &garmin.BodyBatteryStats{Latest: ptr(20)},
				HRV:         &garmin.HRVStats{LastNightAvg: 55, Status: "BALANCED"},
			},
			wantTier:   TierCaution,
			wantPhrase: "Body Battery is at 20/100",
		},
		{
			name: "low HRV is not called good just because sleep and battery are strong",
			stats: garmin.Stats{
				Date:        "2026-12-10",
				Sleep:       &garmin.SleepStats{Score: ptr(95)},
				BodyBattery: &garmin.BodyBatteryStats{Latest: ptr(90)},
				HRV:         &garmin.HRVStats{LastNightAvg: 38, Status: "LOW"},
			},
			wantTier:   TierCaution,
			wantPhrase: "HRV is low against your personal baseline",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Recommend(tc.stats, nil, nil)
			if got.Tier != tc.wantTier {
				t.Errorf("tier = %q, want %q (body: %s)", got.Tier, tc.wantTier, got.Body)
			}
			if !strings.Contains(got.Body, tc.wantPhrase) {
				t.Errorf("body %q does not contain %q", got.Body, tc.wantPhrase)
			}
			if got.Headline == "" {
				t.Error("headline is empty")
			}
		})
	}
}

func TestRecommendUsesPersonalBaseline(t *testing.T) {
	history := []garmin.Stats{
		historyDay("2026-12-06", 74, 55, 50),
		historyDay("2026-12-07", 76, 56, 51),
		historyDay("2026-12-08", 75, 54, 49),
		historyDay("2026-12-09", 77, 53, 50),
	}

	t.Run("HRV status from Garmin is preferred", func(t *testing.T) {
		stats := garmin.Stats{
			Date:        "2026-12-10",
			Sleep:       &garmin.SleepStats{Score: ptr(75)},
			BodyBattery: &garmin.BodyBatteryStats{Latest: ptr(55)},
			HRV:         &garmin.HRVStats{LastNightAvg: 40, Status: "LOW"},
		}
		got := Recommend(stats, history, nil)
		if !got.HasBaseline {
			t.Error("HasBaseline = false, want true")
		}
		if !strings.Contains(got.Body, "HRV is low against your personal baseline") {
			t.Errorf("body %q should mention the personal HRV baseline", got.Body)
		}
		if got.Tier != TierCaution {
			t.Errorf("tier = %q, want %q", got.Tier, TierCaution)
		}
	})

	t.Run("resting heart rate is compared with the user's own average", func(t *testing.T) {
		stats := garmin.Stats{
			Date:             "2026-12-10",
			Sleep:            &garmin.SleepStats{Score: ptr(75)},
			BodyBattery:      &garmin.BodyBatteryStats{Latest: ptr(55)},
			RestingHeartRate: &garmin.HeartRateStats{Value: 58},
		}
		got := Recommend(stats, history, nil)
		if !got.HasBaseline {
			t.Error("HasBaseline = false, want true")
		}
		if !strings.Contains(got.Body, "Resting HR is 58 bpm; your recent average is 50") {
			t.Errorf("body %q should compare resting HR with the stored average", got.Body)
		}
		if got.Tier != TierCaution {
			t.Errorf("tier = %q, want %q", got.Tier, TierCaution)
		}
	})
}

func TestRecommendWithoutHistorySaysTodayOnly(t *testing.T) {
	got := Recommend(dayWith("2026-12-10", 68, 40), nil, nil)
	if got.HasBaseline {
		t.Error("HasBaseline = true, want false")
	}
	if got.Tier != TierCaution {
		t.Errorf("tier = %q, want %q", got.Tier, TierCaution)
	}
	if !strings.Contains(got.Body, "Not enough history for a personal baseline yet") {
		t.Errorf("body %q should plainly say there is no baseline yet", got.Body)
	}
	if !strings.Contains(got.Body, "this reads today only") {
		t.Errorf("body %q should say the advice is today-only", got.Body)
	}
}

func TestRecommendIgnoresTodaysEntryInHistory(t *testing.T) {
	stats := dayWith("2026-12-10", 80, 60)
	history := []garmin.Stats{
		historyDay("2026-12-10", 90, 70, 45),
	}
	got := Recommend(stats, history, nil)
	if got.HasBaseline {
		t.Error("HasBaseline = true, want false: today's entry must not seed the baseline")
	}
}

func TestRecommendPartialDataStillReturnsAReadout(t *testing.T) {
	stats := garmin.Stats{
		Date: "2026-12-10",
		HRV:  &garmin.HRVStats{LastNightAvg: 48, Status: "BALANCED"},
	}
	got := Recommend(stats, nil, nil)
	if got.Tier == "" || got.Headline == "" || got.Body == "" {
		t.Fatalf("partial data should still produce a readout: %+v", got)
	}
	if !strings.Contains(got.Body, "Last night's HRV was 48 ms.") {
		t.Errorf("body %q should mention the HRV value", got.Body)
	}
}

func TestRecommendWithNoMetrics(t *testing.T) {
	got := Recommend(garmin.Stats{Date: "2026-12-10"}, nil, nil)
	if got.Tier != TierCaution {
		t.Errorf("tier = %q, want %q", got.Tier, TierCaution)
	}
	if got.Headline != "Not enough data yet" {
		t.Errorf("headline = %q, want the no-data message", got.Headline)
	}
	if !strings.Contains(got.Body, "Sync your watch") {
		t.Errorf("body %q should suggest syncing", got.Body)
	}
	if len(got.Insights) != 0 {
		t.Errorf("insights = %+v, want none when no signal has data", got.Insights)
	}
}

func TestSleepBandBoundaries(t *testing.T) {
	tests := []struct {
		score int
		want  string
	}{
		{100, "Excellent"},
		{90, "Excellent"},
		{89, "Good"},
		{80, "Good"},
		{79, "Fair"},
		{60, "Fair"},
		{59, "Poor"},
		{0, "Poor"},
	}
	for _, tc := range tests {
		if got := sleepBand(tc.score); got != tc.want {
			t.Errorf("sleepBand(%d) = %q, want %q", tc.score, got, tc.want)
		}
	}
}
