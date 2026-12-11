// Package recommend turns one day of Garmin stats (plus an optional personal
// baseline built from recent days) into a short, friendly readout.
//
// This is a heuristic, not Garmin's own Training Readiness algorithm and not a
// medical device. It deliberately uses Garmin's published score bands where
// they exist, and compares HRV / resting heart rate with the user's own recent
// history rather than with a universal "good" number.
//
// Sources for the bands and rules below:
//
//   - Sleep score bands (Excellent 90-100, Good 80-89, Fair 60-79, Poor below
//     60): Garmin Support "Garmin Sleep Tracking",
//     https://support.garmin.com/en-US/?faq=mBRMf4ks7XAQ03qtsbI8J6
//     also Garmin Blog, "How well do you sleep? New data examines Garmin
//     users' sleep", https://www.garmin.com/en-US/blog/fitness/how-well-do-you-sleep-new-data-examines-garmin-users-sleep/
//
//   - Body Battery bands (0-25 low, 26-50 medium, 51-75 high, 76-100 very
//     high reserve energy): Garmin owner's manual,
//     https://www8.garmin.com/manuals/webhelp/fenix6-6ssport/EN-US/GUID-87E1392B-2C55-40B7-A1FF-3AB9252DA0A0.html
//
//   - HRV status (balanced/unbalanced/low/poor) is defined against a personal
//     baseline, not a fixed millisecond value: Garmin Technology "HRV Status",
//     https://www.garmin.com/en-US/garmin-technology/health-science/hrv-status
//     Garmin Blog, "Understanding the HRV Status on Your Garmin Smartwatch",
//     https://www.garmin.com/en-US/blog/fitness/understanding-the-hrv-status-on-your-garmin-smartwatch/
//
//   - Resting heart rate should be read against the user's own 7-day average /
//     longer history, not a universal threshold: Garmin Blog,
//     https://www.garmin.com/en-US/blog/health/garmin-users-with-higher-activity-levels-have-lower-resting-heart-rates/
//
//   - Training Readiness bands (Prime 95-100, High 75-94, Moderate 50-74, Low
//     25-49, Poor 1-24) for context on how Garmin frames readiness:
//     https://www8.garmin.com/manuals/webhelp/GUID-708A8F4D-9A78-49CF-9528-DE109BBCC472/EN-US/GUID-C21BE0C8-A08E-4DA1-B6C6-2E0E2DDDB372.html
//     This app does not fetch a Training Readiness score, so the sleep,
//     Body Battery, HRV and resting-HR signals below are used as a proxy.
//
//   - Training Effect (0 none, 1 minor, 2 maintaining, 3 improving, 4 highly
//     improving, 5 overreaching) is Garmin's own 0-5 intensity scale:
//     https://www.garmin.com/en-US/garmin-technology/running-science/physiological-measurements/aerobic-training-effect/
//     The workout note compares aerobic Training Effect, duration and average
//     heart rate with the person's earlier sessions of the same activity type.
//     It is a descriptive comparison, not Garmin Training Load and not a
//     readiness score. The per-activity activityTrainingLoad field exists in
//     the live API but was absent from most activities, so it is not used.
//     Like the other signals here, the workout note does not change the tier;
//     it explains recent training in the same plain, non-medical voice.
//
// The dashboard renders the Recommendation as several short insight cards (see
// insights.go). Each card has a pool of phrasings per state, chosen
// deterministically from the date, kind and state so a refresh is stable and a
// new day can read differently. Every phrasing is written as a neutral or
// warmly matter-of-fact observation plus what it suggests for today: a short
// night, a low Body Battery or a lighter session is useful information, not a
// personal failure.
package recommend

import (
	"fmt"
	"strings"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
)

// Tier is the coarse mood the dashboard uses for color and icon choice.
type Tier string

const (
	TierRest    Tier = "rest"
	TierCaution Tier = "caution"
	TierGood    Tier = "good"
	TierGreat   Tier = "great"
)

// Recommendation is the JSON shape returned inside /api/stats. Insights is the
// card list the dashboard renders; Headline, Body and Tier remain for backward
// compatibility and give the page one overall read at a glance.
type Recommendation struct {
	Headline    string    `json:"headline"`
	Body        string    `json:"body"`
	WorkoutNote string    `json:"workoutNote,omitempty"`
	Tier        Tier      `json:"tier"`
	HasBaseline bool      `json:"hasBaseline"`
	Insights    []Insight `json:"insights"`
}

const (
	// Garmin sleep-score bands (see package comment).
	sleepExcellentMin = 90
	sleepGoodMin      = 80
	sleepFairMin      = 60

	// Garmin Body Battery bands (see package comment).
	batteryVeryHighMin = 76
	batteryHighMin     = 51
	batteryMediumMin   = 26

	// minBaselineDays avoids pretending that one or two readings are a trend.
	// Garmin itself needs about 7 days before a weekly HRV average appears and
	// around 3 weeks before a full HRV baseline is ready (source in the package
	// comment). For workouts, the same minimum means three earlier sessions of
	// the same activity type. Three stored days is a modest local minimum; below
	// that this package explicitly falls back to today-only advice or says the
	// workout type has no personal baseline yet.
	minBaselineDays = 3

	// rhrElevatedBPM is an engineering threshold, not a Garmin or medical
	// cutoff. Garmin publishes no fixed bpm band and instead says to compare
	// resting HR with your own 7-day/longer average. A rise of 5 bpm over the
	// personal average is treated as one cautious signal; a lower RHR is not
	// rewarded, because unusually low values can also accompany fatigue.
	rhrElevatedBPM = 5
)

type today struct {
	sleepScore int
	hasSleep   bool

	battery    int
	hasBattery bool

	hrv       int
	hrvStatus string
	hasHRV    bool

	rhr    int
	hasRHR bool
}

type baseline struct {
	sleep []int
	hrv   []int
	rhr   []int
}

// Recommend produces a short headline, a 1-2 sentence explanation, and a tier,
// plus one short insight per signal that has data today. history and activities
// may be nil or short; in that case the explanation says plainly that there is
// no personal baseline yet and the advice is based on today only. The workout
// comparison is descriptive: it does not change the recovery tier.
func Recommend(stats garmin.Stats, history []garmin.Stats, activities []garmin.Activity) Recommendation {
	t := readToday(stats)
	b := buildBaseline(history, stats.Date)
	workout := workoutComparison(stats.Date, activities)

	if !t.hasSleep && !t.hasBattery && !t.hasHRV && !t.hasRHR && !workout.hasRecent {
		return Recommendation{
			Headline:    "Not enough data yet",
			Body:        "Garmin didn't return sleep, Body Battery, HRV, or resting heart rate for today, so there isn't a readout to give. Sync your watch and check again.",
			WorkoutNote: workout.note,
			Tier:        TierCaution,
			HasBaseline: false,
			Insights:    []Insight{},
		}
	}

	// Score the day from the published bands. The points are a simple local
	// weighting, not a Garmin formula: sleep and Body Battery are the primary
	// signals, while Garmin's own HRV status (already relative to the user's
	// baseline) adjusts the result.
	score := 0

	if t.hasSleep {
		switch {
		case t.sleepScore >= sleepExcellentMin:
			score += 2
		case t.sleepScore >= sleepGoodMin:
			score++
		case t.sleepScore >= sleepFairMin:
			// Fair: neutral.
		default:
			score -= 2
		}
	}

	if t.hasBattery {
		switch {
		case t.battery >= batteryVeryHighMin:
			score += 2
		case t.battery >= batteryHighMin:
			score++
		case t.battery >= batteryMediumMin:
			// Medium: neutral.
		default:
			score -= 2
		}
	}

	switch strings.ToUpper(t.hrvStatus) {
	case "BALANCED":
		score++
	case "UNBALANCED":
		score--
	case "LOW", "POOR":
		score -= 2
	}

	if t.hasRHR && len(b.rhr) >= minBaselineDays && t.rhr-average(b.rhr) >= rhrElevatedBPM {
		score--
	}

	tier := tierFor(score)

	// Guardrails: a poor night's sleep or very low energy is a recovery signal
	// even when another metric looks good. This mirrors Garmin's own framing
	// that sleep and recent recovery dominate readiness.
	if t.hasSleep && t.sleepScore < sleepFairMin && (tier == TierGood || tier == TierGreat) {
		tier = TierCaution
	}
	if t.hasBattery && t.battery <= 25 && (tier == TierGood || tier == TierGreat) {
		tier = TierCaution
	}
	// Garmin describes LOW as well below the personal baseline and POOR as
	// below healthy age norms; either is a recovery warning even if last
	// night's sleep and energy look strong.
	switch t.hrvStatus {
	case "LOW", "POOR":
		if tier == TierGood || tier == TierGreat {
			tier = TierCaution
		}
	}

	note := baselineNote(t, b)
	body := firstSentence(t)
	switch {
	case note != "":
		body += " " + note
	case workout.hasBaseline:
		body += " Not enough recent sleep and HRV history for a personal recovery baseline yet"
	default:
		body += " Not enough history for a personal baseline yet — this reads today only"
	}
	if workout.note != "" {
		body += ". " + workout.note
	}
	body += " " + capitalizeFirst(adviceFor(tier))

	return Recommendation{
		Headline:    headlineFor(tier),
		Body:        body,
		WorkoutNote: workout.note,
		Tier:        tier,
		HasBaseline: note != "" || workout.hasBaseline,
		Insights:    buildInsights(t, b, workout, tier, stats.Date),
	}
}

func readToday(stats garmin.Stats) today {
	var t today

	if stats.Sleep != nil && stats.Sleep.Score != nil {
		t.hasSleep = true
		t.sleepScore = clamp(*stats.Sleep.Score, 0, 100)
	}

	if stats.BodyBattery != nil {
		switch {
		case stats.BodyBattery.Latest != nil:
			t.hasBattery = true
			t.battery = clamp(*stats.BodyBattery.Latest, 0, 100)
		case stats.BodyBattery.Max != nil:
			t.hasBattery = true
			t.battery = clamp(*stats.BodyBattery.Max, 0, 100)
		}
	}

	if stats.HRV != nil && stats.HRV.LastNightAvg > 0 {
		t.hasHRV = true
		t.hrv = stats.HRV.LastNightAvg
		t.hrvStatus = strings.ToUpper(strings.TrimSpace(stats.HRV.Status))
	}

	if stats.RestingHeartRate != nil && stats.RestingHeartRate.Value > 0 {
		t.hasRHR = true
		t.rhr = stats.RestingHeartRate.Value
	}

	return t
}

func buildBaseline(history []garmin.Stats, todayDate string) baseline {
	var b baseline
	for _, day := range history {
		if todayDate != "" && day.Date == todayDate {
			continue
		}
		if day.Sleep != nil && day.Sleep.Score != nil && *day.Sleep.Score > 0 {
			b.sleep = append(b.sleep, *day.Sleep.Score)
		}
		if day.HRV != nil && day.HRV.LastNightAvg > 0 {
			b.hrv = append(b.hrv, day.HRV.LastNightAvg)
		}
		if day.RestingHeartRate != nil && day.RestingHeartRate.Value > 0 {
			b.rhr = append(b.rhr, day.RestingHeartRate.Value)
		}
	}
	return b
}

func tierFor(score int) Tier {
	switch {
	case score >= 4:
		return TierGreat
	case score >= 1:
		return TierGood
	case score >= -2:
		return TierCaution
	default:
		return TierRest
	}
}

func headlineFor(tier Tier) string {
	switch tier {
	case TierRest:
		return "Rest day"
	case TierGreat:
		return "Great day to push"
	case TierGood:
		return "Good to train"
	default:
		return "Take it easy"
	}
}

func adviceFor(tier Tier) string {
	switch tier {
	case TierRest:
		return "keep today gentle: rest, hydrate, and aim for an early night."
	case TierCaution:
		return "take it easy; an easy walk or light movement is plenty."
	case TierGreat:
		return "a harder session is fine if you feel up to it."
	default:
		return "a normal training day fits; keep the effort moderate and listen to your body."
	}
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func firstSentence(t today) string {
	var parts []string
	if t.hasSleep {
		parts = append(parts, fmt.Sprintf("Sleep scored %d (%s)", t.sleepScore, sleepBand(t.sleepScore)))
	}
	if t.hasBattery {
		parts = append(parts, fmt.Sprintf("Body Battery is at %d/100", t.battery))
	}
	if len(parts) == 0 {
		switch {
		case t.hasHRV:
			return fmt.Sprintf("Last night's HRV was %d ms.", t.hrv)
		case t.hasRHR:
			return fmt.Sprintf("Resting HR is %d bpm.", t.rhr)
		default:
			return "Garmin returned only partial data today."
		}
	}
	return strings.Join(parts, " and ") + "."
}

// baselineNote returns a factual comparison with the user's recent history, or
// "" when there is not enough history. It never invents an absolute "good HRV"
// number: Garmin's own status is preferred because Garmin computes it against
// the user's personal baseline.
func baselineNote(t today, b baseline) string {
	switch strings.ToUpper(t.hrvStatus) {
	case "BALANCED":
		return "HRV is balanced against your personal baseline"
	case "UNBALANCED":
		return "HRV is outside your personal baseline range"
	case "LOW":
		return "HRV is low against your personal baseline"
	case "POOR":
		return "HRV is well below the healthy range for your age"
	}

	if t.hasRHR && len(b.rhr) >= minBaselineDays {
		return fmt.Sprintf("Resting HR is %d bpm; your recent average is %d", t.rhr, average(b.rhr))
	}
	if t.hasHRV && len(b.hrv) >= minBaselineDays {
		return fmt.Sprintf("HRV is %d ms; your recent average is %d ms", t.hrv, average(b.hrv))
	}
	if t.hasSleep && len(b.sleep) >= minBaselineDays {
		return fmt.Sprintf("Your recent sleep average is %d", average(b.sleep))
	}
	return ""
}

func sleepBand(score int) string {
	switch {
	case score >= sleepExcellentMin:
		return "Excellent"
	case score >= sleepGoodMin:
		return "Good"
	case score >= sleepFairMin:
		return "Fair"
	default:
		return "Poor"
	}
}

func average(values []int) int {
	if len(values) == 0 {
		return 0
	}
	sum := 0
	for _, v := range values {
		sum += v
	}
	// Round to nearest whole number for display; these are integer metrics.
	return (sum + len(values)/2) / len(values)
}

func clamp(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}
