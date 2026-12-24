package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // Minimal Buildroot stations need an embedded IANA time-zone database.
)

type stagedLighting struct {
	Profile struct {
		Effect               string   `json:"effect"`
		Colors               []string `json:"colors"`
		Brightness           int      `json:"brightness"`
		ClockBrightness      int      `json:"clock_brightness"`
		When                 string   `json:"when"`
		NightEnabled         bool     `json:"night_enabled"`
		NightStart           string   `json:"night_start"`
		NightEnd             string   `json:"night_end"`
		NightClockBrightness int      `json:"night_clock_brightness"`
	} `json:"profile"`
	StagedOnly      bool   `json:"staged_only"`
	Applied         bool   `json:"applied"`
	StationSwitched bool   `json:"station_switched"`
	Runtime         string `json:"runtime,omitempty"`
}

var rgbPattern = regexp.MustCompile("^[0-9A-Fa-f]{6}$")

func (p stagedLighting) valid() bool {
	if !p.StagedOnly || p.Applied || p.StationSwitched || len(p.Profile.Colors) != 6 || p.Profile.Brightness < 0 || p.Profile.Brightness > 100 || p.Profile.ClockBrightness < 0 || p.Profile.ClockBrightness > 100 || p.Profile.NightClockBrightness < 0 || p.Profile.NightClockBrightness > 100 {
		return false
	}
	for _, c := range p.Profile.Colors {
		if !rgbPattern.MatchString(c) {
			return false
		}
	}
	switch p.Profile.Effect {
	case "solid", "off", "pulse", "rainbow", "chase":
	default:
		return false
	}
	switch p.Profile.When {
	case "speaking", "conversation", "manual":
	default:
		return false
	}
	return true
}

type lightingStatus struct{ State, Digest string }

func (p stagedLighting) digest() string {
	b, _ := json.Marshal(p.Profile)
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}

func (c *client) fetchLightingProfile(ctx context.Context, stage bool) (stagedLighting, error) {
	var p stagedLighting
	b, _, e := c.request(ctx, "GET", "/lighting-profile", "", nil, 4096)
	if e != nil {
		return p, e
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || !p.valid() {
		return p, errors.New("invalid or active lighting response")
	}
	if !stage {
		return p, nil
	}
	if e = os.MkdirAll(c.cfg.StateDir, 0700); e != nil {
		return p, e
	}
	cached := p
	cached.Runtime = "" // runtime acknowledgement changes must never rewrite flash
	b, e = json.Marshal(cached)
	if e != nil {
		return p, e
	}
	path := filepath.Join(c.cfg.StateDir, "lighting-staged.json")
	if f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0); err == nil {
		st, err := f.Stat()
		same := false
		if err == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0600 && st.Size() == int64(len(b)) {
			old, err := bounded(f, 4096)
			same = err == nil && bytes.Equal(old, b)
		}
		f.Close()
		if same {
			return p, nil
		}
	}
	return p, atomicWrite(path, b)
}

func clockText(now time.Time, zone string) (string, error) {
	if zone == "" || zone == "Local" {
		return "", errors.New("configured station time zone unavailable")
	}
	loc, e := time.LoadLocation(zone)
	if e != nil {
		return "", errors.New("configured station time zone unavailable")
	}
	return now.In(loc).Format("1504"), nil
}

func (c *client) applyStandaloneLighting(ctx context.Context, p stagedLighting, zone string) error {
	// Explicit standalone only. The display process independently verifies root, mute,
	// absent Quasar, current sysfs values and exclusive clock+ring leases before writes.
	text, e := clockText(time.Now(), zone)
	if e != nil {
		return e
	}
	child, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, "/data/opt/bin/yagpt-station-display", "leds", "profile", "apply", "--clock", text, "--clock-brightness", fmt.Sprint(p.Profile.ClockBrightness))
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second
	out, e := cmd.Output()
	if e != nil || strings.TrimSpace(string(out)) != "LIGHTING_APPLIED" {
		return errors.New("standalone lighting gated or not verified")
	}
	return nil
}

func (c *client) readLightingProfile(ctx context.Context, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--stage" && args[0] != "--apply" {
		return errors.New("lighting-profile [--stage|--apply]")
	}
	p, e := c.fetchLightingProfile(ctx, len(args) == 1)
	if e != nil {
		return e
	}
	if len(args) == 0 {
		return json.NewEncoder(os.Stdout).Encode(p)
	}
	if args[0] == "--stage" {
		fmt.Println("lighting profile staged; no hardware changes")
		return nil
	}
	h, e := c.status(ctx)
	if e != nil {
		return e
	}
	if e = c.applyStandaloneLighting(ctx, p, h.Timezone); e != nil {
		return e
	}
	fmt.Println("Standalone profile applied; idle clock brightness verified, ring off until conversation or manual preview")
	return nil
}

// Heartbeat polls the read-only profile. Writes are opt-in and fail closed at the
// hardware controller; unavailable server/old firmware never cause hardware writes.
type lightingProfilePoll struct {
	next time.Time
	wg   sync.WaitGroup
}

func (p *lightingProfilePoll) heartbeat(ctx context.Context, c *client, now time.Time, online, standalone bool, zone string) {
	if !online || ctx.Err() != nil || now.Before(p.next) {
		return
	}
	p.next = now.Add(10 * time.Second)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		v, e := c.fetchLightingProfile(child, true)
		cancel()
		if e != nil {
			c.lighting.Store(nil)
			return
		}
		// New server advertises runtime acknowledgement. Never send new telemetry keys
		// to an older server, which validates its heartbeat strictly.
		report := v.Runtime != ""
		if !report {
			c.lighting.Store(nil)
		}
		state := "staged"
		if standalone {
			if e = c.applyStandaloneLighting(ctx, v, zone); e == nil {
				state = "standalone_applied"
			} else {
				state = "blocked"
			}
		}
		if report {
			c.lighting.Store(&lightingStatus{State: state, Digest: v.digest()})
		}
	}()
}
