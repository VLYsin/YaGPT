package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type airplayComponent struct {
	Enabled         bool    `json:"enabled"`
	Name            string  `json:"name"`
	Interface       string  `json:"interface"`
	ListenAddress   string  `json:"listen_address"`
	Device          string  `json:"device"`
	OutputDelayMS   int     `json:"output_delay_ms"`
	InitialVolumeDB float64 `json:"initial_volume_db"`
}

type btProxyComponent struct {
	Enabled bool   `json:"enabled"`
	Aliases string `json:"aliases"`
}

type esphomeComponent struct {
	Enabled       bool   `json:"enabled"`
	Name          string `json:"name"`
	MACAddress    string `json:"mac_address"`
	Port          int    `json:"port"`
	Model         string `json:"model"`
	SuggestedArea string `json:"suggested_area"`
}

type sendspinComponent struct {
	Enabled    bool   `json:"enabled"`
	ServerAddr string `json:"server_addr"`
	Path       string `json:"path"`
	Name       string `json:"name"`
	Output     string `json:"output"`
}

type wakeComponent struct {
	Engine    string  `json:"engine"`
	WakeWord  string  `json:"wake_word"`
	ModelPath string  `json:"model_path"`
	Threshold float64 `json:"threshold"`
}

type componentsSettings struct {
	AirPlay  airplayComponent  `json:"airplay"`
	BtProxy  btProxyComponent  `json:"bt_proxy"`
	ESPHome  esphomeComponent  `json:"esphome"`
	Sendspin sendspinComponent `json:"sendspin"`
	Wake     wakeComponent     `json:"wake"`
}

func defaultComponents() componentsSettings {
	return componentsSettings{
		AirPlay:  airplayComponent{Name: "YaGPT AirPlay", ListenAddress: ":7000", Device: "default", OutputDelayMS: 160, InitialVolumeDB: -20},
		ESPHome:  esphomeComponent{Name: "yagpt-station", Port: 6053, Model: "Yandex Station Mini 2 (YA00020)"},
		Sendspin: sendspinComponent{Path: "/sendspin", Name: "YaGPT Station", Output: "-"},
		Wake:     wakeComponent{Engine: "server_vosk", WakeWord: "гемини", Threshold: 0.5},
	}
}

func (c *componentsSettings) withDefaults() {
	d := defaultComponents()
	if c.AirPlay.Name == "" {
		c.AirPlay.Name = d.AirPlay.Name
	}
	if c.AirPlay.ListenAddress == "" {
		c.AirPlay.ListenAddress = d.AirPlay.ListenAddress
	}
	if c.AirPlay.Device == "" {
		c.AirPlay.Device = d.AirPlay.Device
	}
	if c.AirPlay.OutputDelayMS == 0 {
		c.AirPlay.OutputDelayMS = d.AirPlay.OutputDelayMS
	}
	if c.AirPlay.InitialVolumeDB == 0 {
		c.AirPlay.InitialVolumeDB = d.AirPlay.InitialVolumeDB
	}
	if c.ESPHome.Name == "" {
		c.ESPHome.Name = d.ESPHome.Name
	}
	if c.ESPHome.Port == 0 {
		c.ESPHome.Port = d.ESPHome.Port
	}
	if c.ESPHome.Model == "" {
		c.ESPHome.Model = d.ESPHome.Model
	}
	if c.Sendspin.Path == "" {
		c.Sendspin.Path = d.Sendspin.Path
	}
	if c.Sendspin.Name == "" {
		c.Sendspin.Name = d.Sendspin.Name
	}
	if c.Sendspin.Output == "" {
		c.Sendspin.Output = d.Sendspin.Output
	}
	if c.Wake.Engine == "" {
		c.Wake.Engine = d.Wake.Engine
	}
	if c.Wake.WakeWord == "" {
		c.Wake.WakeWord = d.Wake.WakeWord
	}
	if c.Wake.Threshold == 0 {
		c.Wake.Threshold = d.Wake.Threshold
	}
}

var (
	esphomeNameRE = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,31}$`)
	macRE         = regexp.MustCompile(`^([0-9A-F]{2}:){5}[0-9A-F]{2}$`)
)

func splitHostPortOK(v string) bool {
	_, _, err := net.SplitHostPort(v)
	return err == nil
}

func cleanText(s string, max int) bool {
	if len(s) > max || strings.ContainsAny(s, "\r\n\x00") {
		return false
	}
	return true
}

func (c componentsSettings) validate() error {
	a := c.AirPlay
	if !cleanText(a.Name, 63) || strings.TrimSpace(a.Name) == "" {
		return errors.New("invalid AirPlay name")
	}
	if _, _, err := net.SplitHostPort(a.ListenAddress); err != nil {
		return errors.New("invalid AirPlay listen address")
	}
	if a.OutputDelayMS < 0 || a.OutputDelayMS > 5000 || a.InitialVolumeDB < -144 || a.InitialVolumeDB > 0 || a.InitialVolumeDB != a.InitialVolumeDB {
		return errors.New("invalid AirPlay audio settings")
	}
	if a.Interface != "" && (strings.ContainsAny(a.Interface, " \t\r\n") || len(a.Interface) > 32) {
		return errors.New("invalid AirPlay interface")
	}
	if a.Device == "" || strings.ContainsAny(a.Device, " \t\r\n") || len(a.Device) > 64 {
		return errors.New("invalid AirPlay device")
	}
	if !cleanText(c.BtProxy.Aliases, 512) {
		return errors.New("invalid bt-proxy aliases")
	}
	e := c.ESPHome
	if !esphomeNameRE.MatchString(e.Name) || (e.MACAddress != "" && !macRE.MatchString(e.MACAddress)) || e.Port < 1 || e.Port > 65535 || !cleanText(e.Model, 120) || !cleanText(e.SuggestedArea, 120) {
		return errors.New("invalid ESPHome settings")
	}
	s := c.Sendspin
	if (s.ServerAddr != "" && !splitHostPortOK(s.ServerAddr)) || !strings.HasPrefix(s.Path, "/") || len(s.Path) > 64 || strings.ContainsAny(s.Path, " \t\r\n") || !cleanText(s.Name, 64) || strings.TrimSpace(s.Name) == "" || !cleanText(s.Output, 200) {
		return errors.New("invalid Sendspin settings")
	}
	w := c.Wake
	if (w.Engine != "server_vosk" && w.Engine != "local_tflite") || !cleanText(w.WakeWord, 64) || strings.TrimSpace(w.WakeWord) == "" || !cleanText(w.ModelPath, 256) || w.Threshold < 0 || w.Threshold > 1 {
		return errors.New("invalid wake settings")
	}
	return nil
}

type componentStore struct{ path string }

func (st *componentStore) load() (componentsSettings, error) {
	cfg := defaultComponents()
	raw, err := readLocalState(st.path, 8192, 0)
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, errors.New("components storage unavailable")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&cfg) != nil || d.Decode(new(any)) != io.EOF {
		return defaultComponents(), errors.New("invalid components storage")
	}
	cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return defaultComponents(), err
	}
	return cfg, nil
}

func (st *componentStore) save(cfg componentsSettings) error {
	cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return savePrivateConfig(st.path, append(b, '\n'))
}

// Unique 0600 files avoid collisions between simultaneous UI writes.
func savePrivateConfig(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := haWriteTemp(dir, ".settings-", data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}

func validComponentKey(key string) bool {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(key); err == nil && len(b) == 32 {
			return true
		}
	}
	return false
}

func writeComponentSecret(path, key string) error {
	key = strings.TrimSpace(key)
	if !validComponentKey(key) {
		return errors.New("invalid key")
	}
	return savePrivateConfig(path, []byte(key+"\n"))
}

type componentSecrets struct{ esphomeKey, sendspinPSK string }

func filePresent(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func (cs componentSecrets) status() map[string]bool {
	return map[string]bool{
		"esphome_api_key_configured": filePresent(cs.esphomeKey),
		"sendspin_psk_configured":    filePresent(cs.sendspinPSK),
	}
}

func (s *core) registerComponents(mux *http.ServeMux) {
	store := &componentStore{path: filepath.Join(dataDir, "components.json")}
	sec := componentSecrets{esphomeKey: filepath.Join(dataDir, "secrets", "esphome-api-key"), sendspinPSK: filepath.Join(dataDir, "secrets", "sendspin-psk")}
	mux.HandleFunc("GET /v1/components/wake/status", s.protected(wakeStatus))
	mux.HandleFunc("GET /v1/components", s.protected(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := store.load()
		if err != nil {
			fail(w, 500, "components_storage", "Cannot read component settings")
			return
		}
		respond(w, 200, map[string]any{"settings": cfg, "secrets": sec.status()})
	}))
	mux.HandleFunc("PUT /v1/components", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var in componentsSettings
		if !decode(w, r, &in) {
			return
		}
		in.withDefaults()
		if err := store.save(in); err != nil {
			fail(w, 400, "invalid_components", err.Error())
			return
		}
		respond(w, 200, map[string]any{"settings": in, "secrets": sec.status()})
	}))
	mux.HandleFunc("PUT /v1/components/esphome/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			APIKey string `json:"api_key"`
		}
		if !decode(w, r, &body) {
			return
		}
		if err := writeComponentSecret(sec.esphomeKey, body.APIKey); err != nil {
			fail(w, 400, "invalid_api_key", "ESPHome API key must be base64 of 32 bytes")
			return
		}
		respond(w, 200, sec.status())
	}))
	mux.HandleFunc("DELETE /v1/components/esphome/key", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if err := os.Remove(sec.esphomeKey); err != nil && !os.IsNotExist(err) {
			fail(w, 500, "key_storage", "Cannot delete ESPHome API key")
			return
		}
		respond(w, 200, sec.status())
	}))
	mux.HandleFunc("PUT /v1/components/sendspin/psk", s.protected(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			PSK string `json:"psk"`
		}
		if !decode(w, r, &body) {
			return
		}
		if err := writeComponentSecret(sec.sendspinPSK, body.PSK); err != nil {
			fail(w, 400, "invalid_psk", "Sendspin PSK must be base64 of 32 bytes")
			return
		}
		respond(w, 200, sec.status())
	}))
	mux.HandleFunc("DELETE /v1/components/sendspin/psk", s.protected(func(w http.ResponseWriter, r *http.Request) {
		if err := os.Remove(sec.sendspinPSK); err != nil && !os.IsNotExist(err) {
			fail(w, 500, "key_storage", "Cannot delete Sendspin PSK")
			return
		}
		respond(w, 200, sec.status())
	}))
}
