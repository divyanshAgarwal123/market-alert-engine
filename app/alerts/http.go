package alerts

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var assets embed.FS

var userPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,127}$`)

type API struct {
	Engine    *Engine
	Daily     DailySource
	FeedStats func() any
}

func (api API) Routes() http.Handler {
	mux := http.NewServeMux()
	example := exampleInspection()
	mux.HandleFunc("GET /demo/inspection", func(w http.ResponseWriter, r *http.Request) { writeInspection(w, r, example) })
	mux.HandleFunc("POST /users/{user}/inspection", withUser(api.beginCapture))
	mux.HandleFunc("GET /users/{user}/inspection", withUser(api.readCapture))
	mux.HandleFunc("DELETE /users/{user}/inspection", withUser(func(w http.ResponseWriter, _ *http.Request, user string) {
		api.Engine.mu.Lock()
		api.Engine.inspect.remove(user)
		api.Engine.mu.Unlock()
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		ticks, alerts := api.Engine.Metrics()
		out := map[string]any{"ticks_processed": ticks, "alerts_committed": alerts}
		if api.FeedStats != nil {
			out["feed"] = api.FeedStats()
		}
		jsonResponse(w, 200, out)
	})
	mux.HandleFunc("POST /users/{user}/rules", withUser(api.create))
	mux.HandleFunc("GET /users/{user}/rules", withUser(func(w http.ResponseWriter, _ *http.Request, user string) {
		jsonResponse(w, 200, map[string][]Rule{"rules": api.Engine.Rules(user)})
	}))
	mux.HandleFunc("DELETE /users/{user}/rules/{rule}", withUser(api.remove))
	mux.HandleFunc("GET /users/{user}/quotes", withUser(func(w http.ResponseWriter, _ *http.Request, user string) {
		jsonResponse(w, 200, map[string][]Quote{"quotes": api.Engine.Quotes(user)})
	}))
	mux.HandleFunc("GET /users/{user}/alerts", withUser(api.history))
	mux.HandleFunc("GET /users/{user}/rules/{rule}/backtest", withUser(api.backtest))
	mux.HandleFunc("POST /eval/ticks", api.replay)
	mux.HandleFunc("GET /demo/crossing", sampleCrossing)
	serveAsset := func(route, file, contentType string) {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, _ *http.Request) {
			content, err := assets.ReadFile("web/" + file)
			if err != nil {
				http.NotFound(w, nil)
				return
			}
			w.Header().Set("Content-Type", contentType)
			_, _ = w.Write(content)
		})
	}
	serveAsset("/{$}", "index.html", "text/html; charset=utf-8")
	serveAsset("/dm-sans.woff2", "dm-sans.woff2", "font/woff2")
	serveAsset("/FONT-LICENSE.txt", "FONT-LICENSE.txt", "text/plain; charset=utf-8")
	serveAsset("/inspector.js", "inspector.js", "text/javascript; charset=utf-8")
	serveAsset("/inspector.css", "inspector.css", "text/css; charset=utf-8")
	serveAsset("/market.js", "market.js", "text/javascript; charset=utf-8")
	serveAsset("/builder.js", "builder.js", "text/javascript; charset=utf-8")
	serveAsset("/crossing.js", "crossing.js", "text/javascript; charset=utf-8")
	serveAsset("/app.js", "app.js", "text/javascript; charset=utf-8")
	serveAsset("/styles.css", "styles.css", "text/css; charset=utf-8")
	serveAsset("/openapi.json", "openapi.json", "application/json")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}

func withUser(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := r.PathValue("user")
		if !userPattern.MatchString(user) {
			apiError(w, 400, "user_id must contain 1–128 letters, digits or identifier characters")
			return
		}
		next(w, r, user)
	}
}

func jsonResponse(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func apiError(w http.ResponseWriter, status int, message string) {
	jsonResponse(w, status, map[string]string{"error": message})
}

func decode(w http.ResponseWriter, r *http.Request, target any, bytes int64) error {
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, bytes))
	body.DisallowUnknownFields()
	if err := body.Decode(target); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := body.Decode(&extra); err != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func (api API) create(w http.ResponseWriter, r *http.Request, user string) {
	var rule Rule
	if err := decode(w, r, &rule, 2<<20); err != nil {
		apiError(w, 400, "invalid rule JSON: "+err.Error())
		return
	}
	if err := rule.Validate(); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	id, err := api.Engine.Create(user, rule)
	if err != nil {
		if errors.Is(err, ErrCapacity) {
			apiError(w, 503, err.Error())
			return
		}
		apiError(w, 500, "could not save the rule")
		return
	}
	jsonResponse(w, 201, map[string]string{"rule_id": id})
}

func (api API) remove(w http.ResponseWriter, r *http.Request, user string) {
	err := api.Engine.Delete(user, r.PathValue("rule"))
	switch {
	case errors.Is(err, ErrMissing):
		apiError(w, 404, err.Error())
	case err != nil:
		apiError(w, 500, "could not delete the rule")
	default:
		w.WriteHeader(204)
	}
}

func (api API) history(w http.ResponseWriter, r *http.Request, user string) {
	var since time.Time
	if value := r.URL.Query().Get("since"); value != "" {
		var err error
		since, err = time.Parse(time.RFC3339Nano, value)
		if err != nil || (!since.IsZero() && (since.Year() < 1678 || since.Year() >= 2262)) {
			apiError(w, 400, "since must be an RFC 3339 timestamp in the supported date range")
			return
		}
	}
	out, err := api.Engine.Alerts(user, since)
	if err != nil {
		apiError(w, 500, "could not retrieve alerts")
		return
	}
	jsonResponse(w, 200, map[string][]Alert{"alerts": out})
}

func (api API) backtest(w http.ResponseWriter, r *http.Request, user string) {
	rule, exists := api.Engine.Rule(user, r.PathValue("rule"))
	if !exists {
		apiError(w, 404, "rule not found")
		return
	}
	days := 30
	if value := r.URL.Query().Get("days"); value != "" {
		var err error
		days, err = strconv.Atoi(value)
		if err != nil {
			apiError(w, 400, "days must be an integer between 1 and 365")
			return
		}
	}
	out, err := Backtest(r.Context(), api.Daily, rule, days)
	var invalid BacktestRequestError
	switch {
	case errors.As(err, &invalid):
		apiError(w, 400, invalid.Error())
	case err != nil:
		apiError(w, 502, err.Error())
	default:
		jsonResponse(w, 200, map[string][]HistoricalAlert{"alerts": out})
	}
}

func (api API) replay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ticks *[]Tick `json:"ticks"`
	}
	if err := decode(w, r, &body, 16<<20); err != nil {
		apiError(w, 400, "invalid ticks JSON: "+err.Error())
		return
	}
	if body.Ticks == nil {
		apiError(w, 400, "ticks must be an array")
		return
	}
	accepted, err := api.Engine.Apply(r.Context(), *body.Ticks, true)
	switch {
	case errors.Is(err, ErrCapacity):
		apiError(w, 503, err.Error())
	case err != nil && strings.HasPrefix(err.Error(), "commit tick batch:"):
		apiError(w, 500, "could not commit the tick batch")
	case err != nil:
		apiError(w, 400, err.Error())
	default:
		jsonResponse(w, 200, map[string]int{"accepted": accepted})
	}
}
