package recommend

import (
	"fmt"
	"strings"
	"time"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
)

const (
	// workoutDateLayout matches the local calendar dates Garmin returns.
	workoutDateLayout = "2006-01-02"

	// The three thresholds below are engineering choices, not Garmin or medical
	// cutoffs. Garmin publishes the 0-5 Training Effect scale but no rule for
	// comparing one session with a person's own history, so this package uses
	// modest deltas and always shows the actual numbers it compared.
	//
	// Garmin Training Effect scale:
	// https://www.garmin.com/en-US/garmin-technology/running-science/physiological-measurements/aerobic-training-effect/
	workoutEffectDelta = 0.5 // one half of a Training Effect band
	workoutHRDeltaBPM  = 5   // same order as the resting-HR comparison above

	// A duration is only called longer/shorter when it differs by at least 15%
	// and by at least five minutes, so a few minutes of drift is not a story.
	workoutDurationRatio         = 0.15
	workoutDurationMinDifference = 5 * 60
)

// workoutReadout is the workout part of the daily recommendation. state mirrors
// the branches the note already uses, so the dashboard can phrase the workout
// insight without re-deriving the comparison. when, label, summary, baseline
// and priorCount are kept for that card; note stays the stable, factual
// sentence used by WorkoutNote and the backward-compatible Body.
type workoutReadout struct {
	note        string
	hasBaseline bool
	hasRecent   bool
	state       string
	when        string
	label       string
	summary     string
	baseline    string
	priorCount  int
}

// workoutComparison compares the most recent workout (today or yesterday) with
// earlier sessions of the same activity type. It compares against the person's
// own history only; no universal "hard workout" threshold is assumed.
//
// The primary signal is Garmin's aerobic Training Effect, which was present on
// every activity in the live sample. Duration and average heart rate are used
// as supporting signals. Garmin's activityTrainingLoad field is deliberately
// not used: it appeared on only one of sixty activities in the sample, so
// treating it as available would be misleading.
func workoutComparison(todayDate string, activities []garmin.Activity) workoutReadout {
	const noWorkout = "No workout logged today or yesterday."

	if todayDate == "" || len(activities) == 0 {
		// No activity data to say anything useful about; the note stays for
		// backward compatibility, but no workout insight is produced.
		return workoutReadout{note: noWorkout}
	}

	today, err := time.ParseInLocation(workoutDateLayout, todayDate, time.UTC)
	if err != nil {
		return workoutReadout{note: noWorkout}
	}
	yesterday := today.AddDate(0, 0, -1).Format(workoutDateLayout)

	var pick *garmin.Activity
	for i := range activities {
		activity := &activities[i]
		if activity.Date != todayDate && activity.Date != yesterday {
			continue
		}
		if pick == nil || activity.Date > pick.Date ||
			(activity.Date == pick.Date && activity.StartTime > pick.StartTime) {
			pick = activity
		}
	}
	if pick == nil {
		return workoutReadout{note: noWorkout, state: "none"}
	}

	prior := make([]garmin.Activity, 0, len(activities))
	for _, activity := range activities {
		if activity.Date >= pick.Date || activity.Type != pick.Type {
			continue
		}
		prior = append(prior, activity)
	}

	when := "Yesterday's"
	if pick.Date == todayDate {
		when = "Today's"
	}
	label := workoutTypeLabel(pick.Type)
	summary := describeWorkout(*pick)

	if len(prior) < minBaselineDays {
		note := fmt.Sprintf("%s %s: %s.", when, label, summary)
		state := "no-baseline"
		if len(prior) == 0 {
			state = "first-session"
			note += fmt.Sprintf(" No earlier %s sessions in your recent history to compare with yet.", label)
		} else {
			note += fmt.Sprintf(" Only %d %s session%s in your recent history to compare with, so there is no personal baseline for this type yet.",
				len(prior), label, plural(len(prior)))
		}
		return workoutReadout{
			note:       note,
			hasRecent:  true,
			state:      state,
			when:       when,
			label:      label,
			summary:    summary,
			priorCount: len(prior),
		}
	}

	harder, lighter, compared := compareWorkout(*pick, prior)
	baseline := describeWorkoutBaseline(prior)

	var note string
	state := "typical"
	switch {
	case harder > lighter:
		state = "harder"
		note = fmt.Sprintf("%s %s was harder than usual: %s, against your recent average of %s.",
			when, label, summary, baseline)
	case lighter > harder:
		state = "lighter"
		note = fmt.Sprintf("%s %s was lighter than usual: %s, against your recent average of %s.",
			when, label, summary, baseline)
	default:
		note = fmt.Sprintf("%s %s was in line with your recent pattern: %s.", when, label, summary)
	}
	return workoutReadout{
		note:        note,
		hasBaseline: compared,
		hasRecent:   true,
		state:       state,
		when:        when,
		label:       label,
		summary:     summary,
		baseline:    baseline,
		priorCount:  len(prior),
	}
}

// compareWorkout returns weighted harder/lighter signals. Training Effect is
// weighted twice because it is Garmin's direct intensity measure; duration and
// average heart rate each contribute one point.
func compareWorkout(pick garmin.Activity, prior []garmin.Activity) (harder, lighter int, compared bool) {
	durations := make([]int, 0, len(prior))
	heartRates := make([]int, 0, len(prior))
	effects := make([]float64, 0, len(prior))
	for _, activity := range prior {
		if activity.DurationSeconds > 0 {
			durations = append(durations, activity.DurationSeconds)
		}
		if activity.AverageHeartRate != nil && *activity.AverageHeartRate > 0 {
			heartRates = append(heartRates, *activity.AverageHeartRate)
		}
		if activity.AerobicTrainingEffect != nil {
			effects = append(effects, *activity.AerobicTrainingEffect)
		}
	}

	if pick.DurationSeconds > 0 && len(durations) >= minBaselineDays {
		averageDuration := average(durations)
		difference := pick.DurationSeconds - averageDuration
		compared = true
		switch {
		case difference >= workoutDurationMinDifference &&
			float64(pick.DurationSeconds) >= float64(averageDuration)*(1+workoutDurationRatio):
			harder++
		case -difference >= workoutDurationMinDifference &&
			float64(pick.DurationSeconds) <= float64(averageDuration)*(1-workoutDurationRatio):
			lighter++
		}
	}

	if pick.AverageHeartRate != nil && len(heartRates) >= minBaselineDays {
		difference := *pick.AverageHeartRate - average(heartRates)
		compared = true
		switch {
		case difference >= workoutHRDeltaBPM:
			harder++
		case difference <= -workoutHRDeltaBPM:
			lighter++
		}
	}

	if pick.AerobicTrainingEffect != nil && len(effects) >= minBaselineDays {
		difference := *pick.AerobicTrainingEffect - averageFloat(effects)
		compared = true
		switch {
		case difference >= workoutEffectDelta:
			harder += 2
		case difference <= -workoutEffectDelta:
			lighter += 2
		}
	}

	return harder, lighter, compared
}

func describeWorkout(activity garmin.Activity) string {
	out := formatWorkoutDuration(activity.DurationSeconds)
	if activity.AverageHeartRate != nil {
		out += fmt.Sprintf(" at %d bpm average", *activity.AverageHeartRate)
	}
	if activity.AerobicTrainingEffect != nil {
		out += fmt.Sprintf(" and a %.1f aerobic Training Effect", *activity.AerobicTrainingEffect)
	}
	return out
}

// describeWorkoutBaseline describes only the metrics that have at least
// minBaselineDays of history, so the comparison never mixes a full duration
// baseline with a single heart-rate reading.
func describeWorkoutBaseline(prior []garmin.Activity) string {
	durations := make([]int, 0, len(prior))
	heartRates := make([]int, 0, len(prior))
	effects := make([]float64, 0, len(prior))
	for _, activity := range prior {
		if activity.DurationSeconds > 0 {
			durations = append(durations, activity.DurationSeconds)
		}
		if activity.AverageHeartRate != nil && *activity.AverageHeartRate > 0 {
			heartRates = append(heartRates, *activity.AverageHeartRate)
		}
		if activity.AerobicTrainingEffect != nil {
			effects = append(effects, *activity.AerobicTrainingEffect)
		}
	}

	parts := make([]string, 0, 3)
	if len(durations) >= minBaselineDays {
		parts = append(parts, formatWorkoutDuration(average(durations)))
	}
	if len(heartRates) >= minBaselineDays {
		parts = append(parts, fmt.Sprintf("%d bpm", average(heartRates)))
	}
	if len(effects) >= minBaselineDays {
		parts = append(parts, fmt.Sprintf("%.1f Training Effect", averageFloat(effects)))
	}

	switch len(parts) {
	case 0:
		return "no comparable history"
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " and " + parts[1]
	default:
		return parts[0] + ", " + parts[1] + " and " + parts[2]
	}
}

func formatWorkoutDuration(seconds int) string {
	if seconds <= 0 {
		return "0m"
	}
	hours := seconds / 3600
	minutes := (seconds % 3600) / 60
	if hours == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dh %02dm", hours, minutes)
}

// workoutTypeLabel turns Garmin's typeKey into something a person would say.
// Unrecognised keys fall back to the key with underscores replaced.
func workoutTypeLabel(key string) string {
	switch key {
	case "indoor_cardio":
		return "cardio"
	case "lap_swimming", "swimming", "open_water_swimming":
		return "swim"
	case "tennis_v2", "tennis":
		return "tennis"
	case "running", "treadmill_running", "trail_running":
		return "run"
	case "walking":
		return "walk"
	case "cycling", "road_biking", "indoor_cycling", "virtual_ride":
		return "ride"
	case "strength_training":
		return "strength session"
	case "hiit":
		return "HIIT session"
	case "":
		return "workout"
	default:
		return strings.ReplaceAll(strings.TrimSuffix(key, "_v2"), "_", " ")
	}
}

func averageFloat(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
