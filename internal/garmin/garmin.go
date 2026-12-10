// Package garmin is a small, read-only client for Garmin's official
// Garmin Connect Personal API.
//
// The Personal API is a self-service, read-only API for a person's own
// Garmin data. You create a Personal API key in Garmin Connect, the app
// exchanges it for a 24-hour bearer token, and then GETs the endpoints
// below. The key is never written to disk; only the short-lived bearer
// token is cached (mode 0600) so restarts do not need a new exchange.
//
// This is not the reverse-engineered Garmin Connect SSO login used by the
// older community libraries. No email/password is involved, and nothing
// here can write to a Garmin account.
package garmin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultBaseURL is Garmin's global Personal API host.
	DefaultBaseURL = "https://personal.connectapi.garmin.com"

	// PersonalAPIKeyURL is where a user creates/revokes a Personal API key.
	PersonalAPIKeyURL = "https://connect.garmin.com/app/settings/personalApiToken"

	tokenPath          = "/personalapitoken-service/personal-api/personal-api-key/token"
	defaultTokenFile   = ".garmin-token.json"
	dateLayout         = "2006-01-02"
	tokenRefreshWindow = time.Hour
	maxResponseBytes   = 8 << 20

	// recentStatsConcurrency bounds the per-day sleep and HRV requests made by
	// RecentStats. The summary and Body Battery endpoints accept date ranges,
	// but sleep and HRV are per-day, so a small worker pool keeps the number of
	// simultaneous Garmin requests polite without making history fetch slowly.
	recentStatsConcurrency = 5
)

var (
	// ErrNoAPIKey means GARMIN_PERSONAL_API_KEY is not configured.
	ErrNoAPIKey = errors.New("GARMIN_PERSONAL_API_KEY is not set")

	// ErrNoData means Garmin had no data for the requested day/endpoint.
	ErrNoData = errors.New("Garmin returned no data")
)

// Config controls the Garmin client. The zero value is usable for tests;
// use ConfigFromEnv in the server.
type Config struct {
	APIKey    string
	BaseURL   string
	TokenFile string
	Timeout   time.Duration
	UserAgent string
}

// ConfigFromEnv reads the non-secret settings plus the API key from the
// environment. The key itself is only ever held in memory (and sent to
// Garmin's token endpoint).
func ConfigFromEnv() Config {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("GARMIN_PERSONAL_API_BASE_URL")), "/")
	if base == "" {
		base = DefaultBaseURL
	}

	tokenFile := strings.TrimSpace(os.Getenv("GARMIN_TOKEN_FILE"))
	if tokenFile == "" {
		tokenFile = defaultTokenFile
	}

	return Config{
		APIKey:    strings.TrimSpace(os.Getenv("GARMIN_PERSONAL_API_KEY")),
		BaseURL:   base,
		TokenFile: tokenFile,
		Timeout:   20 * time.Second,
		UserAgent: "garmin-coach/0.1 (personal rest dashboard)",
	}
}

// Client talks to the Garmin Connect Personal API.
type Client struct {
	cfg  Config
	http *http.Client

	mu               sync.Mutex
	token            string
	tokenExpiry      time.Time
	tokenObtained    time.Time
	tokenFingerprint string
}

// New creates a client. No network calls happen until the first Stats call.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "garmin-coach/0.1"
	}

	return &Client{
		cfg: cfg,
		http: &http.Client{
			Timeout: cfg.Timeout,
			// A bearer token must only go to the configured API host.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Configured reports whether an API key was supplied.
func (c *Client) Configured() bool { return c.cfg.APIKey != "" }

// APIError is a non-2xx response from Garmin.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string { return e.Message }

// Stats is the dashboard's view of one day. Fields are pointers/optional
// because a Garmin device may not record every metric.
type Stats struct {
	Date             string            `json:"date"`
	DateLabel        string            `json:"dateLabel"`
	FetchedAt        time.Time         `json:"fetchedAt"`
	Sleep            *SleepStats       `json:"sleep,omitempty"`
	BodyBattery      *BodyBatteryStats `json:"bodyBattery,omitempty"`
	Steps            *StepsStats       `json:"steps,omitempty"`
	RestingHeartRate *HeartRateStats   `json:"restingHeartRate,omitempty"`
	HRV              *HRVStats         `json:"hrv,omitempty"`
	Warnings         []string          `json:"warnings,omitempty"`
}

// SleepStats is last night's sleep that ended on Stats.Date.
type SleepStats struct {
	DurationSeconds int      `json:"durationSeconds"`
	Bedtime         string   `json:"bedtime,omitempty"`
	WakeTime        string   `json:"wakeTime,omitempty"`
	Score           *int     `json:"score,omitempty"`
	ScoreQualifier  string   `json:"scoreQualifier,omitempty"`
	DeepSeconds     int      `json:"deepSeconds"`
	LightSeconds    int      `json:"lightSeconds"`
	RemSeconds      int      `json:"remSeconds"`
	AwakeSeconds    int      `json:"awakeSeconds"`
	AwakeCount      int      `json:"awakeCount,omitempty"`
	NapSeconds      int      `json:"napSeconds,omitempty"`
	AvgSleepStress  *float64 `json:"avgSleepStress,omitempty"`
	AvgHeartRate    *float64 `json:"avgHeartRate,omitempty"`
}

// BodyBatteryStats uses 0-100 Body Battery values. Pointers distinguish
// "zero" from "Garmin did not report it".
type BodyBatteryStats struct {
	Latest  *int `json:"latest,omitempty"`
	Max     *int `json:"max,omitempty"`
	Min     *int `json:"min,omitempty"`
	Charged *int `json:"charged,omitempty"`
	Drained *int `json:"drained,omitempty"`
}

// StepsStats is the daily step count and goal.
type StepsStats struct {
	Value          int     `json:"value"`
	Goal           int     `json:"goal,omitempty"`
	DistanceMeters float64 `json:"distanceMeters,omitempty"`
}

// HeartRateStats is the resting heart rate for the day.
type HeartRateStats struct {
	Value       int  `json:"value"`
	SevenDayAvg *int `json:"sevenDayAvg,omitempty"`
	Min         *int `json:"min,omitempty"`
	Max         *int `json:"max,omitempty"`
}

// HRVStats is last night's overnight HRV summary.
type HRVStats struct {
	LastNightAvg int    `json:"lastNightAvg"`
	WeeklyAvg    *int   `json:"weeklyAvg,omitempty"`
	FiveMinHigh  *int   `json:"fiveMinHigh,omitempty"`
	Status       string `json:"status,omitempty"`
	BaselineLow  *int   `json:"baselineLow,omitempty"`
	BaselineHigh *int   `json:"baselineHigh,omitempty"`
}

// Stats fetches the dashboard metrics for the day containing "day".
// Independent endpoints are requested in parallel; a metric that Garmin
// cannot provide is omitted with a warning rather than failing the page.
func (c *Client) Stats(ctx context.Context, day time.Time) (Stats, error) {
	if !c.Configured() {
		return Stats{}, ErrNoAPIKey
	}

	date := day.Format(dateLayout)

	// Exchange once up front so parallel requests do not race on the token.
	if _, err := c.bearerToken(ctx, false); err != nil {
		return Stats{}, err
	}

	var (
		summary    *dailySummary
		summaryErr error
		sleep      *SleepStats
		sleepErr   error
		hrv        *HRVStats
		hrvErr     error
		heart      *HeartRateStats
		heartErr   error
		battery    *BodyBatteryStats
		batteryErr error
	)

	var wg sync.WaitGroup
	wg.Add(5)
	go func() { defer wg.Done(); summary, summaryErr = c.dailySummary(ctx, date) }()
	go func() { defer wg.Done(); sleep, sleepErr = c.sleep(ctx, date) }()
	go func() { defer wg.Done(); hrv, hrvErr = c.hrv(ctx, date) }()
	go func() { defer wg.Done(); heart, heartErr = c.dailyHeartRate(ctx, date) }()
	go func() { defer wg.Done(); battery, batteryErr = c.bodyBatteryReport(ctx, date) }()
	wg.Wait()

	stats := Stats{
		Date:      date,
		DateLabel: day.Format("Mon 2 Jan"),
		FetchedAt: time.Now().UTC(),
	}

	if summary != nil {
		if summary.Movement != nil && summary.Movement.Steps != nil {
			steps := summary.Movement.Steps
			if steps.Value != nil || steps.Goal != nil {
				stats.Steps = &StepsStats{
					Value:          valueOrZero(steps.Value),
					Goal:           valueOrZero(steps.Goal),
					DistanceMeters: floatOrZero(steps.DistanceInMeters),
				}
			}
		}
		if battery == nil && summary.BodyBattery != nil {
			battery = bodyBatteryFromSummary(summary.BodyBattery)
		}
	}

	if battery != nil {
		stats.BodyBattery = battery
	}

	if heart != nil {
		stats.RestingHeartRate = heart
	} else if summary != nil && summary.HeartRate != nil && summary.HeartRate.RestingValue != nil && *summary.HeartRate.RestingValue > 0 {
		stats.RestingHeartRate = &HeartRateStats{Value: *summary.HeartRate.RestingValue}
	}

	if sleep != nil {
		stats.Sleep = sleep
	}
	if hrv != nil {
		stats.HRV = hrv
	}

	var warnings []string
	addWarning := func(metric string, err error) {
		if err == nil || errors.Is(err, ErrNoData) {
			return
		}
		warnings = append(warnings, metric+": "+err.Error())
	}
	addWarning("Daily summary", summaryErr)
	if stats.Sleep == nil {
		addWarning("Sleep", sleepErr)
	}
	if stats.HRV == nil {
		addWarning("HRV", hrvErr)
	}
	if stats.RestingHeartRate == nil {
		addWarning("Resting heart rate", heartErr)
	}
	if stats.BodyBattery == nil {
		addWarning("Body Battery", batteryErr)
	}
	stats.Warnings = warnings

	if stats.Sleep == nil && stats.BodyBattery == nil && stats.Steps == nil &&
		stats.RestingHeartRate == nil && stats.HRV == nil {
		if len(warnings) == 0 {
			warnings = append(warnings, "Garmin returned no usable data for this date.")
			stats.Warnings = warnings
		}
		return stats, fmt.Errorf("no usable Garmin data for %s: %s", date, strings.Join(warnings, "; "))
	}

	return stats, nil
}

// RecentStats returns up to `days` days of metrics ending immediately before
// `end`, oldest first. It exists so callers can build personal baselines (for
// example a 7-day average) without storing health data themselves.
//
// This is deliberately lighter than calling Stats once per day: the daily
// summary and Body Battery endpoints accept a date range, so only sleep and HRV
// need one request per day. Days with no data are omitted. Per-metric failures
// are tolerated (the rest of the history is still returned), and the returned
// error describes the first non-empty failure so the caller can surface a
// warning without losing usable history.
func (c *Client) RecentStats(ctx context.Context, end time.Time, days int) ([]Stats, error) {
	if !c.Configured() {
		return nil, ErrNoAPIKey
	}
	if days <= 0 {
		return nil, nil
	}

	if _, err := c.bearerToken(ctx, false); err != nil {
		return nil, err
	}

	loc := end.Location()
	// Noon avoids any daylight-saving edge when stepping by calendar days.
	endDay := time.Date(end.Year(), end.Month(), end.Day(), 12, 0, 0, 0, loc)
	first := endDay.AddDate(0, 0, -days)
	last := endDay.AddDate(0, 0, -1)
	firstDate, lastDate := first.Format(dateLayout), last.Format(dateLayout)

	var (
		summaries  map[string]*dailySummary
		batteries  map[string]*BodyBatteryStats
		summaryErr error
		batteryErr error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		summaries, summaryErr = c.dailySummariesRange(ctx, firstDate, lastDate)
	}()
	go func() {
		defer wg.Done()
		batteries, batteryErr = c.bodyBatteryReportsRange(ctx, firstDate, lastDate)
	}()
	wg.Wait()

	dates := make([]string, days)
	for i := range dates {
		dates[i] = first.AddDate(0, 0, i).Format(dateLayout)
	}

	sleeps := make([]*SleepStats, days)
	hrvs := make([]*HRVStats, days)
	var (
		mu       sync.Mutex
		firstErr error
		dayWG    sync.WaitGroup
	)
	sem := make(chan struct{}, recentStatsConcurrency)
	for i, date := range dates {
		dayWG.Add(1)
		go func(i int, date string) {
			defer dayWG.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			sleep, sleepErr := c.sleep(ctx, date)
			hrv, hrvErr := c.hrv(ctx, date)

			mu.Lock()
			sleeps[i] = sleep
			hrvs[i] = hrv
			if firstErr == nil {
				switch {
				case sleepErr != nil && !errors.Is(sleepErr, ErrNoData):
					firstErr = sleepErr
				case hrvErr != nil && !errors.Is(hrvErr, ErrNoData):
					firstErr = hrvErr
				}
			}
			mu.Unlock()
		}(i, date)
	}
	dayWG.Wait()

	out := make([]Stats, 0, days)
	for i, date := range dates {
		stats := Stats{
			Date:  date,
			Sleep: sleeps[i],
			HRV:   hrvs[i],
		}
		if parsed, err := time.ParseInLocation(dateLayout, date, loc); err == nil {
			stats.DateLabel = parsed.Format("Mon 2 Jan")
		}

		if summary := summaries[date]; summary != nil {
			if summary.Movement != nil && summary.Movement.Steps != nil {
				steps := summary.Movement.Steps
				if steps.Value != nil || steps.Goal != nil {
					stats.Steps = &StepsStats{
						Value:          valueOrZero(steps.Value),
						Goal:           valueOrZero(steps.Goal),
						DistanceMeters: floatOrZero(steps.DistanceInMeters),
					}
				}
			}
			if summary.HeartRate != nil && summary.HeartRate.RestingValue != nil && *summary.HeartRate.RestingValue > 0 {
				stats.RestingHeartRate = &HeartRateStats{Value: *summary.HeartRate.RestingValue}
			}
			if battery := bodyBatteryFromSummary(summary.BodyBattery); battery != nil {
				stats.BodyBattery = battery
			}
		}
		if battery := batteries[date]; battery != nil {
			stats.BodyBattery = battery
		}

		if stats.Sleep == nil && stats.HRV == nil && stats.Steps == nil &&
			stats.RestingHeartRate == nil && stats.BodyBattery == nil {
			continue
		}
		out = append(out, stats)
	}

	var err error
	switch {
	case summaryErr != nil && !errors.Is(summaryErr, ErrNoData):
		err = summaryErr
	case batteryErr != nil && !errors.Is(batteryErr, ErrNoData):
		err = batteryErr
	case firstErr != nil:
		err = firstErr
	}
	return out, err
}

// ---- authentication -------------------------------------------------------

type cachedToken struct {
	Fingerprint string `json:"fingerprint"`
	AccessToken string `json:"access_token"`
	ExpiresAt   int64  `json:"expires_at"`
	ObtainedAt  int64  `json:"obtained_at"`
}

func (c *Client) fingerprint() string {
	sum := sha256.Sum256([]byte(c.cfg.BaseURL + "\x00" + c.cfg.APIKey))
	return hex.EncodeToString(sum[:])
}

func (c *Client) bearerToken(ctx context.Context, force bool) (string, error) {
	if !c.Configured() {
		return "", ErrNoAPIKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tokenLocked(ctx, force)
}

// refreshToken exchanges a new token after an authentication failure, but only
// if another request has not already replaced the rejected token. Stats issues
// five requests in parallel; without this check a revoked token could trigger
// five simultaneous exchanges.
func (c *Client) refreshToken(ctx context.Context, rejected string) (string, error) {
	if !c.Configured() {
		return "", ErrNoAPIKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != rejected && c.tokenFingerprint == c.fingerprint() {
		return c.token, nil
	}
	return c.tokenLocked(ctx, true)
}

// tokenLocked returns a usable token. The caller must hold c.mu.
func (c *Client) tokenLocked(ctx context.Context, force bool) (string, error) {
	fp := c.fingerprint()
	now := time.Now()

	if !force {
		if c.token == "" || c.tokenFingerprint != fp {
			if cached := c.readTokenCache(fp); cached != nil {
				c.token = cached.AccessToken
				c.tokenExpiry = time.Unix(cached.ExpiresAt, 0)
				c.tokenObtained = time.Unix(cached.ObtainedAt, 0)
				c.tokenFingerprint = fp
			}
		}
		if c.token != "" && c.tokenFingerprint == fp && tokenFresh(c.tokenExpiry, c.tokenObtained, now) {
			return c.token, nil
		}
	}

	tok, err := c.exchange(ctx)
	if err != nil {
		return "", err
	}
	c.token = tok.AccessToken
	c.tokenExpiry = time.Unix(tok.ExpiresAt, 0)
	c.tokenObtained = time.Unix(tok.ObtainedAt, 0)
	c.tokenFingerprint = fp
	c.writeTokenCache(tok, fp)
	return c.token, nil
}

// tokenFresh uses a token until one hour before it expires. If Garmin issued
// a token with less than two hours of life (e.g. the key is about to expire),
// it is used for the first half of its life instead of being replaced on every
// request.
func tokenFresh(expiry, obtained, now time.Time) bool {
	if expiry.IsZero() || !now.Before(expiry) {
		return false
	}
	window := tokenRefreshWindow
	if life := expiry.Sub(obtained); life < 2*window {
		window = life / 2
	}
	if window < time.Minute {
		window = time.Minute
	}
	return now.Before(expiry.Add(-window))
}

func (c *Client) exchange(ctx context.Context) (cachedToken, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.BaseURL+tokenPath, nil)
	if err != nil {
		return cachedToken{}, err
	}
	req.Header.Set("Authorization", "ApiKey "+c.cfg.APIKey)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("User-Agent", c.cfg.UserAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return cachedToken{}, fmt.Errorf("could not reach Garmin: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return cachedToken{}, fmt.Errorf("could not read Garmin's token response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return cachedToken{}, &APIError{
				StatusCode: resp.StatusCode,
				Message: "Garmin did not accept the Personal API key. It may have expired or been deleted. " +
					"Create a new key at " + PersonalAPIKeyURL + ".",
			}
		}
		return cachedToken{}, apiError(resp.StatusCode, body)
	}

	raw := strings.TrimSpace(string(body))
	access := raw
	if strings.HasPrefix(raw, "{") {
		var obj struct {
			AccessToken string `json:"access_token"`
		}
		if json.Unmarshal(body, &obj) == nil && obj.AccessToken != "" {
			access = obj.AccessToken
		}
	}
	access = strings.Trim(access, `"`)
	if access == "" {
		return cachedToken{}, errors.New("Garmin's token endpoint returned an empty token")
	}

	expiry, err := jwtExpiry(access)
	if err != nil {
		// The token is still usable; fall back to a conservative cache time.
		expiry = time.Now().Add(24 * time.Hour).Unix()
	}
	return cachedToken{
		AccessToken: access,
		ExpiresAt:   expiry,
		ObtainedAt:  time.Now().Unix(),
	}, nil
}

// jwtExpiry reads the exp claim without verifying the signature. Garmin
// verifies the token; this only decides when to ask for a new one.
func jwtExpiry(token string) (int64, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, errors.New("not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return 0, err
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return 0, err
	}
	if claims.Exp <= 0 {
		return 0, errors.New("JWT has no exp claim")
	}
	return claims.Exp, nil
}

func (c *Client) readTokenCache(fingerprint string) *cachedToken {
	if c.cfg.TokenFile == "" {
		return nil
	}
	body, err := os.ReadFile(c.cfg.TokenFile)
	if err != nil {
		return nil
	}
	var tok cachedToken
	if json.Unmarshal(body, &tok) != nil || tok.Fingerprint != fingerprint ||
		tok.AccessToken == "" || tok.ExpiresAt <= 0 {
		return nil
	}
	return &tok
}

func (c *Client) writeTokenCache(tok cachedToken, fingerprint string) {
	if c.cfg.TokenFile == "" {
		return
	}
	tok.Fingerprint = fingerprint
	body, err := json.Marshal(tok)
	if err != nil {
		return
	}

	dir := filepath.Dir(c.cfg.TokenFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("garmin: could not create token cache directory: %v", err)
		return
	}
	tmp, err := os.CreateTemp(dir, ".garmin-token-*.tmp")
	if err != nil {
		log.Printf("garmin: could not create token cache file: %v", err)
		return
	}
	name := tmp.Name()
	defer os.Remove(name)

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		log.Printf("garmin: could not secure token cache file: %v", err)
		return
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		log.Printf("garmin: could not write token cache: %v", err)
		return
	}
	if err := tmp.Close(); err != nil {
		log.Printf("garmin: could not close token cache: %v", err)
		return
	}
	if err := os.Rename(name, c.cfg.TokenFile); err != nil {
		log.Printf("garmin: could not save token cache: %v", err)
	}
}

// ---- HTTP -----------------------------------------------------------------

func (c *Client) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	token, err := c.bearerToken(ctx, false)
	if err != nil {
		return nil, err
	}

	body, status, err := c.doGet(ctx, path, query, token)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized {
		// The token may have been revoked or expired early. Exchange once and
		// retry the request. refreshToken is a no-op if a parallel request has
		// already obtained a new token.
		token, err = c.refreshToken(ctx, token)
		if err != nil {
			return nil, err
		}
		body, status, err = c.doGet(ctx, path, query, token)
		if err != nil {
			return nil, err
		}
	}

	switch {
	case status == http.StatusNoContent || status == http.StatusNotFound:
		return nil, ErrNoData
	case status < 200 || status >= 300:
		return nil, apiError(status, body)
	}
	return body, nil
}

func (c *Client) doGet(ctx context.Context, path string, query url.Values, token string) ([]byte, int, error) {
	endpoint := c.cfg.BaseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.cfg.UserAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("could not reach Garmin: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("could not read Garmin's response: %w", err)
	}
	return body, resp.StatusCode, nil
}

func apiError(status int, body []byte) error {
	var message string
	switch status {
	case http.StatusUnauthorized:
		message = "Garmin rejected the session token (401). The Personal API key may have expired or been revoked."
	case http.StatusForbidden:
		message = "Garmin refused access to this data for your account (403)."
	case http.StatusTooManyRequests:
		message = "Garmin is rate-limiting this app (429). Wait a minute and try again."
	default:
		if status >= 500 {
			message = fmt.Sprintf("Garmin had a server error (%d). Try again shortly.", status)
		} else {
			message = fmt.Sprintf("Garmin returned HTTP %d.", status)
		}
	}
	if detail := responseMessage(body); detail != "" {
		message += " " + detail
	}
	return &APIError{StatusCode: status, Message: message}
}

func responseMessage(body []byte) string {
	var obj struct {
		Message          string `json:"message"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	if json.Unmarshal(body, &obj) != nil {
		return ""
	}
	msg := obj.Message
	if msg == "" {
		msg = obj.Error
	}
	if msg == "" {
		msg = obj.ErrorDescription
	}
	msg = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, msg)
	msg = strings.TrimSpace(msg)
	if len(msg) > 180 {
		msg = msg[:180] + "…"
	}
	return msg
}

// ---- endpoint models ------------------------------------------------------

type dailySummaryResponse struct {
	Data []dailySummary `json:"data"`
}

type dailySummary struct {
	CalendarDate string         `json:"calendarDate"`
	Movement     *movement      `json:"movement"`
	HeartRate    *heartRateV2   `json:"heartRate"`
	BodyBattery  *bodyBatteryV2 `json:"bodyBattery"`
}

type movement struct {
	Steps *movementValue `json:"steps"`
}

type movementValue struct {
	Value            *int     `json:"value"`
	Goal             *int     `json:"goal"`
	DistanceInMeters *float64 `json:"distanceInMeters"`
}

type heartRateV2 struct {
	RestingValue *int `json:"restingValue"`
}

type bodyBatteryV2 struct {
	MinValue      *int `json:"minValue"`
	MaxValue      *int `json:"maxValue"`
	ChargedValue  *int `json:"chargedValue"`
	DrainedValue  *int `json:"drainedValue"`
	LatestValue   *int `json:"latestValue"`
	EndOfDayValue *int `json:"endOfDayValue"`
}

type sleepDTO struct {
	CalendarDate             string                    `json:"calendarDate"`
	SleepTimeSeconds         int                       `json:"sleepTimeSeconds"`
	NapTimeSeconds           int                       `json:"napTimeSeconds"`
	DeepSleepSeconds         int                       `json:"deepSleepSeconds"`
	LightSleepSeconds        int                       `json:"lightSleepSeconds"`
	RemSleepSeconds          int                       `json:"remSleepSeconds"`
	AwakeSleepSeconds        int                       `json:"awakeSleepSeconds"`
	AwakeCount               int                       `json:"awakeCount"`
	AvgSleepStress           *float64                  `json:"avgSleepStress"`
	AvgHeartRate             *float64                  `json:"avgHeartRate"`
	SleepStartTimestampLocal flexInt64                 `json:"sleepStartTimestampLocal"`
	SleepEndTimestampLocal   flexInt64                 `json:"sleepEndTimestampLocal"`
	SleepScores              map[string]sleepScoreItem `json:"sleepScores"`
}

type sleepScoreItem struct {
	Value        *int   `json:"value"`
	QualifierKey string `json:"qualifierKey"`
}

type hrvSummary struct {
	CalendarDate      string       `json:"calendarDate"`
	WeeklyAvg         *int         `json:"weeklyAvg"`
	LastNightAvg      *int         `json:"lastNightAvg"`
	LastNight5MinHigh *int         `json:"lastNight5MinHigh"`
	Baseline          *hrvBaseline `json:"baseline"`
	Status            string       `json:"status"`
}

type hrvBaseline struct {
	LowUpper      *int `json:"lowUpper"`
	BalancedLow   *int `json:"balancedLow"`
	BalancedUpper *int `json:"balancedUpper"`
}

type dailyHeartRateDTO struct {
	CalendarDate                     string `json:"calendarDate"`
	RestingHeartRate                 *int   `json:"restingHeartRate"`
	LastSevenDaysAvgRestingHeartRate *int   `json:"lastSevenDaysAvgRestingHeartRate"`
	MinHeartRate                     *int   `json:"minHeartRate"`
	MaxHeartRate                     *int   `json:"maxHeartRate"`
}

type bodyBatteryReportDTO struct {
	Date                        string              `json:"date"`
	Charged                     *int                `json:"charged"`
	Drained                     *int                `json:"drained"`
	BodyBatteryValuesArray      [][]json.RawMessage `json:"bodyBatteryValuesArray"`
	BodyBatteryValueDescriptors []struct {
		Index *int   `json:"bodyBatteryValueDescriptorIndex"`
		Key   string `json:"bodyBatteryValueDescriptorKey"`
	} `json:"bodyBatteryValueDescriptorDTOList"`
}

// flexInt64 accepts either a JSON number or a string, and understands both
// epoch milliseconds and the ISO-8601 timestamps the Personal API documents.
// Garmin's sleep "local" timestamps are wall-clock values; formatting them in
// UTC yields the user's local time without applying the server's zone twice.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(body []byte) error {
	value := strings.Trim(strings.TrimSpace(string(body)), `"`)
	if value == "" || value == "null" {
		return nil
	}
	if dot := strings.IndexByte(value, '.'); dot >= 0 && !strings.Contains(value, "-") {
		value = value[:dot]
	}
	if parsed, err := strconv.ParseInt(value, 10, 64); err == nil {
		*f = flexInt64(parsed)
		return nil
	}

	// The OpenAPI schema types sleep timestamps as date-time strings. They are
	// normally naive local times (no zone), matching the wall clock Garmin
	// displays in the app.
	for _, layout := range []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		time.RFC3339Nano,
	} {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			// If the timestamp carried an offset, fold it in so formatting the
			// result as UTC still shows the wall-clock time Garmin displays.
			_, offset := parsed.Zone()
			*f = flexInt64(parsed.UnixMilli() + int64(offset)*1000)
			return nil
		}
	}
	return nil
}

// ---- endpoint fetchers ----------------------------------------------------

func (c *Client) dailySummary(ctx context.Context, date string) (*dailySummary, error) {
	body, err := c.get(ctx, "/usersummary-service/v2/dailysummaries", url.Values{
		"startDate": {date},
		"endDate":   {date},
	})
	if err != nil {
		return nil, err
	}
	var resp dailySummaryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("Garmin returned an unreadable daily summary")
	}
	if len(resp.Data) == 0 {
		return nil, ErrNoData
	}
	pick := &resp.Data[0]
	for i := range resp.Data {
		if resp.Data[i].CalendarDate == date {
			pick = &resp.Data[i]
			break
		}
	}
	return pick, nil
}

// dailySummariesRange fetches several days in one request. The response uses
// the same shape as the single-day endpoint.
func (c *Client) dailySummariesRange(ctx context.Context, start, end string) (map[string]*dailySummary, error) {
	body, err := c.get(ctx, "/usersummary-service/v2/dailysummaries", url.Values{
		"startDate": {start},
		"endDate":   {end},
	})
	if err != nil {
		return nil, err
	}
	var resp dailySummaryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, errors.New("Garmin returned an unreadable daily summary")
	}
	if len(resp.Data) == 0 {
		return nil, ErrNoData
	}
	out := make(map[string]*dailySummary, len(resp.Data))
	for i := range resp.Data {
		if resp.Data[i].CalendarDate == "" {
			continue
		}
		out[resp.Data[i].CalendarDate] = &resp.Data[i]
	}
	return out, nil
}

func (c *Client) sleep(ctx context.Context, date string) (*SleepStats, error) {
	body, err := c.get(ctx, "/sleep-service/sleep/dailySleep", url.Values{"date": {date}})
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		DailySleepDTO *sleepDTO `json:"dailySleepDTO"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, errors.New("Garmin returned unreadable sleep data")
	}
	dto := wrapper.DailySleepDTO
	if dto == nil {
		var direct sleepDTO
		if json.Unmarshal(body, &direct) == nil {
			dto = &direct
		}
	}
	if dto == nil {
		return nil, ErrNoData
	}

	duration := dto.SleepTimeSeconds
	if duration == 0 {
		duration = dto.DeepSleepSeconds + dto.LightSleepSeconds + dto.RemSleepSeconds
	}
	if duration == 0 && dto.AwakeSleepSeconds == 0 {
		return nil, ErrNoData
	}

	out := &SleepStats{
		DurationSeconds: duration,
		DeepSeconds:     dto.DeepSleepSeconds,
		LightSeconds:    dto.LightSleepSeconds,
		RemSeconds:      dto.RemSleepSeconds,
		AwakeSeconds:    dto.AwakeSleepSeconds,
		AwakeCount:      dto.AwakeCount,
		NapSeconds:      dto.NapTimeSeconds,
		AvgSleepStress:  dto.AvgSleepStress,
		AvgHeartRate:    dto.AvgHeartRate,
	}
	out.Bedtime = formatClock(dto.SleepStartTimestampLocal)
	out.WakeTime = formatClock(dto.SleepEndTimestampLocal)

	if score, ok := dto.SleepScores["overall"]; ok && score.Value != nil {
		out.Score = score.Value
		out.ScoreQualifier = strings.ToUpper(score.QualifierKey)
	}
	return out, nil
}

func (c *Client) hrv(ctx context.Context, date string) (*HRVStats, error) {
	body, err := c.get(ctx, "/hrv-service/hrv/"+url.PathEscape(date), nil)
	if err != nil {
		return nil, err
	}

	var wrapper struct {
		HrvSummary *hrvSummary `json:"hrvSummary"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, errors.New("Garmin returned unreadable HRV data")
	}
	summary := wrapper.HrvSummary
	if summary == nil {
		var direct hrvSummary
		if json.Unmarshal(body, &direct) == nil {
			summary = &direct
		}
	}
	if summary == nil || summary.LastNightAvg == nil || *summary.LastNightAvg <= 0 {
		return nil, ErrNoData
	}

	out := &HRVStats{
		LastNightAvg: *summary.LastNightAvg,
		WeeklyAvg:    summary.WeeklyAvg,
		FiveMinHigh:  summary.LastNight5MinHigh,
		Status:       strings.ToUpper(summary.Status),
	}
	if summary.Baseline != nil {
		out.BaselineLow = summary.Baseline.BalancedLow
		out.BaselineHigh = summary.Baseline.BalancedUpper
	}
	return out, nil
}

func (c *Client) dailyHeartRate(ctx context.Context, date string) (*HeartRateStats, error) {
	body, err := c.get(ctx, "/wellness-service/wellness/dailyHeartRate", url.Values{"date": {date}})
	if err != nil {
		return nil, err
	}
	var dto dailyHeartRateDTO
	if err := json.Unmarshal(body, &dto); err != nil {
		return nil, errors.New("Garmin returned unreadable heart-rate data")
	}
	if dto.RestingHeartRate == nil || *dto.RestingHeartRate <= 0 {
		return nil, ErrNoData
	}
	out := &HeartRateStats{
		Value:       *dto.RestingHeartRate,
		SevenDayAvg: positive(dto.LastSevenDaysAvgRestingHeartRate),
		Min:         positive(dto.MinHeartRate),
		Max:         positive(dto.MaxHeartRate),
	}
	return out, nil
}

// bodyBatteryReportsRange fetches several daily reports in one request and
// keys them by date so RecentStats can assemble per-day Stats.
func (c *Client) bodyBatteryReportsRange(ctx context.Context, start, end string) (map[string]*BodyBatteryStats, error) {
	body, err := c.get(ctx, "/wellness-service/wellness/bodyBattery/reports/daily", url.Values{
		"startDate": {start},
		"endDate":   {end},
	})
	if err != nil {
		return nil, err
	}
	var reports []bodyBatteryReportDTO
	if err := json.Unmarshal(body, &reports); err != nil {
		return nil, errors.New("Garmin returned unreadable Body Battery data")
	}
	if len(reports) == 0 {
		return nil, ErrNoData
	}
	out := make(map[string]*BodyBatteryStats, len(reports))
	for i := range reports {
		if reports[i].Date == "" {
			continue
		}
		stats, err := bodyBatteryFromReport(&reports[i])
		if err != nil {
			continue
		}
		out[reports[i].Date] = stats
	}
	if len(out) == 0 {
		return nil, ErrNoData
	}
	return out, nil
}

func (c *Client) bodyBatteryReport(ctx context.Context, date string) (*BodyBatteryStats, error) {
	body, err := c.get(ctx, "/wellness-service/wellness/bodyBattery/reports/daily", url.Values{
		"startDate": {date},
		"endDate":   {date},
	})
	if err != nil {
		return nil, err
	}
	var reports []bodyBatteryReportDTO
	if err := json.Unmarshal(body, &reports); err != nil {
		return nil, errors.New("Garmin returned unreadable Body Battery data")
	}
	if len(reports) == 0 {
		return nil, ErrNoData
	}
	pick := &reports[0]
	for i := range reports {
		if reports[i].Date == date {
			pick = &reports[i]
			break
		}
	}
	return bodyBatteryFromReport(pick)
}

// bodyBatteryFromReport converts one daily report. Garmin encodes the samples
// as rows whose columns are described by bodyBatteryValueDescriptors, so the
// level column must be located before reading the values.
func bodyBatteryFromReport(pick *bodyBatteryReportDTO) (*BodyBatteryStats, error) {
	out := &BodyBatteryStats{
		Charged: pick.Charged,
		Drained: pick.Drained,
	}

	levelIndex := 1
	for _, descriptor := range pick.BodyBatteryValueDescriptors {
		if descriptor.Key == "bodyBatteryLevel" && descriptor.Index != nil {
			levelIndex = *descriptor.Index
			break
		}
	}

	var latest, minimum, maximum *int
	for _, row := range pick.BodyBatteryValuesArray {
		if levelIndex < 0 || levelIndex >= len(row) {
			continue
		}
		level, err := strconv.Atoi(strings.Trim(string(row[levelIndex]), `"`))
		if err != nil || level < 0 || level > 100 {
			continue
		}
		v := level
		latest = &v
		if minimum == nil || v < *minimum {
			minimum = &v
		}
		if maximum == nil || v > *maximum {
			maximum = &v
		}
	}
	out.Latest = latest
	out.Min = minimum
	out.Max = maximum

	if out.Latest == nil && out.Min == nil && out.Max == nil && out.Charged == nil && out.Drained == nil {
		return nil, ErrNoData
	}
	return out, nil
}

// bodyBatteryFromSummary converts the daily-summary form to the dashboard
// form. It returns nil when Garmin did not include any Body Battery values.
func bodyBatteryFromSummary(in *bodyBatteryV2) *BodyBatteryStats {
	if in == nil {
		return nil
	}
	out := &BodyBatteryStats{
		Latest:  in.LatestValue,
		Max:     in.MaxValue,
		Min:     in.MinValue,
		Charged: in.ChargedValue,
		Drained: in.DrainedValue,
	}
	if out.Latest == nil {
		out.Latest = in.EndOfDayValue
	}
	if out.Latest == nil && out.Max == nil && out.Min == nil && out.Charged == nil && out.Drained == nil {
		return nil
	}
	return out
}

// ---- small helpers --------------------------------------------------------

// formatClock formats Garmin's "local" epoch-millisecond timestamp. Garmin
// shifts the epoch so that formatting in UTC yields the user's local wall
// clock time; using time.Local here would apply the server's offset twice.
func formatClock(ms flexInt64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(int64(ms)).UTC().Format("15:04")
}

func valueOrZero(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func floatOrZero(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func positive(v *int) *int {
	if v == nil || *v <= 0 {
		return nil
	}
	return v
}
