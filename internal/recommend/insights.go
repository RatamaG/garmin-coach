package recommend

import (
	"fmt"
	"hash/fnv"
)

// Insight is one short card in the dashboard. Each insight covers a single
// signal that actually had data today; the list is assembled in Recommend and
// serialised as "insights" inside the recommendation object.
//
// Kind is a stable taxonomy used by the dashboard for labels: "sleep",
// "energy", "recovery", "workout" and "verdict". Tier reuses the overall Tier
// type so the existing colors carry over, but it is per-insight: a poor night's
// sleep can be a caution card even on a day whose overall verdict is good.
type Insight struct {
	Kind     string `json:"kind"`
	Headline string `json:"headline"`
	Body     string `json:"body"`
	Tier     Tier   `json:"tier"`
}

// Phrase pools. Each state has several neutral or warm, matter-of-fact
// phrasings. pickPhrase chooses one deterministically from the day's date, the
// kind and the state, so a refresh is stable while different days read
// differently. No phrasing treats a low number, a short night or an easy
// session as a personal failure; they describe the reading and suggest what it
// might mean for today.
var (
	sleepPhrases = map[string][]string{
		"excellent": {
			"Sleep scored %d — a full, restorative night. A good day to take on a little more.",
			"%d for sleep last night, right at the top of the range. Energy should be on your side today.",
			"A strong night at %d. The day is yours to use, with an easy evening to keep the streak going.",
			"Sleep came in at %d, about as good as it gets. Enjoy the lift.",
		},
		"good": {
			"Sleep scored %d — solid and steady. A normal training day fits nicely.",
			"%d for sleep is a good place to be. Keep the pace kind and the evening slow.",
			"A comfortable night at %d. Nothing to chase, nothing to fix.",
			"Sleep came in at %d, a reliable night. Today can follow its usual rhythm.",
		},
		"fair": {
			"Sleep scored %d — enough to function, not quite a full tank. A moderate day is a good fit.",
			"%d for sleep looks like a night that did its job without extra. Keep today's effort comfortable.",
			"Sleep landed at %d. A workable place to start; just leave a little room in the day.",
			"At %d, sleep was fair-to-middling. A steady day and an early night should feel right.",
		},
		"poor": {
			"Sleep scored %d. A lighter day and an earlier night would sit well after this one.",
			"%d for sleep — a short night. Today can be gentle; rest is productive too.",
			"Sleep came in at %d. Nothing to fix here, just a good day to move slowly and wind down early.",
			"Last night's sleep scored %d. Keep the plan simple and give the evening back to yourself.",
		},
	}

	energyPhrases = map[string][]string{
		"very-high": {
			"Body Battery is at %d/100 — plenty in reserve. A good day to use it.",
			"%d/100 on the Body Battery. Energy is on your side today.",
			"Body Battery reads %d/100, near the top. A harder session fits if you want one.",
			"At %d/100, the battery is well charged. Make the most of it without overreaching.",
		},
		"high": {
			"Body Battery is at %d/100. A comfortable reserve for a normal day.",
			"%d/100 on the Body Battery — enough for the usual rhythm.",
			"At %d/100, energy looks steady. Keep the effort moderate and see how the day goes.",
			"Body Battery is at %d/100. A dependable amount to work with.",
		},
		"medium": {
			"Body Battery is at %d/100. A moderate day keeps something in the tank for later.",
			"%d/100 on the Body Battery — a day to pace rather than sprint.",
			"At %d/100, energy is mid-range. Gentle movement and a calm evening fit well.",
			"Body Battery sits at %d/100. There is enough for the essentials and a little more.",
		},
		"low": {
			"Body Battery is at %d/100. A quieter day is a fair way to spend it.",
			"%d/100 on the Body Battery — a light reserve. Rest is the useful move today.",
			"At %d/100, energy is running light. Keep things easy and let the battery refill.",
			"Body Battery sits at %d/100. A slow day now can pay off later in the week.",
		},
	}

	recoveryPhrases = map[string][]string{
		"balanced": {
			"HRV is %d ms and sitting inside your personal range. That's a steady recovery signal.",
			"Last night's HRV (%d ms) lines up with your baseline — nothing unusual to work around today.",
			"HRV came in at %d ms, balanced against your own history. A normal day fits.",
			"At %d ms, HRV is in its usual place. Your body is ticking along as expected.",
		},
		"unbalanced": {
			"HRV is %d ms, a little outside your usual range. An easier day and a calm evening can help it settle.",
			"Last night's HRV (%d ms) moved outside your baseline. Nothing dramatic — just a good day to keep the effort moderate.",
			"HRV sits at %d ms, outside its recent range. Treat today as a chance to top up rather than push.",
			"%d ms is a step away from your usual HRV. Keep things comfortable and let the range find itself again.",
		},
		"below": {
			"HRV is %d ms, below your personal baseline. A lighter day gives recovery room to catch up.",
			"Last night's HRV (%d ms) is lower than usual for you. Rest and an early night are a good plan, not a problem.",
			"At %d ms, HRV is under its recent range. Keep today gentle and let it come back on its own.",
			"%d ms is below your usual HRV. That's useful information: today can be a quieter one.",
		},
		"compared": {
			"HRV is %d ms against your recent average of %d ms. A close match — your recovery looks steady.",
			"Last night's HRV (%d ms) is near your %d ms average. Nothing out of the ordinary.",
			"HRV came in at %d ms; your recent average is %d ms. That's in familiar territory.",
			"At %d ms, HRV is right around your %d ms average. A familiar baseline.",
		},
		"noted": {
			"Last night's HRV was %d ms. Once a few more nights are in, this will have a personal range to compare with.",
			"HRV came in at %d ms. Still building a baseline, so this reads as a single night for now.",
			"Last night's HRV was %d ms. No baseline yet — just noting the number.",
		},
		"rhr-elevated": {
			"Resting HR is %d bpm, up from your recent average of %d. A gentler day is a reasonable response.",
			"Resting HR sits at %d bpm against your %d bpm average. Worth keeping today's effort comfortable.",
			"At %d bpm, resting HR is above your usual %d. Rest and hydration are good company today.",
		},
		"rhr-steady": {
			"Resting HR is %d bpm, in line with your recent average of %d. Steady as usual.",
			"Resting HR came in at %d bpm against your %d bpm average. Nothing unusual there.",
			"%d bpm resting HR, right around your %d bpm average. A familiar baseline.",
		},
		"rhr-only": {
			"Resting HR is %d bpm. After a few more days this will have a personal average to compare with.",
			"Resting HR came in at %d bpm. Still gathering history, so this is a single reading for now.",
			"%d bpm resting HR last night. The baseline is still building.",
		},
	}

	workoutPhrases = map[string][]string{
		"harder": {
			"%s %s ran stronger than usual: %s, against your recent average of %s. Good session — pair it with an easy evening.",
			"%s %s was above your recent pattern: %s, compared with %s. That's a solid effort; recovery is part of it.",
			"%s %s came in harder than usual — %s, versus %s recently. A good day to keep the rest gentle.",
			"%s %s pushed past your usual shape: %s, against %s. Nice work; leave some room to recharge.",
		},
		"lighter": {
			"%s %s was lighter than your usual: %s, against a recent average of %s. A calm session counts — it keeps the rhythm going.",
			"%s %s stayed on the easy side: %s, compared with %s. That's a fine choice on a quieter day.",
			"%s %s was shorter or easier than usual: %s, versus %s recently. Movement is movement; nothing to make up for.",
			"%s %s took a gentler shape: %s, against %s. An easy session is a legitimate one.",
		},
		"typical": {
			"%s %s was in line with your recent pattern: %s. Consistency looks good on you.",
			"%s %s matched your usual shape: %s. A dependable session.",
			"%s %s followed your normal pattern: %s. Steady work.",
			"%s %s sat right in your usual range: %s. Familiar and reliable.",
		},
		"no-baseline": {
			"Only %d earlier %s session%s so far — not enough for a personal comparison yet.",
			"%d %s session%s in your recent history; the personal baseline is still building.",
			"With %d earlier %s session%s, there's no personal yardstick for this type yet.",
		},
		"first-session": {
			"No earlier %s sessions in your recent history yet — this is the first marker.",
			"First %s session on record here; future ones will have something to compare with.",
			"No prior %s sessions to compare with yet. Noted for next time.",
		},
		"none": {
			"No workout logged today or yesterday. Rest is part of the plan too.",
			"Nothing logged in the last two days. A quiet stretch is a fine way to train.",
			"No recent workout on the watch. Easy movement or a full rest both count.",
			"The last two days are workout-free. That can be exactly the right call.",
		},
	}

	verdictPhrases = map[string][]string{
		"great": {
			"Sleep and energy are both in a strong place. A harder session fits today if you feel up to it.",
			"The signals line up well. Use the day, then protect the evening.",
			"Recovery looks generous today. Push a little if you want to; the basics are covered.",
			"A bright read across the board. Make the most of it without overreaching.",
		},
		"good": {
			"The signals look steady. A normal training day sits well.",
			"Nothing is asking for special treatment today. Keep the effort moderate and enjoy it.",
			"A balanced read: enough in the tank for the usual routine.",
			"Today looks like a good ordinary day. Consistency is the win.",
		},
		"caution": {
			"A few signals suggest keeping it moderate today — an easy session or a walk is plenty.",
			"The read is mixed, so a gentler pace fits. You can still move, just with room to spare.",
			"Today rewards a lighter touch. Choose the version of the plan that leaves you fresher.",
			"Some signals are asking for care. Easy movement and an early night are a good combination.",
		},
		"rest": {
			"Recovery is the theme today. Rest, water, and an early night are a good plan.",
			"The signals point to a down day. Rest is the training that makes the rest possible.",
			"Today is better spent refilling. Keep it gentle and let tomorrow do the pushing.",
			"A quiet day is the useful move. Sleep and hydration first.",
		},
	}
)

// buildInsights produces one entry per signal that has data today, then the
// overall verdict last. Absent signals are omitted rather than padded with an
// empty card. The dashboard renders the verdict first and the rest beneath it.
func buildInsights(t today, b baseline, workout workoutReadout, tier Tier, date string) []Insight {
	insights := make([]Insight, 0, 5)

	if t.hasSleep {
		insights = append(insights, sleepInsight(t, b, date))
	}
	if t.hasBattery {
		insights = append(insights, energyInsight(t, date))
	}
	if t.hasHRV || t.hasRHR {
		insights = append(insights, recoveryInsight(t, b, date))
	}
	if workout.state != "" {
		insights = append(insights, workoutInsight(workout, date))
	}
	insights = append(insights, verdictInsight(tier, date))

	return insights
}

func sleepInsight(t today, b baseline, date string) Insight {
	state := sleepState(t.sleepScore)
	body := pickPhrase(date, "sleep", state, sleepPhrases[state], t.sleepScore)
	if len(b.sleep) >= minBaselineDays {
		body += fmt.Sprintf(" Your recent average is %d.", average(b.sleep))
	}

	return Insight{
		Kind:     "sleep",
		Headline: fmt.Sprintf("%d/100 · %s", t.sleepScore, sleepLabel(t.sleepScore)),
		Body:     body,
		Tier:     sleepTier(t.sleepScore),
	}
}

func energyInsight(t today, date string) Insight {
	state := batteryState(t.battery)
	return Insight{
		Kind:     "energy",
		Headline: fmt.Sprintf("%d/100", t.battery),
		Body:     pickPhrase(date, "energy", state, energyPhrases[state], t.battery),
		Tier:     batteryTier(t.battery),
	}
}

func recoveryInsight(t today, b baseline, date string) Insight {
	state, args, headline, tier := recoveryReading(t, b)
	return Insight{
		Kind:     "recovery",
		Headline: headline,
		Body:     pickPhrase(date, "recovery", state, recoveryPhrases[state], args...),
		Tier:     tier,
	}
}

// recoveryReading picks the most specific recovery state available and returns
// the arguments its phrase pool expects. Garmin's own HRV status is preferred
// because it is already computed against the user's baseline.
func recoveryReading(t today, b baseline) (state string, args []any, headline string, tier Tier) {
	if t.hasHRV {
		switch t.hrvStatus {
		case "BALANCED":
			return "balanced", []any{t.hrv}, "Balanced", TierGood
		case "UNBALANCED":
			return "unbalanced", []any{t.hrv}, "Outside usual range", TierCaution
		case "LOW", "POOR":
			return "below", []any{t.hrv}, "Below usual range", TierCaution
		}
		if len(b.hrv) >= minBaselineDays {
			avg := average(b.hrv)
			return "compared", []any{t.hrv, avg}, fmt.Sprintf("%d ms", t.hrv), TierGood
		}
		return "noted", []any{t.hrv}, fmt.Sprintf("%d ms", t.hrv), TierGood
	}

	if len(b.rhr) >= minBaselineDays {
		avg := average(b.rhr)
		if t.rhr-avg >= rhrElevatedBPM {
			return "rhr-elevated", []any{t.rhr, avg}, fmt.Sprintf("%d bpm", t.rhr), TierCaution
		}
		return "rhr-steady", []any{t.rhr, avg}, fmt.Sprintf("%d bpm", t.rhr), TierGood
	}
	return "rhr-only", []any{t.rhr}, fmt.Sprintf("%d bpm", t.rhr), TierGood
}

func workoutInsight(w workoutReadout, date string) Insight {
	headline := workoutHeadline(w.state)

	if w.state == "none" {
		return Insight{
			Kind:     "workout",
			Headline: headline,
			Body:     pickPhrase(date, "workout", "none", workoutPhrases["none"]),
			Tier:     TierGood,
		}
	}

	// The first sentence always carries the actual numbers, so the varied
	// second sentence never has to invent a comparison.
	body := fmt.Sprintf("%s %s: %s.", w.when, w.label, w.summary)
	switch w.state {
	case "harder", "lighter", "typical":
		body = pickPhrase(date, "workout", w.state, workoutPhrases[w.state],
			w.when, w.label, w.summary, w.baseline)
	case "no-baseline":
		body += " " + pickPhrase(date, "workout", "no-baseline", workoutPhrases["no-baseline"],
			w.priorCount, w.label, plural(w.priorCount))
	case "first-session":
		body += " " + pickPhrase(date, "workout", "first-session", workoutPhrases["first-session"], w.label)
	}

	return Insight{
		Kind:     "workout",
		Headline: headline,
		Body:     body,
		Tier:     TierGood,
	}
}

func verdictInsight(tier Tier, date string) Insight {
	return Insight{
		Kind:     "verdict",
		Headline: headlineFor(tier),
		Body:     pickPhrase(date, "verdict", string(tier), verdictPhrases[string(tier)]),
		Tier:     tier,
	}
}

// pickPhrase selects a phrase deterministically from the day's date, the
// insight kind and the state. Refreshing the page on the same day with the same
// data therefore keeps the same wording, while a new day can choose another
// phrase. This is a hash, not randomness, so no state is stored anywhere.
func pickPhrase(date, kind, state string, pool []string, args ...any) string {
	if len(pool) == 0 {
		return ""
	}
	phrase := pool[phraseIndex(date, kind, state, len(pool))]
	if len(args) == 0 {
		return phrase
	}
	return fmt.Sprintf(phrase, args...)
}

func phraseIndex(date, kind, state string, length int) int {
	if length <= 0 {
		return 0
	}
	if date == "" {
		date = "unknown-date"
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(date))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(state))

	return int(h.Sum32() % uint32(length))
}

func sleepState(score int) string {
	switch {
	case score >= sleepExcellentMin:
		return "excellent"
	case score >= sleepGoodMin:
		return "good"
	case score >= sleepFairMin:
		return "fair"
	default:
		return "poor"
	}
}

// sleepLabel is the card-sized version of the band. "Short" is used instead of
// Garmin's "Poor" label so the card describes the night without sounding like a
// judgment of the person.
func sleepLabel(score int) string {
	switch sleepState(score) {
	case "excellent":
		return "Excellent"
	case "good":
		return "Good"
	case "fair":
		return "Fair"
	default:
		return "Short"
	}
}

func sleepTier(score int) Tier {
	switch sleepState(score) {
	case "excellent":
		return TierGreat
	case "good":
		return TierGood
	default:
		return TierCaution
	}
}

func batteryState(battery int) string {
	switch {
	case battery >= batteryVeryHighMin:
		return "very-high"
	case battery >= batteryHighMin:
		return "high"
	case battery >= batteryMediumMin:
		return "medium"
	default:
		return "low"
	}
}

func batteryTier(battery int) Tier {
	switch batteryState(battery) {
	case "very-high":
		return TierGreat
	case "high", "medium":
		return TierGood
	default:
		return TierCaution
	}
}

// workoutHeadline is deliberately descriptive rather than evaluative: a lighter
// session gets the same neutral framing as a harder one.
func workoutHeadline(state string) string {
	switch state {
	case "harder":
		return "Harder than usual"
	case "lighter":
		return "Lighter than usual"
	case "typical":
		return "In your usual range"
	case "no-baseline":
		return "Baseline building"
	case "first-session":
		return "First of its kind"
	default:
		return "No recent workout"
	}
}
