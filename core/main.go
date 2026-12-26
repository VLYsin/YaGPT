package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const version = "0.23.0"

// dataDir holds private runtime state; override for standalone/release runs.
var dataDir = envOr("YAGPT_DATA_DIR", "/state")

// assetsDir locates Web UI/Swagger assets: explicit env, next to the binary, or the container path.
func assetsDir() string {
	if v := strings.TrimSpace(os.Getenv("YAGPT_ASSETS")); v != "" {
		return v
	}
	if exe, e := os.Executable(); e == nil {
		p := filepath.Join(filepath.Dir(exe), "assets")
		if st, e := os.Stat(p); e == nil && st.IsDir() {
			return p
		}
	}
	return "/app/assets"
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, map[string]apiError{"error": {code, message}})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "invalid_json", "Invalid or oversized JSON body")
		return false
	}
	return true
}

type core struct {
	persona              *personaStore
	calendar             *calendarStore
	providerSettingsPath string
	registry             *deviceRegistry
	noteStore            *noteStore
	reminders            *reminderStore
	events               eventStore
	weatherCache         *weatherService
	soundcloud           *soundCloudService
	youtube              *youtubeService
	jobQueue             *deviceJobQueue
	sessions             sessionStore
	device               *deviceGateway
	providers            map[string]compatibleProvider
	token                string
	busy                 chan struct{}
	alarms               *alarmStore
	assets               string
	voice                voiceEngine
	limiter              *authLimiter
	chat                 func(context.Context, string, string, string) (string, error)
}

// Keep a small pool of reusable TLS connections to the subscription provider.
var subscriptionTransport = func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConns = 2
	tr.MaxIdleConnsPerHost = 2
	tr.IdleConnTimeout = 30 * time.Second
	return tr
}()

func actualChat(ctx context.Context, provider, model, q string) (string, error) {
	switch provider {
	case "mock":
		return "Тестовый ответ YaGPT Core. Вы сказали: " + q, nil
	case "chatgpt":
		p, e := freshAccess(ctx, dataDir+"/oauth")
		if e != nil {
			return "", e
		}
		p.Model = model
		tr := subscriptionTransport
		return askChatTransport(ctx, tr, p, q)
	case "gemini":
		return geminiAsk(ctx, model, []message{{"user", q}})
	default:
		return "", errors.New("unknown provider")
	}
}

type question struct {
	Provider  string `json:"provider"`
	Model     string `json:"model,omitempty"`
	Text      string `json:"text"`
	SessionID string `json:"session_id,omitempty"`
}

func textOK(s string, max int) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= max
}
func truncateRunes(s string, max int) string {
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}
func providerOK(p string) bool { return p == "mock" || p == "chatgpt" || p == "gemini" }
func (s *core) protected(next http.HandlerFunc) http.HandlerFunc {
	return s.protectedBy(func() string { return s.token }, next)
}

func (s *core) protectedBy(expected func() string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := expected()
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			ip := clientIP(r)
			if s.limiter.blocked(ip) {
				fail(w, 429, "too_many_attempts", "Too many failed attempts; retry later")
				return
			}
			s.limiter.fail(ip)
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, 401, "unauthorized", "Bearer token required")
			return
		}
		next(w, r)
	}
}
func (s *core) work(w http.ResponseWriter, r *http.Request, fn func(context.Context)) {
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		fail(w, 429, "busy", "One voice or model request is already running")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	fn(ctx)
}
func connected() bool {
	r, e := readRecord(dataDir + "/oauth")
	return e == nil && r.AccessToken != "" && hasScope(r.Scope, "chatgpt.tokens.use.direct") && (r.Expires.After(time.Now()) || r.RefreshToken != "")
}
func (s *core) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"status": "ok", "version": version})
	})
	mux.Handle("GET /openapi.json", gzipStatic(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(s.assets, "openapi.json"))
	})))
	mux.Handle("GET /swagger/", gzipStatic(http.StripPrefix("/swagger/", http.FileServer(http.Dir(filepath.Join(s.assets, "swagger"))))))
	mux.Handle("GET /ui/", gzipStatic(http.StripPrefix("/ui/", http.FileServer(http.Dir(filepath.Join(s.assets, "ui"))))))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ui/", 302) })
	mux.HandleFunc("GET /v1/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"status": "ready", "version": version, "busy": len(s.busy) > 0, "voice": voiceModeName(s.voice), "max_concurrent": 1, "voice_available": s.voiceReady(r.Context()), "client_connected": s.device.online(), "tts": ttsStatus(r.Context())})
	}))
	mux.HandleFunc("GET /v1/devices", s.protected(func(w http.ResponseWriter, r *http.Request) { respond(w, 200, s.device.info(s.voice)) }))
	mux.HandleFunc("GET /v1/providers", s.protected(func(w http.ResponseWriter, r *http.Request) { respond(w, 200, s.listProviders()) }))
	mux.HandleFunc("GET /v1/models", s.protected(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("provider")
		if p == "mock" {
			respond(w, 200, []string{"mock"})
			return
		}
		if v, ok := s.providers[p]; ok {
			respond(w, 200, v.Models)
			return
		}
		if p == "gemini" {
			if !geminiReady() {
				fail(w, 409, "auth_required", "Save a Gemini API key first")
				return
			}
			s.work(w, r, func(ctx context.Context) {
				models, e := geminiModels(ctx)
				if e != nil {
					fail(w, 502, "provider_failed", "Gemini models unavailable")
					return
				}
				respond(w, 200, models)
			})
			return
		}
		if p != "chatgpt" {
			fail(w, 400, "invalid_provider", "Specify a configured provider")
			return
		}
		if !connected() {
			fail(w, 409, "auth_required", "Connect the separate YaGPT Core ChatGPT profile first")
			return
		}
		s.work(w, r, func(ctx context.Context) {
			profile, e := freshAccess(ctx, dataDir+"/oauth")
			if e != nil {
				fail(w, 409, "auth_required", "Sign in again or retry later")
				return
			}
			tr := subscriptionTransport
			models, e := fetchSubscriptionModels(ctx, tr, profile.AccessToken)
			if e != nil {
				status, code, message := providerPublic(e)
				fail(w, status, code, message)
				return
			}
			respond(w, 200, models)
		})
	}))
	mux.HandleFunc("GET /v1/time", s.protected(func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"utc": time.Now().UTC().Format(time.RFC3339Nano)})
	}))
	mux.HandleFunc("POST /v1/chat", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var q question
		if !decode(w, r, &q) {
			return
		}
		if !s.validProvider(q.Provider) || !textOK(q.Text, 2000) || len(q.Model) > 128 || (q.Provider == "mock" && q.Model != "" && q.Model != "mock") {
			fail(w, 400, "invalid_request", "Specify a configured provider and text up to 2000 characters")
			return
		}
		if q.SessionID != "" && (!mediaIDOK(q.SessionID) || q.Model == "") {
			fail(w, 400, "invalid_session", "Explicit session and model required")
			return
		}
		s.work(w, r, func(ctx context.Context) {
			if q.Provider == "chatgpt" && !connected() {
				fail(w, 409, "auth_required", "Connect the separate YaGPT Core ChatGPT profile first")
				return
			}
			started := time.Now()
			a, e := s.answerSession(ctx, "admin", q.SessionID, q.Provider, q.Model, q.Text)
			s.events.record("model", eventResult(ctx, e), time.Since(started), "", q.Provider, "")
			if e != nil {
				if isSessionError(e) {
					sessionFailure(w, e)
					return
				}
				status, code, message := providerPublic(e)
				fail(w, status, code, message)
				return
			}
			respond(w, 200, map[string]string{"provider": q.Provider, "text": a})
		})
	}))
	audio := func(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
		b, e := readSized(r.Body, r.ContentLength, maxAudio)
		if e != nil || validWav(b, true) != nil {
			fail(w, 400, "invalid_audio", "Expected PCM WAV, mono, 16-bit, 16 kHz, max 20 seconds")
			return nil, false
		}
		return b, true
	}
	mux.HandleFunc("POST /v1/stt", s.protected(func(w http.ResponseWriter, r *http.Request) {
		fail(w, 410, "voice_disabled", "Отдельная расшифровка речи отключена. Для голосового ответа используйте /v1/voice или /device/v1/turn.")
	}))
	mux.HandleFunc("POST /v1/tts", s.protected(s.ttsHandler))
	announce := func(w http.ResponseWriter, r *http.Request) { s.announceHandler(mux, w, r) }
	mux.HandleFunc("POST /v1/announce", s.protected(announce))
	mux.HandleFunc("POST /v1/ha/announce", s.protectedBy(s.haAnnouncementToken, announce))
	mux.HandleFunc("POST /v1/voice", s.protected(func(w http.ResponseWriter, r *http.Request) {
		s.work(w, r, func(ctx context.Context) {
			b, ok := audio(w, r)
			if !ok {
				return
			}
			execute, ok := voiceWAVExecute(w, r)
			if !ok {
				return
			}
			reply, e := s.exchangeVoiceEngine(ctx, b, mux, "", execute)
			if e != nil {
				voiceFailure(w, e)
				return
			}
			if len(reply) > maxReply || validWav(reply, false) != nil {
				fail(w, 502, "voice_failed", "Invalid voice reply")
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(reply)
		})
	}))
	s.registerAlarms(mux)
	s.registerStopwatch(mux, newStopwatchStore(filepath.Join(dataDir, "stopwatch.json")))
	s.registerHomeAssistant(mux)
	s.registerMusic(mux)
	s.registerSoundCloud(mux)
	s.registerYouTube(mux)
	s.registerLogging(mux)
	s.registerSpotify(mux)
	s.registerRealtimeVoice(mux)
	registerGeminiVoice(s, mux)
	registerVoiceQuota(s, mux)
	s.registerLighting(mux, &lightingStore{path: filepath.Join(dataDir, "lighting.json")})
	s.registerWeather(mux)
	s.registerCommands(mux)
	s.registerDeviceSettings(mux)
	s.registerComponents(mux)
	s.registerRadio(mux)
	n := s.noteStore
	if n == nil {
		n = newNoteStore(filepath.Join(dataDir, "notes.json"))
	}
	s.registerNotes(mux, n)
	reminders := s.reminders
	if reminders == nil {
		reminders = newReminderStore(filepath.Join(dataDir, "reminders.json"))
	}
	s.registerReminders(mux, reminders)
	s.registerEvents(mux, &s.events)
	s.registerStreamChat(mux)
	s.registerLocalMetrics(mux)
	mux.HandleFunc("GET /v1/persona", s.protected(s.personaHandler))
	mux.HandleFunc("PUT /v1/persona", s.protected(s.personaHandler))
	s.registerMedia(mux)
	s.registerMediaQueue(mux)
	s.registerCalendar(mux, s.calendar)
	s.registerNews(mux)
	ppath := s.providerSettingsPath
	if ppath == "" {
		ppath = filepath.Join(dataDir, "providers.json")
	}
	s.registerProviderAdmin(mux, ppath)
	q := s.jobQueue
	if q == nil {
		q = newDeviceJobQueue(filepath.Join(dataDir, "device-jobs.json"))
	}
	s.registerJobs(mux, q)
	if s.registry != nil {
		s.registry.registerAdmin(mux)
		s.registry.registerTargetJobs(mux)
	}
	s.registerSessions(mux)
	authMux := http.NewServeMux()
	registerAuthWeb(authMux, filepath.Join(dataDir, "oauth"))
	mux.Handle("/v1/auth/chatgpt/", s.protected(authMux.ServeHTTP))
	return withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isStaticPath(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		mux.ServeHTTP(w, r)
	}))
}
func run() error {
	raw, e := readLocalState(dataDir+"/api-token", 256, 0600)
	if e != nil {
		return e
	}
	token := strings.TrimSpace(string(raw))
	if len(token) != 64 {
		return errors.New("invalid API token")
	}
	alarms, e := loadAlarms(dataDir + "/alarms.json")
	if e != nil {
		return e
	}
	providers, e := loadProviders(dataDir + "/providers.json")
	if e != nil {
		return e
	}
	voice := newVoiceEngine()
	logInfof("voice mode: %s", voiceModeName(voice))
	s := &core{persona: newPersonaStore(filepath.Join(dataDir, "persona.json")), calendar: &calendarStore{path: filepath.Join(dataDir, "calendar.json")}, providerSettingsPath: filepath.Join(dataDir, "providers.json"), noteStore: newNoteStore(filepath.Join(dataDir, "notes.json")), reminders: newReminderStore(filepath.Join(dataDir, "reminders.json")), jobQueue: newDeviceJobQueue(filepath.Join(dataDir, "device-jobs.json")), providers: providers, token: token, busy: make(chan struct{}, 1), alarms: alarms, assets: assetsDir(), voice: voice, limiter: newAuthLimiter(20, time.Minute), chat: actualChat}
	s.device, e = loadDevice(filepath.Join(dataDir, "device.json"), s)
	if e != nil {
		return e
	}
	s.registry, e = openDeviceRegistry(filepath.Join(dataDir, "device-registry.json"), s)
	if e != nil {
		return e
	}
	adminHandler := s.handler()
	srv := &http.Server{Addr: envOr("YAGPT_ADMIN_ADDR", ":8080"), Handler: adminHandler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go s.reminders.run(ctx, s.jobQueue)
	deviceSrv, deviceLn, e := s.deviceListener(ctx, adminHandler)
	if e != nil {
		return e
	}
	if deviceSrv != nil {
		go func() {
			if err := deviceSrv.Serve(deviceLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logErrorf("device TLS listener stopped")
				stop()
			}
		}()
		logInfof("device TLS listener ready")
	}
	// Propagate shutdown into active ASR/TTS subprocesses and outbound HTTP.
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if deviceSrv != nil {
			if err := deviceSrv.Shutdown(c); err != nil {
				_ = deviceSrv.Close()
			}
		}
		if err := srv.Shutdown(c); err != nil {
			_ = srv.Close()
		}
	}()
	logInfof("YaGPT Core %s listening (log level %s)", version, logLevelName(logLevel(currentLogLevel.Load())))
	e = srv.ListenAndServe()
	if errors.Is(e, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	return e
}
func main() {
	initLogLevel()
	var e error
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "healthcheck":
			c := http.Client{Timeout: 2 * time.Second}
			r, err := c.Get("http://127.0.0.1:8080/healthz")
			e = err
			if err == nil {
				r.Body.Close()
				if r.StatusCode != 200 {
					e = errors.New("not healthy")
				}
			}
		case "auth":
			if len(os.Args) != 3 {
				e = errors.New("auth login|status|logout")
				break
			}
			switch os.Args[2] {
			case "login":
				e = signIn(dataDir + "/oauth")
			case "logout":
				e = signOut(dataDir + "/oauth")
			case "status":
				fmt.Println("Connected:", connected())
			default:
				e = errors.New("unknown action")
			}
		default:
			e = errors.New("unknown command")
		}
	} else {
		e = run()
	}
	if e != nil {
		log.Fatal(e)
	}
}
