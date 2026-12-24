package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

var errWeatherRateLimit = errors.New("provider rate limited")

const weatherTTL = 15 * time.Minute
const weatherStaleLimit = 6 * time.Hour
const weatherSource = "Open-Meteo"
const weatherURL = "https://open-meteo.com/"
const meteosourceSource = "Meteosource"
const meteosourceURL = "https://www.meteosource.com/"

type regionalSettings struct {
	Country  string `json:"country,omitempty"`
	Region   string `json:"region,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	Locale   string `json:"locale,omitempty"`
}

func (g regionalSettings) valid() bool {
	for _, v := range []string{g.Country, g.Region} {
		if v != "" && (!weatherNameOK(v, 100) || strings.TrimSpace(v) != v) {
			return false
		}
	}
	if g.Locale != "" && g.Locale != "ru-RU" && g.Locale != "en-US" {
		return false
	}
	if g.Timezone != "" {
		if len(g.Timezone) > 80 || g.Timezone == "Local" || strings.HasPrefix(g.Timezone, "/") || strings.Contains(g.Timezone, "..") {
			return false
		}
		if _, err := time.LoadLocation(g.Timezone); err != nil {
			return false
		}
	}
	return true
}

type weatherLocation struct {
	regionalSettings
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type placeResult struct {
	weatherLocation

	Admin1 string `json:"admin1"`
}
type weatherNow struct {
	Time     string   `json:"time"`
	Temp     *float64 `json:"temperature_c"`
	Feels    *float64 `json:"feels_like_c"`
	Humidity *float64 `json:"humidity_pct"`
	Wind     *float64 `json:"wind_kph"`
	Code     *int     `json:"weather_code"`
}
type weatherDay struct {
	Date string   `json:"date"`
	Min  *float64 `json:"min_c"`
	Max  *float64 `json:"max_c"`
	Code *int     `json:"weather_code"`
}
type weatherResult struct {
	Location  weatherLocation `json:"location"`
	Current   weatherNow      `json:"current"`
	Daily     []weatherDay    `json:"daily"`
	Timezone  string          `json:"timezone"`
	Freshness string          `json:"freshness"`
	Cached    bool            `json:"cached"`
	Source    string          `json:"source"`
	SourceURL string          `json:"source_url"`
	FetchedAt time.Time       `json:"fetched_at"`
}
type weatherService struct {
	path, forecastURL, searchURL string
	meteoURL, meteoKeyPath       string
	client                       *http.Client
	mu                           sync.Mutex
	generation                   uint64
	cached, preview              *weatherResult
	searchKey                    string
	searchResults                []placeResult
	searchAt                     time.Time
	// A single concurrent request per operation and a single cache entry each.
	forecastSlot, searchSlot chan struct{}
}

func newWeatherService(path string) *weatherService {
	v := &weatherService{path: path, forecastURL: "https://api.open-meteo.com/v1/forecast", searchURL: "https://geocoding-api.open-meteo.com/v1/search", meteoURL: "https://www.meteosource.com/api/v1/free/point", meteoKeyPath: filepath.Join(filepath.Dir(path), "secrets", "meteosource-api-key"), client: &http.Client{Timeout: 7 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, forecastSlot: make(chan struct{}, 1), searchSlot: make(chan struct{}, 1)}
	// Load only the single currently selected place, never search/preview history.
	if l, e := v.readLocation(); e == nil && l != nil {
		if b, e := readLocalState(path+".forecast", 8192, 0); e == nil {
			var r weatherResult
			if e == nil && json.Unmarshal(b, &r) == nil && r.Location == *l && ((r.Source == weatherSource && r.SourceURL == weatherURL) || (r.Source == meteosourceSource && r.SourceURL == meteosourceURL)) && r.Current.Temp != nil && len(r.Daily) <= 7 && weatherUsable(r.FetchedAt, weatherStaleLimit) {
				r.Cached = true
				v.cached = &r
			}
		}
	}
	return v
}
func weatherUsable(fetched time.Time, ttl time.Duration) bool {
	age := time.Since(fetched)
	return age >= 0 && age < ttl
}

// Cache writes are best effort: a full disk must not suppress a live forecast.
func (v *weatherService) persistForecast(out weatherResult) {
	b, err := json.Marshal(out)
	if err != nil || len(b) > 8192 {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(v.path), ".forecast-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil && closeErr == nil && os.Rename(f.Name(), v.path+".forecast") == nil {
		_ = syncRegistryDirectory(filepath.Dir(v.path))
	}
}
func weatherCoordOK(lat, lon float64) bool {
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}
func weatherRound(v float64) float64 { return math.Round(v*10) / 10 }
func weatherNameOK(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len([]rune(s)) <= max && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (v *weatherService) readLocation() (*weatherLocation, error) {
	b, e := readLocalState(v.path, 2048, 0)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var loc weatherLocation
	if json.Unmarshal(b, &loc) != nil || !loc.valid() || !weatherNameOK(loc.Name, 100) || !weatherCoordOK(loc.Latitude, loc.Longitude) {
		return nil, errors.New("invalid location state")
	}
	loc.Latitude = weatherRound(loc.Latitude)
	loc.Longitude = weatherRound(loc.Longitude)
	return &loc, nil
}
func (v *weatherService) saveLocation(loc *weatherLocation) error {
	// Re-saving identical fields must not discard the persisted forecast.
	if old, e := v.readLocation(); e == nil && old != nil && loc != nil && *old == *loc {
		return nil
	}
	if loc == nil {
		if e := os.Remove(v.path); e != nil && !os.IsNotExist(e) {
			return e
		}
	} else {
		f, e := os.CreateTemp(filepath.Dir(v.path), ".location-")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		defer f.Close()
		if e = json.NewEncoder(f).Encode(loc); e != nil {
			return e
		}
		if e = f.Sync(); e != nil {
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
		if e = os.Rename(f.Name(), v.path); e != nil {
			return e
		}
	}
	// An old cache is never used for a different location. Invalidate only
	// after the location transaction succeeds, not before a failed write.
	_ = os.Remove(v.path + ".forecast")
	v.generation++
	v.cached = nil
	v.preview = nil
	v.searchKey = ""
	v.searchResults = nil
	return syncRegistryDirectory(filepath.Dir(v.path))
}
func (v *weatherService) fetch(ctx context.Context, endpoint string, values url.Values, dst any) error {
	req, e := http.NewRequestWithContext(ctx, "GET", endpoint+"?"+values.Encode(), nil)
	if e != nil {
		return e
	}
	req.Header.Set("Accept", "application/json")
	resp, e := v.client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		return errWeatherRateLimit
	}
	if resp.StatusCode != 200 {
		return errors.New("provider unavailable")
	}
	b, e := readLimited(resp.Body, 65536)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}
func (v *weatherService) forecast(ctx context.Context, l weatherLocation) (weatherResult, error) {
	if key, e := readLocalState(v.meteoKeyPath, 4096, 0600); e == nil {
		if k := strings.TrimSpace(string(key)); k != "" && len(k) >= 8 && len(k) <= 200 && !strings.ContainsAny(k, " \t\r\n") {
			return v.forecastMeteosource(ctx, l, k)
		}
	}
	q := url.Values{"latitude": {strconv.FormatFloat(l.Latitude, 'f', 1, 64)}, "longitude": {strconv.FormatFloat(l.Longitude, 'f', 1, 64)}, "current": {"temperature_2m,apparent_temperature,relative_humidity_2m,weather_code,wind_speed_10m"}, "daily": {"temperature_2m_min,temperature_2m_max,weather_code"}, "timezone": {"auto"}, "forecast_days": {"7"}, "wind_speed_unit": {"kmh"}, "temperature_unit": {"celsius"}}
	if l.Timezone != "" {
		q.Set("timezone", l.Timezone)
	}
	var raw struct {
		Timezone string `json:"timezone"`
		Current  struct {
			Time     string   `json:"time"`
			Temp     *float64 `json:"temperature_2m"`
			Feels    *float64 `json:"apparent_temperature"`
			Humidity *float64 `json:"relative_humidity_2m"`
			Code     *int     `json:"weather_code"`
			Wind     *float64 `json:"wind_speed_10m"`
		}
		Daily struct {
			Time []string
			Min  []*float64 `json:"temperature_2m_min"`
			Max  []*float64 `json:"temperature_2m_max"`
			Code []*int     `json:"weather_code"`
		}
	}
	if e := v.fetch(ctx, v.forecastURL, q, &raw); e != nil {
		return weatherResult{}, e
	}
	n := len(raw.Daily.Time)
	if raw.Current.Time == "" || raw.Current.Temp == nil || n == 0 || n > 7 || len(raw.Daily.Min) != n || len(raw.Daily.Max) != n || len(raw.Daily.Code) != n {
		return weatherResult{}, errors.New("incomplete forecast")
	}
	out := weatherResult{Freshness: "fresh", Location: l, Current: weatherNow{raw.Current.Time, raw.Current.Temp, raw.Current.Feels, raw.Current.Humidity, raw.Current.Wind, raw.Current.Code}, Daily: make([]weatherDay, n), Timezone: raw.Timezone, Source: weatherSource, SourceURL: weatherURL, FetchedAt: time.Now().UTC()}
	for i, d := range raw.Daily.Time {
		out.Daily[i] = weatherDay{d, raw.Daily.Min[i], raw.Daily.Max[i], raw.Daily.Code[i]}
	}
	return out, nil
}

func meteoIntPtr(n int) *int { return &n }

// Meteosource ships localized text summaries; reuse the WMO codes the speech
// formatter already knows instead of depending on the provider icon set.
func meteosourceCode(summary string) *int {
	s := strings.ToLower(strings.TrimSpace(summary))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("гроз", "thunder"):
		if has("град", "hail") {
			return meteoIntPtr(96)
		}
		return meteoIntPtr(95)
	case has("град", "hail"):
		return meteoIntPtr(96)
	case has("снег", "snow"):
		if has("небольш", "слаб", "light") {
			return meteoIntPtr(71)
		}
		if has("сильн", "heavy") {
			return meteoIntPtr(75)
		}
		return meteoIntPtr(73)
	case has("ледян", "sleet", "freezing"):
		return meteoIntPtr(66)
	case has("лив", "shower"):
		if has("небольш", "слаб", "light") {
			return meteoIntPtr(80)
		}
		if has("сильн", "heavy") {
			return meteoIntPtr(82)
		}
		return meteoIntPtr(81)
	case has("морос", "drizzle"):
		return meteoIntPtr(53)
	case has("дожд", "rain"):
		if has("небольш", "слаб", "light") {
			return meteoIntPtr(61)
		}
		if has("сильн", "heavy") {
			return meteoIntPtr(65)
		}
		return meteoIntPtr(63)
	case has("туман", "fog", "mist"):
		return meteoIntPtr(45)
	case has("пасмур", "overcast"):
		return meteoIntPtr(3)
	case has("переменн", "partly"):
		return meteoIntPtr(2)
	case has("облач", "cloudy"):
		return meteoIntPtr(3)
	case has("преимуще", "mostly clear", "малооблач"):
		return meteoIntPtr(1)
	case has("ясн", "clear", "sunny"):
		return meteoIntPtr(0)
	}
	return nil
}

func (v *weatherService) forecastMeteosource(ctx context.Context, l weatherLocation, key string) (weatherResult, error) {
	q := url.Values{
		"lat":      {strconv.FormatFloat(l.Latitude, 'f', 2, 64)},
		"lon":      {strconv.FormatFloat(l.Longitude, 'f', 2, 64)},
		"sections": {"current,daily"},
		"language": {"ru"},
		"units":    {"metric"},
		"key":      {key},
	}
	var raw struct {
		Timezone string `json:"timezone"`
		Current  struct {
			Summary  string   `json:"summary"`
			Temp     *float64 `json:"temperature"`
			Feels    *float64 `json:"feels_like"`
			Humidity *float64 `json:"humidity"`
			Wind     *struct {
				Speed *float64 `json:"speed"`
			} `json:"wind"`
		} `json:"current"`
		Daily struct {
			Data []struct {
				Day     string `json:"day"`
				Weather string `json:"weather"`
				AllDay  struct {
					Weather string   `json:"weather"`
					Min     *float64 `json:"temperature_min"`
					Max     *float64 `json:"temperature_max"`
				} `json:"all_day"`
			} `json:"data"`
		} `json:"daily"`
	}
	if e := v.fetch(ctx, v.meteoURL, q, &raw); e != nil {
		return weatherResult{}, e
	}
	if raw.Current.Temp == nil {
		return weatherResult{}, errors.New("incomplete forecast")
	}
	zone := raw.Timezone
	if zone == "" {
		zone = l.Timezone
	}
	if zone == "" {
		zone = "UTC"
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		loc, zone = time.UTC, "UTC"
	}
	now := time.Now().In(loc)
	var wind *float64
	if raw.Current.Wind != nil && raw.Current.Wind.Speed != nil {
		kmh := math.Round(*raw.Current.Wind.Speed*36) / 10
		wind = &kmh
	}
	out := weatherResult{
		Freshness: "fresh",
		Location:  l,
		Current: weatherNow{
			Time:     now.Format("2006-01-02T15:04"),
			Temp:     raw.Current.Temp,
			Feels:    raw.Current.Feels,
			Humidity: raw.Current.Humidity,
			Wind:     wind,
			Code:     meteosourceCode(raw.Current.Summary),
		},
		Timezone:  zone,
		Source:    meteosourceSource,
		SourceURL: meteosourceURL,
		FetchedAt: time.Now().UTC(),
	}
	for _, d := range raw.Daily.Data {
		if len(out.Daily) == 7 || len(d.Day) != 10 {
			break
		}
		text := d.AllDay.Weather
		if text == "" {
			text = d.Weather
		}
		out.Daily = append(out.Daily, weatherDay{Date: d.Day, Min: d.AllDay.Min, Max: d.AllDay.Max, Code: meteosourceCode(text)})
	}
	if len(out.Daily) == 0 {
		return weatherResult{}, errors.New("incomplete forecast")
	}
	return out, nil
}

func (v *weatherService) register(s *core, m *http.ServeMux) {
	v.registerPreview(s, m)
	m.HandleFunc("GET /v1/weather/provider", s.protected(func(w http.ResponseWriter, r *http.Request) {
		_, e := readLocalState(v.meteoKeyPath, 4096, 0600)
		respond(w, 200, map[string]any{"source": weatherSource, "source_url": weatherURL, "meteosource_configured": e == nil, "meteosource_url": meteosourceURL})
	}))
	m.HandleFunc("PUT /v1/weather/meteosource/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			APIKey string `json:"api_key"`
		}
		if !decode(w, r, &body) {
			return
		}
		if e := writeGeminiKey(v.meteoKeyPath, body.APIKey); e != nil {
			fail(w, 400, "invalid_api_key", "Invalid Meteosource API key")
			return
		}
		v.mu.Lock()
		_ = os.Remove(v.path + ".forecast")
		v.cached = nil
		v.mu.Unlock()
		respond(w, 200, map[string]any{"configured": true, "source": meteosourceSource, "source_url": meteosourceURL})
	}))
	m.HandleFunc("DELETE /v1/weather/meteosource/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if e := os.Remove(v.meteoKeyPath); e != nil && !os.IsNotExist(e) {
			fail(w, 500, "key_storage", "Cannot delete Meteosource key")
			return
		}
		v.mu.Lock()
		_ = os.Remove(v.path + ".forecast")
		v.cached = nil
		v.mu.Unlock()
		respond(w, 200, map[string]any{"configured": false, "source": weatherSource, "source_url": weatherURL})
	}))
	m.HandleFunc("GET /v1/location", s.protected(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		loc, e := v.readLocation()
		v.mu.Unlock()
		if e != nil {
			fail(w, 500, "location_storage", "Cannot read location")
			return
		}
		respond(w, 200, map[string]any{"configured": loc != nil, "location": loc})
	}))
	m.HandleFunc("PUT /v1/location", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			regionalSettings
			Name string   `json:"name"`
			Lat  *float64 `json:"latitude"`
			Lon  *float64 `json:"longitude"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.valid() || in.Lat == nil || in.Lon == nil || !weatherCoordOK(*in.Lat, *in.Lon) || !weatherNameOK(in.Name, 100) {
			fail(w, 400, "invalid_location", "Check city, coordinates, region, country, locale and IANA timezone")
			return
		}
		loc := weatherLocation{in.regionalSettings, strings.TrimSpace(in.Name), weatherRound(*in.Lat), weatherRound(*in.Lon)}
		v.mu.Lock()
		e := v.saveLocation(&loc)
		v.mu.Unlock()
		if e != nil {
			fail(w, 500, "location_storage", "Cannot save location")
			return
		}
		respond(w, 200, map[string]any{"configured": true, "location": loc})
	}))
	m.HandleFunc("DELETE /v1/location", s.protected(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		e := v.saveLocation(nil)
		v.mu.Unlock()
		if e != nil {
			fail(w, 500, "location_storage", "Cannot delete location")
			return
		}
		w.WriteHeader(204)
	}))
	m.HandleFunc("GET /v1/location/search", s.protected(func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if !weatherNameOK(q, 100) || len([]rune(q)) < 2 {
			fail(w, 400, "invalid_search", "Enter 2–100 city characters")
			return
		}
		reply := func(places []placeResult) {
			respond(w, 200, map[string]any{"results": places, "source": "Open-Meteo / GeoNames", "source_url": weatherURL})
		}
		v.mu.Lock()
		if v.searchKey == q && time.Since(v.searchAt) < weatherTTL {
			p := v.searchResults
			v.mu.Unlock()
			reply(p)
			return
		}
		gen := v.generation
		v.mu.Unlock()
		select {
		case v.searchSlot <- struct{}{}:
			defer func() { <-v.searchSlot }()
		default:
			fail(w, 429, "search_busy", "City search already in progress")
			return
		}
		var data struct {
			Results []struct {
				Name, Country, Admin1, Timezone string
				Latitude, Longitude             *float64
			} `json:"results"`
		}
		if e := v.fetch(r.Context(), v.searchURL, url.Values{"name": {q}, "count": {"5"}, "language": {"ru"}, "format": {"json"}}, &data); e != nil {
			if errors.Is(e, errWeatherRateLimit) {
				fail(w, 429, "weather_rate_limited", "Weather provider rate limit reached")
				return
			}
			fail(w, 502, "geocoder_unavailable", "City search unavailable")
			return
		}
		out := make([]placeResult, 0, 5)
		for _, row := range data.Results {
			if row.Latitude == nil || row.Longitude == nil {
				continue
			}
			p := placeResult{weatherLocation{regionalSettings{Country: row.Country, Region: row.Admin1, Timezone: row.Timezone}, row.Name, *row.Latitude, *row.Longitude}, row.Admin1}
			if !p.valid() || !weatherNameOK(p.Name, 100) || !weatherCoordOK(p.Latitude, p.Longitude) {
				continue
			}
			p.Latitude = weatherRound(p.Latitude)
			p.Longitude = weatherRound(p.Longitude)
			out = append(out, p)
			if len(out) == 5 {
				break
			}
		}
		v.mu.Lock()
		if gen == v.generation {
			v.searchKey = q
			v.searchAt = time.Now()
			v.searchResults = out
		}
		v.mu.Unlock()
		reply(out)
	}))
	// Page hydration reads only local data. An explicit weather request may
	// contact Open-Meteo; this endpoint never does, even on an empty cache.
	m.HandleFunc("GET /v1/weather/cache", s.protected(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		defer v.mu.Unlock()
		l, err := v.readLocation()
		if err != nil {
			fail(w, 500, "location_storage", "Cannot read location")
			return
		}
		if l == nil || v.cached == nil || v.cached.Location != *l || !weatherUsable(v.cached.FetchedAt, weatherStaleLimit) {
			respond(w, 200, map[string]any{"available": false})
			return
		}
		o := *v.cached
		o.Cached = true
		if !weatherUsable(o.FetchedAt, weatherTTL) {
			o.Freshness = "stale"
		}
		respond(w, 200, map[string]any{"available": true, "forecast": o})
	}))
	m.HandleFunc("GET /v1/weather", s.protected(func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		l, e := v.readLocation()
		gen := v.generation
		if e == nil && l != nil && v.cached != nil && v.cached.Location == *l && weatherUsable(v.cached.FetchedAt, weatherTTL) {
			o := *v.cached
			v.mu.Unlock()
			o.Cached = true
			respond(w, 200, o)
			return
		}
		v.mu.Unlock()
		if e != nil {
			fail(w, 500, "location_storage", "Cannot read location")
			return
		}
		if l == nil {
			fail(w, 409, "location_required", "Select or save a location first")
			return
		}
		select {
		case v.forecastSlot <- struct{}{}:
			defer func() { <-v.forecastSlot }()
		default:
			fail(w, 429, "weather_busy", "Forecast already in progress")
			return
		}
		out, e := v.forecast(r.Context(), *l)
		if e != nil {
			v.mu.Lock()
			if v.generation != gen {
				v.mu.Unlock()
				fail(w, 409, "location_changed", "Location changed; request the forecast again")
				return
			}
			if c := v.cached; c != nil && c.Location == *l && weatherUsable(c.FetchedAt, weatherStaleLimit) && r.Context().Err() == nil {
				o := *c
				o.Cached, o.Freshness = true, "stale"
				v.mu.Unlock()
				respond(w, 200, o)
				return
			}
			v.mu.Unlock()
			if errors.Is(e, errWeatherRateLimit) {
				fail(w, 429, "weather_rate_limited", "Weather provider rate limit reached")
				return
			}
			fail(w, 502, "weather_unavailable", "Forecast unavailable")
			return
		}
		v.mu.Lock()
		if v.generation != gen {
			v.mu.Unlock()
			fail(w, 409, "location_changed", "Location changed; request the forecast again")
			return
		}
		v.persistForecast(out)
		v.cached = &out
		v.mu.Unlock()
		respond(w, 200, out)
	}))
}
func (s *core) registerWeather(m *http.ServeMux) {
	s.weatherCache = newWeatherService(filepath.Join(dataDir, "location.json"))
	s.weatherCache.register(s, m)
}
