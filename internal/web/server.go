package web

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/rafaeltamara/garmin-coach/internal/garmin"
	"github.com/rafaeltamara/garmin-coach/internal/recommend"
)

// statsHistoryDays is the personal-baseline window used by the recommendation.
// Garmin's HRV status uses a 7-day average, and its resting-HR guidance points
// at the 7-day average too, so the dashboard reads the previous week.
const statsHistoryDays = 7

// activityHistoryDays is the workout-comparison window. Four weeks usually
// contains a few sessions of the same activity type without turning the
// dashboard into a long-term training log; when it does not, the recommendation
// says there is no baseline for that type yet.
const activityHistoryDays = 28

//go:embed dashboard.html
var dashboardHTML []byte

//go:embed manifest.webmanifest
var manifestJSON []byte

//go:embed robots.txt
var robotsTXT []byte

// Server serves the dashboard shell, the JSON data endpoint, and the small
// set of static assets needed for add-to-homescreen.
type Server struct {
	client *garmin.Client
	loc    *time.Location
	now    func() time.Time
	icons  *iconSet
	mux    *http.ServeMux
}

// New wires the HTTP routes. A nil location falls back to time.Local.
func New(client *garmin.Client, loc *time.Location) *Server {
	if loc == nil {
		loc = time.Local
	}
	s := &Server{
		client: client,
		loc:    loc,
		now:    time.Now,
		icons:  newIconSet(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.index)
	mux.HandleFunc("GET /api/stats", s.stats)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	mux.HandleFunc("GET /robots.txt", s.robots)
	mux.HandleFunc("GET /favicon.png", s.icon(s.icons.favicon))
	mux.HandleFunc("GET /apple-touch-icon.png", s.icon(s.icons.apple))
	mux.HandleFunc("GET /icon-192.png", s.icon(s.icons.small))
	mux.HandleFunc("GET /icon-512.png", s.icon(s.icons.large))
	s.mux = mux
	return s
}

// Handler returns the server with security headers applied.
func (s *Server) Handler() http.Handler {
	return withSecurityHeaders(s.mux)
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(dashboardHTML)
}

type statsResponse struct {
	OK             bool                      `json:"ok"`
	Stats          *garmin.Stats             `json:"stats,omitempty"`
	Recommendation *recommend.Recommendation `json:"recommendation,omitempty"`
	Error          string                    `json:"error,omitempty"`
	Hint           string                    `json:"hint,omitempty"`
	Detail         string                    `json:"detail,omitempty"`
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	// Garmin's data calls are parallel, so one round-trip is the normal cost.
	// Leave headroom for the token exchange and slow mobile networks.
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()

	day := s.now().In(s.loc)
	stats, err := s.client.Stats(ctx, day)
	if err != nil {
		status, payload := errorResponse(err)
		writeJSON(w, status, payload)
		return
	}

	// History and recent activities are bonuses, not requirements: if Garmin
	// cannot return them, the recommendation falls back to what it has and the
	// rest of the page still renders.
	var (
		history     []garmin.Stats
		historyErr  error
		activities  []garmin.Activity
		activityErr error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		history, historyErr = s.client.RecentStats(ctx, day, statsHistoryDays)
	}()
	go func() {
		defer wg.Done()
		activityStart := day.AddDate(0, 0, -(activityHistoryDays - 1))
		activities, activityErr = s.client.RecentActivities(ctx, activityStart, day)
	}()
	wg.Wait()

	if historyErr != nil && !errors.Is(historyErr, garmin.ErrNoData) {
		stats.Warnings = append(stats.Warnings, "History: "+historyErr.Error())
	}
	if activityErr != nil && !errors.Is(activityErr, garmin.ErrNoData) {
		stats.Warnings = append(stats.Warnings, "Activities: "+activityErr.Error())
	}
	rec := recommend.Recommend(stats, history, activities)

	writeJSON(w, http.StatusOK, statsResponse{
		OK:             true,
		Stats:          &stats,
		Recommendation: &rec,
	})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		OK               bool `json:"ok"`
		GarminConfigured bool `json:"garminConfigured"`
	}{
		OK:               true,
		GarminConfigured: s.client.Configured(),
	})
}

func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(manifestJSON)
}

func (s *Server) robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(robotsTXT)
}

func (s *Server) icon(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(body)
	}
}

func errorResponse(err error) (int, statsResponse) {
	if errors.Is(err, garmin.ErrNoAPIKey) {
		return http.StatusServiceUnavailable, statsResponse{
			OK:    false,
			Error: "Garmin isn't connected yet.",
			Hint: "Create a Personal API key in Garmin Connect, then set GARMIN_PERSONAL_API_KEY " +
				"and restart the server. See the README for the exact steps.",
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return http.StatusGatewayTimeout, statsResponse{
			OK:    false,
			Error: "Garmin took too long to respond.",
			Hint:  "Try again in a moment.",
		}
	}

	var apiErr *garmin.APIError
	if errors.As(err, &apiErr) {
		hint := "This is usually temporary. Try again in a moment."
		switch apiErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			hint = "The Personal API key may have expired or been deleted. Create a new key and restart with the new GARMIN_PERSONAL_API_KEY."
		case http.StatusTooManyRequests:
			hint = "Wait a minute, then press sync again."
		}
		return http.StatusBadGateway, statsResponse{
			OK:     false,
			Error:  "Garmin could not return your data.",
			Hint:   hint,
			Detail: apiErr.Message,
		}
	}

	return http.StatusBadGateway, statsResponse{
		OK:     false,
		Error:  "Could not fetch your Garmin data.",
		Hint:   "Check your connection and the server logs, then try again.",
		Detail: err.Error(),
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=()")
		h.Set("Content-Security-Policy",
			"default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; "+
				"img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self' 'unsafe-inline'; connect-src 'self'; manifest-src 'self'")
		next.ServeHTTP(w, r)
	})
}
