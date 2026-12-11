package recommend

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
)

func insightsByKind(insights []Insight) map[string]Insight {
	byKind := make(map[string]Insight, len(insights))
	for _, insight := range insights {
		byKind[insight.Kind] = insight
	}
	return byKind
}

func insightKinds(insights []Insight) []string {
	kinds := make([]string, 0, len(insights))
	for _, insight := range insights {
		kinds = append(kinds, insight.Kind)
	}
	return kinds
}

func TestInsightsOnlyIncludeSignalsWithData(t *testing.T) {
	statsWithHRV := garmin.Stats{
		Date: "2026-12-11",
		HRV:  &garmin.HRVStats{LastNightAvg: 48, Status: "BALANCED"},
	}
	statsWithRHR := garmin.Stats{
		Date:             "2026-12-11",
		RestingHeartRate: &garmin.HeartRateStats{Value: 51},
	}

	activities := []garmin.Activity{
		workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2),
		workout(4, "2026-12-09", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(3, "2026-12-08", "indoor_cardio", "06:15", 3000, 140, 3.0),
		workout(2, "2026-12-07", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}
	oldActivities := []garmin.Activity{
		workout(1, "2026-12-01", "indoor_cardio", "06:15", 3000, 140, 3.0),
	}

	tests := []struct {
		name       string
		stats      garmin.Stats
		activities []garmin.Activity
		wantKinds  []string
	}{
		{
			name:      "sleep only",
			stats:     dayWith("2026-12-11", 84, 0),
			wantKinds: []string{"sleep", "verdict"},
		},
		{
			name:      "body battery only",
			stats:     dayWith("2026-12-11", 0, 72),
			wantKinds: []string{"energy", "verdict"},
		},
		{
			name:      "HRV only",
			stats:     statsWithHRV,
			wantKinds: []string{"recovery", "verdict"},
		},
		{
			name:      "resting heart rate only",
			stats:     statsWithRHR,
			wantKinds: []string{"recovery", "verdict"},
		},
		{
			name: "all recovery signals",
			stats: garmin.Stats{
				Date:             "2026-12-11",
				Sleep:            &garmin.SleepStats{Score: ptr(84)},
				BodyBattery:      &garmin.BodyBatteryStats{Latest: ptr(72)},
				HRV:              &garmin.HRVStats{LastNightAvg: 48, Status: "BALANCED"},
				RestingHeartRate: &garmin.HeartRateStats{Value: 51},
			},
			wantKinds: []string{"sleep", "energy", "recovery", "verdict"},
		},
		{
			name:       "recent workout with history",
			stats:      garmin.Stats{Date: "2026-12-11"},
			activities: activities,
			wantKinds:  []string{"workout", "verdict"},
		},
		{
			name:       "workout with no recent session",
			stats:      dayWith("2026-12-11", 84, 0),
			activities: oldActivities,
			wantKinds:  []string{"sleep", "workout", "verdict"},
		},
		{
			name:      "no data at all",
			stats:     garmin.Stats{Date: "2026-12-11"},
			wantKinds: []string{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Recommend(tc.stats, nil, tc.activities)
			if kinds := insightKinds(got.Insights); !reflect.DeepEqual(kinds, tc.wantKinds) {
				t.Fatalf("insight kinds = %v, want %v", kinds, tc.wantKinds)
			}
		})
	}
}

func TestInsightFieldsAreFilled(t *testing.T) {
	stats := garmin.Stats{
		Date:             "2026-12-11",
		Sleep:            &garmin.SleepStats{Score: ptr(55)},
		BodyBattery:      &garmin.BodyBatteryStats{Latest: ptr(18)},
		HRV:              &garmin.HRVStats{LastNightAvg: 35, Status: "LOW"},
		RestingHeartRate: &garmin.HeartRateStats{Value: 59},
	}
	got := Recommend(stats, nil, nil)

	if len(got.Insights) == 0 {
		t.Fatal("no insights returned")
	}
	validTiers := map[Tier]bool{TierRest: true, TierCaution: true, TierGood: true, TierGreat: true}
	for _, insight := range got.Insights {
		if insight.Kind == "" || insight.Headline == "" || insight.Body == "" {
			t.Errorf("insight is missing a field: %+v", insight)
		}
		if !validTiers[insight.Tier] {
			t.Errorf("insight %q has invalid tier %q", insight.Kind, insight.Tier)
		}
	}

	verdict, ok := insightsByKind(got.Insights)["verdict"]
	if !ok {
		t.Fatal("missing the overall verdict insight")
	}
	if verdict.Tier != got.Tier || verdict.Headline != got.Headline {
		t.Errorf("verdict = %+v, want the overall tier and headline", verdict)
	}
}

func TestInsightKinds(t *testing.T) {
	got := Recommend(dayWith("2026-12-11", 84, 72), nil, nil)
	if kinds := insightKinds(got.Insights); !reflect.DeepEqual(kinds, []string{"sleep", "energy", "verdict"}) {
		t.Errorf("insight kinds = %v", kinds)
	}
}

func TestWorkoutInsightStates(t *testing.T) {
	makeActivities := func(current garmin.Activity) []garmin.Activity {
		return []garmin.Activity{
			current,
			workout(4, "2026-12-09", "indoor_cardio", "06:15", 3600, 140, 3.0),
			workout(3, "2026-12-08", "indoor_cardio", "06:15", 3600, 140, 3.0),
			workout(2, "2026-12-07", "indoor_cardio", "06:15", 3600, 140, 3.0),
		}
	}

	tests := []struct {
		name         string
		activities   []garmin.Activity
		wantHeadline string
		wantBodyPart string
	}{
		{
			name:         "harder than usual",
			activities:   makeActivities(workout(5, "2026-12-10", "indoor_cardio", "06:15", 4200, 155, 4.2)),
			wantHeadline: "Harder than usual",
			wantBodyPart: "1h 10m at 155 bpm average",
		},
		{
			name:         "lighter than usual",
			activities:   makeActivities(workout(5, "2026-12-10", "indoor_cardio", "06:15", 1800, 120, 1.8)),
			wantHeadline: "Lighter than usual",
			wantBodyPart: "30m at 120 bpm average",
		},
		{
			name:         "in the usual range",
			activities:   makeActivities(workout(5, "2026-12-10", "indoor_cardio", "06:15", 3600, 140, 3.0)),
			wantHeadline: "In your usual range",
			wantBodyPart: "1h 00m at 140 bpm average",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Recommend(garmin.Stats{Date: "2026-12-11"}, nil, tc.activities)
			insight, ok := insightsByKind(got.Insights)["workout"]
			if !ok {
				t.Fatalf("no workout insight in %+v", got.Insights)
			}
			if insight.Headline != tc.wantHeadline {
				t.Errorf("headline = %q, want %q", insight.Headline, tc.wantHeadline)
			}
			if !strings.Contains(insight.Body, tc.wantBodyPart) {
				t.Errorf("body %q should contain %q", insight.Body, tc.wantBodyPart)
			}
			if insight.Tier != TierGood {
				t.Errorf("workout insight tier = %q, want a neutral %q", insight.Tier, TierGood)
			}
		})
	}
}

func TestInsightPhrasesAreStableWithinADay(t *testing.T) {
	stats := garmin.Stats{
		Date:        "2026-12-11",
		Sleep:       &garmin.SleepStats{Score: ptr(68)},
		BodyBattery: &garmin.BodyBatteryStats{Latest: ptr(42)},
	}
	history := []garmin.Stats{
		historyDay("2026-12-08", 70, 50, 50),
		historyDay("2026-12-09", 72, 51, 50),
		historyDay("2026-12-10", 69, 49, 51),
	}

	first := insightsByKind(Recommend(stats, history, nil).Insights)
	for i := 0; i < 20; i++ {
		again := insightsByKind(Recommend(stats, history, nil).Insights)
		for kind, insight := range first {
			if again[kind].Body != insight.Body {
				t.Fatalf("refresh %d changed %q body:\n%q\n%q", i, kind, insight.Body, again[kind].Body)
			}
		}
	}

	// The direct selector must be deterministic too.
	a := pickPhrase("2026-12-11", "sleep", "fair", sleepPhrases["fair"], 68)
	b := pickPhrase("2026-12-11", "sleep", "fair", sleepPhrases["fair"], 68)
	if a != b {
		t.Errorf("pickPhrase returned %q then %q", a, b)
	}
}

func TestEveryPhraseInAPoolGetsUsed(t *testing.T) {
	pools := []struct {
		kind  string
		state string
		pool  []string
	}{
		{kind: "sleep", state: "excellent", pool: sleepPhrases["excellent"]},
		{kind: "sleep", state: "good", pool: sleepPhrases["good"]},
		{kind: "sleep", state: "fair", pool: sleepPhrases["fair"]},
		{kind: "sleep", state: "poor", pool: sleepPhrases["poor"]},
		{kind: "energy", state: "very-high", pool: energyPhrases["very-high"]},
		{kind: "energy", state: "high", pool: energyPhrases["high"]},
		{kind: "energy", state: "medium", pool: energyPhrases["medium"]},
		{kind: "energy", state: "low", pool: energyPhrases["low"]},
		{kind: "recovery", state: "balanced", pool: recoveryPhrases["balanced"]},
		{kind: "recovery", state: "unbalanced", pool: recoveryPhrases["unbalanced"]},
		{kind: "recovery", state: "below", pool: recoveryPhrases["below"]},
		{kind: "recovery", state: "compared", pool: recoveryPhrases["compared"]},
		{kind: "recovery", state: "noted", pool: recoveryPhrases["noted"]},
		{kind: "recovery", state: "rhr-elevated", pool: recoveryPhrases["rhr-elevated"]},
		{kind: "recovery", state: "rhr-steady", pool: recoveryPhrases["rhr-steady"]},
		{kind: "recovery", state: "rhr-only", pool: recoveryPhrases["rhr-only"]},
		{kind: "workout", state: "harder", pool: workoutPhrases["harder"]},
		{kind: "workout", state: "lighter", pool: workoutPhrases["lighter"]},
		{kind: "workout", state: "typical", pool: workoutPhrases["typical"]},
		{kind: "workout", state: "no-baseline", pool: workoutPhrases["no-baseline"]},
		{kind: "workout", state: "first-session", pool: workoutPhrases["first-session"]},
		{kind: "workout", state: "none", pool: workoutPhrases["none"]},
		{kind: "verdict", state: "great", pool: verdictPhrases["great"]},
		{kind: "verdict", state: "good", pool: verdictPhrases["good"]},
		{kind: "verdict", state: "caution", pool: verdictPhrases["caution"]},
		{kind: "verdict", state: "rest", pool: verdictPhrases["rest"]},
	}

	start := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range pools {
		if len(tc.pool) < 3 {
			t.Errorf("%s/%s has %d phrases, want at least 3", tc.kind, tc.state, len(tc.pool))
		}
		seen := make([]bool, len(tc.pool))
		for day := 0; day < 500; day++ {
			date := start.AddDate(0, 0, day).Format("2006-01-02")
			index := phraseIndex(date, tc.kind, tc.state, len(tc.pool))
			seen[index] = true
		}
		for index, used := range seen {
			if !used {
				t.Errorf("%s/%s phrase %d was never selected across 500 days", tc.kind, tc.state, index)
			}
		}
	}
}

func TestInsightPhrasesAreNonJudgmental(t *testing.T) {
	// Deliberately small and obvious. The point is to catch a sentence that
	// frames a low reading as a personal failure, not to police every word.
	denylist := []string{
		"bad", "fail", "disappoint", "lazy", "pathetic", "weak",
		"lousy", "excuse", "should have", "let you down", "not good enough",
		"unfortunately", "sorry",
	}

	pools := map[string][]string{}
	for state, pool := range sleepPhrases {
		pools["sleep/"+state] = pool
	}
	for state, pool := range energyPhrases {
		pools["energy/"+state] = pool
	}
	for state, pool := range recoveryPhrases {
		pools["recovery/"+state] = pool
	}
	for state, pool := range workoutPhrases {
		pools["workout/"+state] = pool
	}
	for state, pool := range verdictPhrases {
		pools["verdict/"+state] = pool
	}

	for name, pool := range pools {
		for _, phrase := range pool {
			lower := strings.ToLower(phrase)
			for _, word := range denylist {
				if strings.Contains(lower, word) {
					t.Errorf("%s contains judgmental word %q: %q", name, word, phrase)
				}
			}
		}
	}
}
