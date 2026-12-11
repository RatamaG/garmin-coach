package garmin

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// activityListLimit bounds one activities request. The Personal API pages the
// list with start/limit; a single 100-activity page covers far more than the
// short personal-history window this dashboard asks for.
const activityListLimit = 100

// Activity is one completed workout from Garmin's activity list.
//
// Field names and availability were checked against a real Personal API
// response (the live /activitylist-service/activities/search/activities
// endpoint), not guessed from the Swagger page:
//
//   - activityId, activityName, activityType.typeKey, startTimeLocal,
//     duration, distance, calories, averageHR and maxHR are present on every
//     activity in the sample.
//   - aerobicTrainingEffect and anaerobicTrainingEffect (Garmin's 0-5 Training
//     Effect scale) are present on every activity in the sample. This is the
//     intensity signal the recommendation compares.
//   - activityTrainingLoad is present only on a small subset (it appeared on
//     tennis but not on the cardio activities in the same sample), so it is
//     kept as an optional field and is not used for comparisons.
//   - trainingEffectLabel is likewise sparse in the list response.
//
// Training Effect is Garmin's own metric, not a number invented here:
// https://www.garmin.com/en-US/garmin-technology/running-science/physiological-measurements/aerobic-training-effect/
//
// Pointers are used for metrics a device may omit, matching Stats and
// SleepStats. Date and StartTime are the wall-clock values Garmin shows in
// Garmin Connect: the Personal API returns startTimeLocal without a zone.
type Activity struct {
	ID        int64  `json:"id"`
	Name      string `json:"name,omitempty"`
	Type      string `json:"type,omitempty"`
	Date      string `json:"date"`
	StartTime string `json:"startTime,omitempty"`

	DurationSeconds int     `json:"durationSeconds"`
	DistanceMeters  float64 `json:"distanceMeters,omitempty"`
	Calories        int     `json:"calories,omitempty"`

	AverageHeartRate *int `json:"averageHeartRate,omitempty"`
	MaxHeartRate     *int `json:"maxHeartRate,omitempty"`

	// AerobicTrainingEffect and AnaerobicTrainingEffect use Garmin's 0-5
	// scale (0 none, 1 minor, 2 maintaining, 3 improving, 4 highly improving,
	// 5 overreaching). See the package doc comment and the URL above.
	AerobicTrainingEffect   *float64 `json:"aerobicTrainingEffect,omitempty"`
	AnaerobicTrainingEffect *float64 `json:"anaerobicTrainingEffect,omitempty"`
	TrainingEffectLabel     string   `json:"trainingEffectLabel,omitempty"`

	// TrainingLoad mirrors activityTrainingLoad when Garmin includes it. It is
	// sparse in the real response, so callers must not treat it as available.
	TrainingLoad *float64 `json:"trainingLoad,omitempty"`

	ModerateIntensityMinutes *int `json:"moderateIntensityMinutes,omitempty"`
	VigorousIntensityMinutes *int `json:"vigorousIntensityMinutes,omitempty"`
}

// RecentActivities returns completed activities whose local start date falls
// in the inclusive [start, end] range, newest first.
//
// The endpoint is the same Personal API activity list used by Garmin's official
// Python client (search_activities):
//
//	GET /activitylist-service/activities/search/activities?start=0&limit=100
//	    &startDate=YYYY-MM-DD&endDate=YYYY-MM-DD
//
// The date parameters are camelCase startDate/endDate. An earlier guess at
// snake_case start_date/end_date is accepted by the server but silently ignored;
// it was verified live that camelCase is the form that actually filters.
// Reference: https://github.com/garmin/connect-personal-api-python
//
// An empty list is reported as ErrNoData, matching the other fetchers. A
// malformed response is an error; individual activities with no usable start
// time are skipped rather than failing the whole list.
func (c *Client) RecentActivities(ctx context.Context, start, end time.Time) ([]Activity, error) {
	if !c.Configured() {
		return nil, ErrNoAPIKey
	}

	body, err := c.get(ctx, "/activitylist-service/activities/search/activities", url.Values{
		"start":     {"0"},
		"limit":     {strconv.Itoa(activityListLimit)},
		"startDate": {start.Format(dateLayout)},
		"endDate":   {end.Format(dateLayout)},
	})
	if err != nil {
		return nil, err
	}

	var raw []activityDTO
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("Garmin returned an unreadable activity list")
	}

	out := make([]Activity, 0, len(raw))
	for _, dto := range raw {
		activity, ok := dto.activity()
		if !ok {
			continue
		}
		out = append(out, activity)
	}
	if len(out) == 0 {
		return nil, ErrNoData
	}

	// The endpoint is already newest-first, but sorting locally keeps the
	// recommendation deterministic if Garmin changes the order.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date > out[j].Date
		}
		return out[i].StartTime > out[j].StartTime
	})
	return out, nil
}

// activityDTO is the JSON shape of one element in the search/activities list.
// Numeric fields are floats because Garmin sends values like 5801.4267 and
// 126.0; decoding those into int would fail.
type activityDTO struct {
	ActivityID   int64  `json:"activityId"`
	ActivityName string `json:"activityName"`
	ActivityType struct {
		TypeKey string `json:"typeKey"`
	} `json:"activityType"`
	StartTimeLocal string   `json:"startTimeLocal"`
	Duration       *float64 `json:"duration"`
	Distance       *float64 `json:"distance"`
	Calories       *float64 `json:"calories"`
	AverageHR      *float64 `json:"averageHR"`
	MaxHR          *float64 `json:"maxHR"`

	AerobicTrainingEffect   *float64 `json:"aerobicTrainingEffect"`
	AnaerobicTrainingEffect *float64 `json:"anaerobicTrainingEffect"`
	TrainingEffectLabel     string   `json:"trainingEffectLabel"`
	ActivityTrainingLoad    *float64 `json:"activityTrainingLoad"`

	ModerateIntensityMinutes *int `json:"moderateIntensityMinutes"`
	VigorousIntensityMinutes *int `json:"vigorousIntensityMinutes"`
}

func (dto activityDTO) activity() (Activity, bool) {
	date, clock, ok := parseActivityStart(dto.StartTimeLocal)
	if !ok || dto.ActivityID == 0 {
		return Activity{}, false
	}

	out := Activity{
		ID:                       dto.ActivityID,
		Name:                     strings.TrimSpace(dto.ActivityName),
		Type:                     strings.TrimSpace(dto.ActivityType.TypeKey),
		Date:                     date,
		StartTime:                clock,
		DurationSeconds:          wholeOrZero(dto.Duration),
		DistanceMeters:           floatOrZero(dto.Distance),
		Calories:                 wholeOrZero(dto.Calories),
		AverageHeartRate:         positiveInt(dto.AverageHR),
		MaxHeartRate:             positiveInt(dto.MaxHR),
		AerobicTrainingEffect:    positiveFloat(dto.AerobicTrainingEffect),
		AnaerobicTrainingEffect:  positiveFloat(dto.AnaerobicTrainingEffect),
		TrainingEffectLabel:      strings.TrimSpace(dto.TrainingEffectLabel),
		TrainingLoad:             positiveFloat(dto.ActivityTrainingLoad),
		ModerateIntensityMinutes: positive(dto.ModerateIntensityMinutes),
		VigorousIntensityMinutes: positive(dto.VigorousIntensityMinutes),
	}
	if out.DurationSeconds <= 0 {
		return Activity{}, false
	}
	return out, true
}

// parseActivityStart accepts both forms seen in real Personal API responses:
// the list uses "2006-01-02 15:04:05" and the single-activity detail endpoint
// uses "2006-01-02T15:04:05.0". The timestamps are wall-clock values, so they
// are parsed in UTC and formatted without applying a server offset.
func parseActivityStart(value string) (date, clock string, ok bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", false
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		time.RFC3339Nano,
	} {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			return parsed.Format(dateLayout), parsed.Format("15:04"), true
		}
	}
	return "", "", false
}

// wholeOrZero rounds a Garmin float duration/calorie value to a whole unit.
func wholeOrZero(v *float64) int {
	if v == nil || *v <= 0 {
		return 0
	}
	return int(math.Round(*v))
}

func positiveInt(v *float64) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	n := int(math.Round(*v))
	return &n
}

func positiveFloat(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	return v
}
