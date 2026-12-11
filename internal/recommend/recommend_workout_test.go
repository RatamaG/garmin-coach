package recommend

import (
	"strings"
	"testing"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
)

func floatPtr(v float64) *float64 { return &v }

// workout builds a completed activity with the fields the comparison uses.
func workout(id int64, date, kind, start string, durationSeconds, avgHR int, effect float64) garmin.Activity {
	return garmin.Activity{
		ID:                    id,
		Type:                  kind,
		Date:                  date,
		StartTime:             start,
		DurationSeconds:       durationSeconds,
		AverageHeartRate:      ptr(avgHR),
		AerobicTrainingEffect: floatPtr(effect),
	}
}

func TestWorkoutComparisonHarderThanUsual(t *testing.T) {
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(1, "2026-12-06", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "Yesterday's cardio was harder than usual") {
		t.Fatalf("note = %q, want a harder-than-usual comparison", got.note)
	}
	for _, want := range []string{
		"1h 10m at 155 bpm average",
		"4.2 aerobic Training Effect",
		"recent average of 50m, 140 bpm and 3.0 Training Effect",
	} {
		if !strings.Contains(got.note, want) {
			t.Errorf("note %q is missing %q", got.note, want)
		}
	}
	if !got.hasBaseline || !got.hasRecent {
		t.Errorf("readout = %+v, want baseline and recent flags", got)
	}
}

func TestWorkoutComparisonLighterThanUsual(t *testing.T) {
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 1800, 120, 1.8),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3600, 145, 3.5),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3600, 145, 3.5),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3600, 145, 3.5),
		workout(1, "2026-12-06", "indoor_cardio", "06:15", 3600, 145, 3.5),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "Yesterday's cardio was lighter than usual") {
		t.Fatalf("note = %q, want a lighter-than-usual comparison", got.note)
	}
	if !strings.Contains(got.note, "30m at 120 bpm average") {
		t.Errorf("note %q should include the session's actual duration and HR", got.note)
	}
}

func TestWorkoutComparisonTypical(t *testing.T) {
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 3600, 140, 3.0),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3550, 141, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3500, 139, 2.9),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3600, 140, 3.1),
		workout(1, "2026-12-06", "indoor_cardio", "06:15", 3580, 140, 3.0),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "was in line with your recent pattern") {
		t.Fatalf("note = %q, want a typical-session comparison", got.note)
	}
	if !got.hasBaseline {
		t.Error("hasBaseline = false, want true")
	}
}

func TestWorkoutComparisonNoRecentWorkout(t *testing.T) {
	got := workoutComparison("2026-12-11", []garmin.Activity{
		workout(1, "2026-12-08", "indoor_cardio", "06:15", 3600, 140, 3.0),
	})
	if !strings.Contains(got.note, "No workout logged today or yesterday") {
		t.Fatalf("note = %q, want a plain no-workout message", got.note)
	}
	if got.hasRecent {
		t.Error("hasRecent = true, want false")
	}
	if got.hasBaseline {
		t.Error("hasBaseline = true, want false")
	}
}

func TestWorkoutComparisonNotEnoughHistory(t *testing.T) {
	activities := []garmin.Activity{
		workout(3, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(2, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(1, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "Only 2 cardio sessions in your recent history to compare with") {
		t.Fatalf("note = %q, want an honest baseline message", got.note)
	}
	if !strings.Contains(got.note, "no personal baseline for this type yet") {
		t.Errorf("note %q should say there is no baseline yet", got.note)
	}
	if got.hasBaseline {
		t.Error("hasBaseline = true, want false with only two earlier sessions")
	}
	if !got.hasRecent {
		t.Error("hasRecent = false, want true")
	}
}

func TestWorkoutComparisonUsesOnlySameActivityType(t *testing.T) {
	activities := []garmin.Activity{
		workout(9, "2026-12-10", "tennis_v2", "06:15", 4200, 155, 4.2),
		// Plenty of cardio history must not become a tennis baseline.
		workout(8, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(7, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(6, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(5, "2026-12-06", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(4, "2026-09-08", "tennis_v2", "20:51", 4080, 120, 2.6),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "Only 1 tennis session in your recent history to compare with") {
		t.Fatalf("note = %q, want the tennis history, not the cardio history", got.note)
	}
	if got.hasBaseline {
		t.Error("hasBaseline = true, want false for a single earlier tennis session")
	}
}

func TestWorkoutComparisonPicksMostRecentSessionToday(t *testing.T) {
	activities := []garmin.Activity{
		workout(3, "2026-12-11", "indoor_cardio", "17:30", 2400, 130, 2.2),
		workout(2, "2026-12-11", "indoor_cardio", "06:15", 3600, 140, 3.0),
		workout(1, "2026-12-10", "indoor_cardio", "06:15", 3600, 140, 3.0),
	}

	got := workoutComparison("2026-12-11", activities)
	if !strings.Contains(got.note, "Today's cardio") {
		t.Fatalf("note = %q, want today's session", got.note)
	}
	if !strings.Contains(got.note, "40m at 130 bpm average") {
		t.Errorf("note %q should describe the later of two sessions today", got.note)
	}
}

func TestWorkoutComparisonNoEarlierSessions(t *testing.T) {
	got := workoutComparison("2026-12-11", []garmin.Activity{
		workout(1, "2026-12-10", "indoor_cardio", "06:15", 3600, 140, 3.0),
	})
	if !strings.Contains(got.note, "No earlier cardio sessions in your recent history to compare with yet") {
		t.Fatalf("note = %q, want a no-earlier-sessions message", got.note)
	}
}

func TestRecommendIncludesWorkoutNoteInBody(t *testing.T) {
	history := []garmin.Stats{
		historyDay("2026-12-08", 80, 50, 50),
		historyDay("2026-12-09", 80, 50, 50),
		historyDay("2026-12-10", 80, 50, 50),
	}
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	got := Recommend(dayWith("2026-12-11", 84, 80), history, activities)
	if got.WorkoutNote == "" {
		t.Fatal("WorkoutNote is empty")
	}
	if !strings.Contains(got.WorkoutNote, "harder than usual") {
		t.Errorf("WorkoutNote = %q, want the workout comparison", got.WorkoutNote)
	}
	if !strings.Contains(got.Body, got.WorkoutNote) {
		t.Errorf("body %q should include the workout note %q", got.Body, got.WorkoutNote)
	}
	if !strings.Contains(got.Body, "A normal training day fits") {
		t.Errorf("body %q should still include the capitalized advice", got.Body)
	}
	if !got.HasBaseline {
		t.Error("HasBaseline = false, want true from the workout history")
	}
}

func TestRecommendNoWorkoutSaysSo(t *testing.T) {
	got := Recommend(dayWith("2026-12-11", 84, 80), nil, nil)
	if got.WorkoutNote != "No workout logged today or yesterday." {
		t.Errorf("WorkoutNote = %q, want the plain no-workout message", got.WorkoutNote)
	}
	if !strings.Contains(got.Body, "No workout logged today or yesterday.") {
		t.Errorf("body %q should mention that no workout was logged", got.Body)
	}
}

func TestRecommendWorkoutBaselineWithoutRecoveryBaseline(t *testing.T) {
	history := []garmin.Stats{
		historyDay("2026-12-10", 80, 50, 50),
	}
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	got := Recommend(dayWith("2026-12-11", 84, 80), history, activities)
	if !got.HasBaseline {
		t.Fatal("HasBaseline = false, want true from the workout history")
	}
	if !strings.Contains(got.Body, "Not enough recent sleep and HRV history for a personal recovery baseline yet") {
		t.Errorf("body %q should distinguish the missing recovery baseline from the workout baseline", got.Body)
	}
	if strings.Contains(got.Body, "Not enough history for a personal baseline yet") {
		t.Errorf("body %q should not claim there is no baseline at all", got.Body)
	}
}

func TestRecommendWorkoutOnlyStillReturnsAReadout(t *testing.T) {
	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	got := Recommend(garmin.Stats{Date: "2026-12-11"}, nil, activities)
	if got.Headline == "Not enough data yet" {
		t.Fatal("a recent workout should still produce a readout when recovery data is missing")
	}
	if !strings.Contains(got.Body, "Yesterday's cardio was harder than usual") {
		t.Errorf("body %q should include the workout comparison", got.Body)
	}
	if got.Tier == "" {
		t.Error("tier is empty")
	}
}

func TestFormatWorkoutDuration(t *testing.T) {
	tests := map[int]string{
		0:    "0m",
		59:   "0m",
		60:   "1m",
		3540: "59m",
		3600: "1h 00m",
		4200: "1h 10m",
		5801: "1h 36m",
	}
	for seconds, want := range tests {
		if got := formatWorkoutDuration(seconds); got != want {
			t.Errorf("formatWorkoutDuration(%d) = %q, want %q", seconds, got, want)
		}
	}
}
