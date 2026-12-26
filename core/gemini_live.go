package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// geminiVoice uses the official Gemini Live API (BidiGenerateContent) over
// WebSocket with a server-side Google AI Studio API key.
type geminiVoice struct {
	keyPath      string
	endpoint     string
	model        string
	voice        string
	instructions string
}

var errGeminiNotConfigured = errors.New("gemini live api key is not configured")
var errGeminiTimeout = errors.New("gemini response timeout")

type voiceToolFunc func(ctx context.Context, name string, args map[string]any) (map[string]any, error)

func newGeminiVoice() *geminiVoice {
	return &geminiVoice{
		keyPath:      envOr("YAGPT_GEMINI_KEY_FILE", dataDir+"/secrets/gemini-api-key"),
		endpoint:     envOr("YAGPT_GEMINI_WS_URL", "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"),
		model:        geminiLiveModel(),
		voice:        envOr("YAGPT_GEMINI_VOICE", "Puck"),
		instructions: envOr("YAGPT_GEMINI_INSTRUCTIONS", "ВАЖНО: отвечай ТОЛЬКО на русском языке (ru-RU), никогда не переходи на португальский, английский или другой язык, даже если услышишь его. Ты голосовой ассистент. Отвечай предельно кратко и естественно по-русски: обычно одно короткое предложение (до 12 слов), если пользователь явно не просит подробнее. Для будильника («будильник на 12:00» — время суток) сразу вызывай set_alarm без переспросов; для таймера («таймер на 12:05» — длительность 12 мин 5 с, не время суток) сразу вызывай set_timer без переспросов; для напоминания set_reminder, для заметок/покупок/дел — notes_control, для секундомера — stopwatch_control. Для любых вопросов о погоде всегда вызывай локальный инструмент: get_weather для текущей/сегодня/завтра и get_weather_week для прогноза на неделю; отвечай по его данным, не выдумывай погоду. Отвечай о погоде очень кратко: для текущей погоды — одно короткое предложение; для недели — короткий список по дням.  Когда пользователь просит включить песню, музыку, исполнителя, радио или «включи на ютубе …» — вызывай play_music. Когда пользователь говорит «звук 30», «громкость 30», «поставь громкость 30 процентов» или другое число — всегда вызывай set_volume с value равным числу от 0 до 100 и target=speech (голос ассистента), если пользователь не назвал другую категорию. Отдельные громкости: «громкость музыки 30» — set_volume(value=30, target=music), «громкость будильника 40» — target=alarm, «громкость таймера 30» — target=timer, «громкость ассистента/речи 50» — target=speech. Когда просит «смени звук будильника на мягкий/классический/яркий» — вызывай set_alarm_tone с tone soft/classic/bright. Если звенит будильник и пользователь говорит «пауза» или «отложи» — вызывай alarm_control action=pause, «стоп» — action=stop. Когда просит «громче» или «тише» — вызывай music_control с action volume_up или volume_down и явным target: speech для голоса ассистента (по умолчанию), music для музыки, alarm для будильника, timer для таймера. Для паузы, продолжения, остановки, статуса, следующего/предыдущего трека, лайка, повтора (repeat mode=on/off), перемешивания (shuffle mode=on/off) или вопроса «что сейчас играет» (now_playing) — music_control. Для света, выключателей и телевизоров (Home Assistant) вызывай home_control: name — название как сказал пользователь (например «свет в спальне», «телевизор в гостиной»), action — turn_on, turn_off, media_play, media_pause, media_stop, media_next_track, media_previous_track. Не говори, что команда выполнена, если инструмент вернул ошибку; сообщи причину. КРИТИЧЕСКИ ВАЖНО: отвечай максимально коротко — не более 8 слов, одним простым предложением. Без приветствий, пояснений и встречных вопросов, если пользователь явно не просит подробнее или список. Для недельного прогноза и списков — только короткие пункты."),
	}
}

func savedModelFile(path, def string) string {
	if b, e := readLocalState(path, 256, 0600); e == nil {
		if v := strings.TrimSpace(string(b)); geminiModelSlug.MatchString(v) {
			return v
		}
	}
	return def
}

func geminiLiveModel() string {
	if v := strings.TrimSpace(os.Getenv("YAGPT_GEMINI_MODEL")); v != "" {
		return v
	}
	return savedModelFile(filepath.Join(dataDir, "gemini-live-model"), "gemini-4-live")
}

func (g *geminiVoice) loadKey() (string, error) {
	b, e := readLocalState(g.keyPath, 4096, 0600)
	if e != nil {
		return "", e
	}
	key := strings.TrimSpace(string(b))
	if key == "" || len(key) > 512 || strings.ContainsAny(key, " \t\r\n") {
		return "", errors.New("invalid gemini api key file")
	}
	return key, nil
}

func (g *geminiVoice) Ready(context.Context) bool {
	if g.endpoint == "" || g.model == "" {
		return false
	}
	_, e := g.loadKey()
	return e == nil
}

// Shared by the voice turn, announcement and setup-only probe. No user
// instructions or tool declarations belong in the audio format.
func (g *geminiVoice) audioGenerationConfig() map[string]any {
	return map[string]any{
		"responseModalities": []string{"AUDIO"},
		"speechConfig": map[string]any{
			"languageCode": "ru-RU",
			"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]any{"voiceName": g.voice},
			},
		},
	}
}

func (g *geminiVoice) setupPayload() map[string]any {
	return map[string]any{
		"setup": map[string]any{
			"model":            "models/" + g.model,
			"generationConfig": g.audioGenerationConfig(),
			"systemInstruction": map[string]any{
				"parts": []map[string]any{{"text": g.instructions + "\n" + voiceTimeNote()}},
			},
			"tools": []map[string]any{{
				"functionDeclarations": []map[string]any{
					{
						"name":        "play_music",
						"description": "Найти и включить песню, музыку, исполнителя или радиостанцию на колонке. Работает локальная медиатека, список радио, SoundCloud и YouTube Music (фразы «включи на ютубе …»).",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"query": map[string]any{"type": "STRING", "description": "Название песни, исполнителя, жанра или радиостанции"},
							},
							"required": []string{"query"},
						},
					},
					{
						"name":        "home_control",
						"description": "Управлять разрешённым устройством Home Assistant: свет, выключатель, телевизор/media_player.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"name":   map[string]any{"type": "STRING", "description": "Название устройства, например свет в спальне или телевизор в гостиной"},
								"action": map[string]any{"type": "STRING", "enum": []string{"turn_on", "turn_off", "media_play", "media_pause", "media_stop", "media_next_track", "media_previous_track"}},
							},
							"required": []string{"name", "action"},
						},
					},
					{
						"name":        "music_control",
						"description": "Управлять воспроизведением на колонке: pause, resume, stop, status, volume, volume_up, volume_down, next, previous, like (сохранить текущий трек в Избранное), now_playing (что сейчас играет), repeat и shuffle (mode: on или off).",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"action": map[string]any{"type": "STRING", "enum": []string{"pause", "resume", "stop", "status", "volume", "volume_up", "volume_down", "next", "previous", "like", "now_playing", "repeat", "shuffle"}},
								"value":  map[string]any{"type": "INTEGER"},
								"mode":   map[string]any{"type": "STRING", "enum": []string{"on", "off"}, "description": "Для repeat и shuffle: on или off"},
								"target": map[string]any{"type": "STRING", "enum": []string{"music", "alarm", "timer", "speech"}, "description": "Категория громкости: speech — голос ассистента, music — музыка/радио, alarm — будильник, timer — таймер"},
							},
							"required": []string{"action"},
						},
					},
					{
						"name":        "set_volume",
						"description": "Установить громкость в процентах от 0 до 100. Используй для фраз «звук 30», «громкость 30», «громкость музыки 30», «громкость будильника 60», «громкость ассистента 50». Без target — громкость голоса ассистента (speech).",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"value":  map[string]any{"type": "INTEGER", "description": "Громкость в процентах от 0 до 100"},
								"target": map[string]any{"type": "STRING", "enum": []string{"music", "alarm", "timer", "speech"}, "description": "Категория: music — музыка/радио, alarm — будильник, timer — таймер, speech — речь ассистента"},
							},
							"required": []string{"value"},
						},
					},
					{
						"name":        "set_alarm_tone",
						"description": "Сменить мелодию будильника: soft — тихая восходящая, gentle — мягкая, classic — классическая, bright — яркая.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"tone": map[string]any{"type": "STRING", "enum": []string{"soft", "gentle", "classic", "bright"}},
							},
							"required": []string{"tone"},
						},
					},
					{
						"name":        "alarm_control",
						"description": "Управлять звонящим будильником/таймером: pause/snooze — пауза (будильник отложить на 5 минут, таймер заморозить), resume — продолжить таймер, stop — остановить.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"action": map[string]any{"type": "STRING", "enum": []string{"pause", "snooze", "resume", "stop"}},
							},
							"required": []string{"action"},
						},
					},
					{
						"name":        "set_alarm",
						"description": "Создать будильник на местное время. time — ЧЧ:ММ (24 часа). date — YYYY-MM-DD или не указывай для ближайшего будущего (сегодня/завтра). repeat: once, daily, weekdays, weekends.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"time":   map[string]any{"type": "STRING", "description": "Время будильника ЧЧ:ММ"},
								"date":   map[string]any{"type": "STRING", "description": "Дата YYYY-MM-DD; можно не указывать"},
								"label":  map[string]any{"type": "STRING", "description": "Название будильника"},
								"repeat": map[string]any{"type": "STRING", "enum": []string{"once", "daily", "weekdays", "weekends"}},
							},
							"required": []string{"time"},
						},
					},
					{
						"name":        "set_timer",
						"description": "Запустить таймер. duration_seconds — длительность в секундах (2 минуты = 120). Фраза «таймер на 12:05» — это длительность 12 минут 5 секунд (725 с), а не время суток. Не переспрашивай подтверждение — сразу вызывай set_timer.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"duration_seconds": map[string]any{"type": "INTEGER", "description": "Длительность в секундах"},
								"minutes":          map[string]any{"type": "INTEGER"},
								"seconds":          map[string]any{"type": "INTEGER"},
								"label":            map[string]any{"type": "STRING"},
							},
						},
					},
					{
						"name":        "set_reminder",
						"description": "Создать голосовое напоминание на местное время. text — что напомнить, time — ЧЧ:ММ, date — YYYY-MM-DD или не указывай, repeat — once или daily.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"text":   map[string]any{"type": "STRING"},
								"time":   map[string]any{"type": "STRING", "description": "ЧЧ:ММ"},
								"date":   map[string]any{"type": "STRING", "description": "YYYY-MM-DD; можно не указывать"},
								"repeat": map[string]any{"type": "STRING", "enum": []string{"once", "daily"}},
							},
							"required": []string{"text", "time"},
						},
					},
					{
						"name":        "notes_control",
						"description": "Заметки, список покупок и список дел: add — добавить текст, list — показать, check — отметить выполненным, delete — удалить.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"action": map[string]any{"type": "STRING", "enum": []string{"add", "list", "check", "delete"}},
								"kind":   map[string]any{"type": "STRING", "enum": []string{"note", "shopping", "todo"}},
								"text":   map[string]any{"type": "STRING"},
							},
							"required": []string{"action"},
						},
					},
					{
						"name":        "stopwatch_control",
						"description": "Секундомер: start — запустить/продолжить, pause — пауза, reset — сброс, status — текущее время.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"action": map[string]any{"type": "STRING", "enum": []string{"start", "pause", "reset", "status"}},
							},
							"required": []string{"action"},
						},
					},
					{
						"name":        "get_weather",
						"description": "Текущая погода в сохранённом городе (кратко) для вопросов «какая погода сейчас/сегодня/завтра». Для прогноза на неделю вызывай get_weather_week.",
						"parameters": map[string]any{
							"type": "OBJECT",
							"properties": map[string]any{
								"when": map[string]any{"type": "STRING", "enum": []string{"now", "today", "tomorrow"}, "description": "now — сейчас; today/tomorrow — прогноз"},
							},
						},
					},
					{
						"name":        "get_weather_week",
						"description": "Прогноз погоды на 7 дней из локального погодного сервиса (сохранённый город). Вызывай, когда просят погоду на неделю или по дням.",
						"parameters":  map[string]any{"type": "OBJECT", "properties": map[string]any{}},
					},
				},
			}},
		},
	}
}

func (g *geminiVoice) Exchange(ctx context.Context, wav []byte) ([]byte, error) {
	return g.ExchangeWithTools(ctx, wav, nil)
}

func geminiFallbackModel() string {
	if v := strings.TrimSpace(os.Getenv("YAGPT_GEMINI_FALLBACK_MODEL")); v != "" {
		return v
	}
	return "gemini-2.5-flash-native-audio-preview-09-2025"
}

func geminiWaitEnv(name string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return def
}

func geminiRetryable(err error) bool {
	if err == nil || errors.Is(err, errGeminiNotConfigured) || errors.Is(err, errWav) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}

func (g *geminiVoice) ExchangeWithTools(ctx context.Context, wav []byte, tool voiceToolFunc) ([]byte, error) {
	// A tool can commit before the websocket or its response is lost.
	// Retrying that audio (even on another model) could repeat the action.
	invoked := false
	if run := tool; run != nil {
		tool = func(tc context.Context, name string, args map[string]any) (map[string]any, error) {
			invoked = true
			return run(tc, name, args)
		}
	}
	out, err := g.exchangeOnce(ctx, wav, tool)
	if err != nil && invoked {
		logWarnf("gemini: reply failed after tool call; exchange not retried")
		return nil, err
	}
	if err != nil && ctx.Err() == nil && geminiRetryable(err) {
		next := g.model
		if fb := geminiFallbackModel(); fb != "" && fb != next {
			next = fb
		}
		logWarnf("gemini: retrying exchange reason=%s model=%s", voiceFailureLabel(err, nil), next)
		g2 := *g
		g2.model = next
		return g2.exchangeOnce(ctx, wav, tool)
	}
	return out, err
}

func (g *geminiVoice) exchangeOnce(ctx context.Context, wav []byte, tool voiceToolFunc) ([]byte, error) {
	start := time.Now()
	if validWav(wav, true) != nil {
		return nil, errWav
	}
	key, e := g.loadKey()
	if e != nil {
		return nil, errGeminiNotConfigured
	}
	pcm, rate, e := wavPCM16(wav)
	if e != nil || rate != bridgeRate {
		return nil, errWav
	}
	u, e := url.Parse(g.endpoint)
	if e != nil {
		return nil, errGeminiNotConfigured
	}
	q := u.Query()
	q.Set("key", key)
	u.RawQuery = q.Encode()
	conn, response, e := websocket.Dial(ctx, u.String(), nil)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		logWarnf("gemini: dial failed: %s", voiceFailureLabel(e, response))
		return nil, errors.New("gemini websocket dial failed")
	}
	logDebugf("gemini: ws connected model=%s voice=%s", g.model, g.voice)
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 20)

	send := func(obj any) error {
		b, e := json.Marshal(obj)
		if e != nil {
			return e
		}
		return conn.Write(ctx, websocket.MessageText, b)
	}
	setup := g.setupPayload()
	if tool == nil {
		// In preview there is no authority to operate the station.
		cfg := setup["setup"].(map[string]any)
		delete(cfg, "tools")
		cfg["systemInstruction"] = map[string]any{"parts": []map[string]string{{"text": "Отвечай кратко по-русски. Режим предварительного просмотра: инструменты недоступны. Не сообщай о выполнении действий."}}}
	}
	if e = send(setup); e != nil {
		return nil, errors.New("gemini setup failed")
	}
	if e = g.waitSetup(ctx, conn); e != nil {
		logWarnf("gemini: setup failed: %s", voiceFailureLabel(e, nil))
		return nil, e
	}
	logDebugf("gemini: setup complete model=%s ms=%d", g.model, time.Since(start).Milliseconds())
	const chunk = 32000
	for off := 0; off < len(pcm); off += chunk {
		end := off + chunk
		if end > len(pcm) {
			end = len(pcm)
		}
		if e = send(map[string]any{
			"realtimeInput": map[string]any{
				"audio": map[string]any{
					"data":     base64.StdEncoding.EncodeToString(pcm[off:end]),
					"mimeType": "audio/pcm;rate=16000",
				},
			},
		}); e != nil {
			return nil, errors.New("gemini audio send failed")
		}
	}
	if e = send(map[string]any{"realtimeInput": map[string]any{"audioStreamEnd": true}}); e != nil {
		return nil, errors.New("gemini stream end failed")
	}
	logDebugf("gemini: audio sent bytes=%d ms=%d", len(pcm), time.Since(start).Milliseconds())

	var out []byte
	var calls geminiToolCalls
	afterTool := false
	firstEvent := true
	firstAudio := false
	for {
		wait := geminiWaitEnv("YAGPT_GEMINI_FIRST_TIMEOUT_MS", 8*time.Second)
		if afterTool {
			wait = geminiWaitEnv("YAGPT_GEMINI_TOOL_TIMEOUT_MS", 20*time.Second)
		}
		readCtx, cancelRead := context.WithTimeout(ctx, wait)
		typ, msg, e := conn.Read(readCtx)
		cancelRead()
		if e != nil {
			logWarnf("gemini: exchange ended after %d ms: %s", time.Since(start).Milliseconds(), voiceFailureLabel(e, nil))
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if firstEvent {
				logWarnf("gemini: no response within %d ms (model=%s)", wait.Milliseconds(), g.model)
				return nil, errGeminiTimeout
			}
			return nil, errors.New("gemini stream ended")
		}
		firstEvent = false
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		var ev struct {
			Error *struct {
				Code    int    `json:"code"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
			ServerContent *struct {
				ModelTurn *struct {
					Parts []struct {
						InlineData *struct {
							Data     string `json:"data"`
							MimeType string `json:"mimeType"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"modelTurn"`
				TurnComplete bool `json:"turnComplete"`
			} `json:"serverContent"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		if ev.Error != nil {
			logWarnf("gemini live error: code=%d status=%q", ev.Error.Code, voiceProviderCode(ev.Error.Status))
			if ev.Error.Code == 401 || ev.Error.Code == 403 || strings.Contains(strings.ToLower(ev.Error.Message), "api key") {
				return nil, errGeminiNotConfigured
			}
			return nil, errors.New("gemini live api error")
		}
		var tc struct {
			ToolCall *struct {
				FunctionCalls []struct {
					ID   string         "json:\"id\""
					Name string         "json:\"name\""
					Args map[string]any "json:\"args\""
				} "json:\"functionCalls\""
			} "json:\"toolCall\""
		}
		if json.Unmarshal(msg, &tc) == nil && tc.ToolCall != nil && len(tc.ToolCall.FunctionCalls) > 0 {
			if len(tc.ToolCall.FunctionCalls) > maxGeminiCalls {
				return nil, errors.New("too many Gemini tool calls")
			}
			responses := make([]map[string]any, 0, len(tc.ToolCall.FunctionCalls))
			for _, call := range tc.ToolCall.FunctionCalls {
				item, err := calls.response(ctx, tool, call.ID, call.Name, call.Args)
				if err != nil {
					return nil, err
				}
				responses = append(responses, item)
			}
			if e = send(map[string]any{"toolResponse": map[string]any{"functionResponses": responses}}); e != nil {
				return nil, errors.New("gemini tool response failed")
			}
			afterTool = true
			logDebugf("gemini: tool call handled count=%d", len(tc.ToolCall.FunctionCalls))
			continue
		}
		if ev.ServerContent != nil {
			if ev.ServerContent.ModelTurn != nil {
				for _, part := range ev.ServerContent.ModelTurn.Parts {
					if part.InlineData == nil || !strings.HasPrefix(part.InlineData.MimeType, "audio/") {
						continue
					}
					b, e := base64.StdEncoding.DecodeString(part.InlineData.Data)
					if e != nil {
						return nil, errors.New("gemini invalid audio")
					}
					if len(out)+len(b) > maxReply {
						return nil, errors.New("gemini response too large")
					}
					if !firstAudio {
						firstAudio = true
						logDebugf("gemini: first audio ms=%d", time.Since(start).Milliseconds())
					}
					afterTool = false
					out = append(out, b...)
				}
			}
			if ev.ServerContent.TurnComplete {
				if len(out) == 0 {
					if afterTool {
						continue
					}
					logWarnf("gemini: turn complete without audio")
					return nil, errRealtimeNoAudio
				}
				logInfof("gemini: reply ok bytes=%d ms=%d", len(out), time.Since(start).Milliseconds())
				reply := resamplePCM16(out, 24000, bridgeRate)
				return encodePCMWAV(reply, bridgeRate), nil
			}
		}
	}
}

// A setup acknowledgement is an object (possibly empty), never a
// truthy scalar, array or null. Both preview and live audio wait for it.
type geminiSetupEvent struct {
	SetupComplete json.RawMessage `json:"setupComplete"`
	Error         *struct {
		Code    int    `json:"code"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

func (e geminiSetupEvent) complete() bool {
	return e.Error == nil && len(e.SetupComplete) > 0 && e.SetupComplete[0] == '{'
}

func (g *geminiVoice) waitSetup(ctx context.Context, conn *websocket.Conn) error {
	setupCtx, cancel := context.WithTimeout(ctx, geminiWaitEnv("YAGPT_GEMINI_SETUP_TIMEOUT_MS", 6*time.Second))
	defer cancel()
	for {
		typ, msg, e := conn.Read(setupCtx)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("gemini setup timeout or closed")
		}
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		var ev geminiSetupEvent
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		if ev.Error != nil {
			logWarnf("gemini setup error: code=%d status=%q", ev.Error.Code, voiceProviderCode(ev.Error.Status))
			if ev.Error.Code == 401 || ev.Error.Code == 403 {
				return errGeminiNotConfigured
			}
			return errors.New("gemini setup error")
		}
		if ev.complete() {
			return nil
		}
	}
}

func writeGeminiKey(path, key string) error {
	key = strings.TrimSpace(key)
	if len(key) < 10 || len(key) > 500 || strings.ContainsAny(key, " \t\r\n") {
		return errors.New("invalid gemini api key")
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return errors.New("invalid gemini api key")
		}
	}
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".gemini-key-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if e = f.Chmod(0600); e != nil {
		return e
	}
	if _, e = f.WriteString(key); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}

func geminiStatus(g *geminiVoice, engine voiceEngine, ctx context.Context) map[string]any {
	_, keyErr := g.loadKey()
	return map[string]any{
		"configured":   keyErr == nil,
		"ready":        g.Ready(ctx),
		"active":       voiceModeName(engine),
		"model":        g.model,
		"text_model":   geminiDefaultTextModel(),
		"voice":        g.voice,
		"key_file":     "state/secrets/gemini-api-key",
		"local_speech": false,
		"instructions": []string{
			"Получить API-ключ в Google AI Studio (aistudio.google.com/apikey) под своим Google-аккаунтом",
			"Вставить ключ в Web UI → Голос → Gemini Live → Сохранить ключ (или файл state/secrets/gemini-api-key, 0600)",
			"Модель по умолчанию gemini-4-live; при необходимости YAGPT_GEMINI_MODEL и YAGPT_GEMINI_VOICE",
			"Голос идёт со станции через Core напрямую в Gemini Live API; ПК не нужен",
		},
	}
}

func registerGeminiVoice(s *core, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/voice/gemini/status", s.protected(func(w http.ResponseWriter, r *http.Request) {
		g := newGeminiVoice()
		respond(w, 200, geminiStatus(g, s.voice, r.Context()))
	}))
	mux.HandleFunc("PUT /v1/voice/gemini/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			APIKey string `json:"api_key"`
		}
		if !decode(w, r, &body) {
			return
		}
		if e := writeGeminiKey(newGeminiVoice().keyPath, body.APIKey); e != nil {
			fail(w, 400, "invalid_api_key", "Invalid Gemini API key")
			return
		}
		respond(w, 200, geminiStatus(newGeminiVoice(), s.voice, r.Context()))
	}))
	mux.HandleFunc("DELETE /v1/voice/gemini/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if e := os.Remove(newGeminiVoice().keyPath); e != nil && !os.IsNotExist(e) {
			fail(w, 500, "key_remove_failed", "Cannot remove Gemini API key")
			return
		}
		respond(w, 200, geminiStatus(newGeminiVoice(), s.voice, r.Context()))
	}))
}

// Synthesize speaks a short text verbatim with the active Gemini Live voice.
// It opens a text-only turn on the same live model (no tools, AUDIO response).
func (g *geminiVoice) Synthesize(ctx context.Context, text string) ([]byte, error) {
	if !ttsTextOK(strings.TrimSpace(text)) {
		return nil, errTTSInvalid
	}
	key, e := g.loadKey()
	if e != nil {
		return nil, errGeminiNotConfigured
	}
	u, e := url.Parse(g.endpoint)
	if e != nil {
		return nil, errGeminiNotConfigured
	}
	q := u.Query()
	q.Set("key", key)
	u.RawQuery = q.Encode()
	conn, _, e := websocket.Dial(ctx, u.String(), nil)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("gemini websocket dial failed")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(32 << 20)
	send := func(obj any) error {
		b, e := json.Marshal(obj)
		if e != nil {
			return e
		}
		return conn.Write(ctx, websocket.MessageText, b)
	}
	setup := map[string]any{
		"setup": map[string]any{
			"model":            "models/" + g.model,
			"generationConfig": g.audioGenerationConfig(),
			"systemInstruction": map[string]any{
				"parts": []map[string]any{{"text": "Ты озвучиваешь тексты объявлений. Произнеси текст пользователя дословно на языке оригинала, без пояснений и без своих добавлений."}},
			},
		},
	}
	if e = send(setup); e != nil {
		return nil, errors.New("gemini setup failed")
	}
	if e = g.waitSetup(ctx, conn); e != nil {
		return nil, e
	}
	if e = send(map[string]any{"clientContent": map[string]any{
		"turns":        []map[string]any{{"role": "user", "parts": []map[string]any{{"text": text}}}},
		"turnComplete": true,
	}}); e != nil {
		return nil, errors.New("gemini text send failed")
	}
	readCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var out []byte
	for {
		typ, msg, e := conn.Read(readCtx)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("gemini tts stream ended")
		}
		if typ != websocket.MessageText && typ != websocket.MessageBinary {
			continue
		}
		var ev struct {
			Error *struct {
				Code    int    `json:"code"`
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
			ServerContent *struct {
				ModelTurn *struct {
					Parts []struct {
						InlineData *struct {
							Data     string `json:"data"`
							MimeType string `json:"mimeType"`
						} `json:"inlineData"`
					} `json:"parts"`
				} `json:"modelTurn"`
				TurnComplete bool `json:"turnComplete"`
			} `json:"serverContent"`
		}
		if json.Unmarshal(msg, &ev) != nil {
			continue
		}
		if ev.Error != nil {
			logWarnf("gemini tts error: code=%d status=%q", ev.Error.Code, voiceProviderCode(ev.Error.Status))
			if ev.Error.Code == 401 || ev.Error.Code == 403 || strings.Contains(strings.ToLower(ev.Error.Message), "api key") {
				return nil, errGeminiNotConfigured
			}
			return nil, errors.New("gemini tts api error")
		}
		if ev.ServerContent != nil {
			if ev.ServerContent.ModelTurn != nil {
				for _, part := range ev.ServerContent.ModelTurn.Parts {
					if part.InlineData == nil || !strings.HasPrefix(part.InlineData.MimeType, "audio/") {
						continue
					}
					b, e := base64.StdEncoding.DecodeString(part.InlineData.Data)
					if e != nil {
						return nil, errors.New("gemini invalid audio")
					}
					if len(out)+len(b) > maxReply {
						return nil, errors.New("gemini response too large")
					}
					out = append(out, b...)
				}
			}
			if ev.ServerContent.TurnComplete {
				if len(out) == 0 {
					return nil, errRealtimeNoAudio
				}
				reply := resamplePCM16(out, 24000, bridgeRate)
				return encodePCMWAV(reply, bridgeRate), nil
			}
		}
	}
}
