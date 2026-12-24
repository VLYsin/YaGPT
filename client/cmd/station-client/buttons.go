package main

import (
	"context"
	"encoding/binary"
	"io"
	"log"
	"os"
	"sync"
	"time"
)

const (
	keyVolumeDown = 114
	keyVolumeUp   = 115
	keyVoiceTouch = 582
)

var volumeButtonMu sync.Mutex

func adjustMasterVolume(ctx context.Context, op string) {
	volumeButtonMu.Lock()
	defer volumeButtonMu.Unlock()
	actx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, e := executeLocalAction(actx, alsaHardware{}, deviceAction{Type: "device", Operation: op}); e != nil {
		log.Printf("volume button failed: %s err=%v", op, e)
		return
	}
	if v, e := (alsaHardware{}).volume(actx); e == nil {
		showDisplayVolume(v)
		log.Printf("volume button: %s -> %d", op, v)
	}
}

// buttonLoop consumes the standard evdev driver (sar0_pad0) for the top
// capacitive buttons: volume up/down and the microphone touch key. The mute
// state itself is a hardware latch exposed on GPIO414; software only reads it.
func buttonLoop(parent context.Context, c *client) {
	for parent.Err() == nil {
		f, e := os.Open("/dev/input/event0")
		if e != nil {
			time.Sleep(2 * time.Second)
			continue
		}
		done := make(chan struct{})
		go func() {
			select {
			case <-parent.Done():
				f.Close()
			case <-done:
			}
		}()
		buf := make([]byte, 24)
		for {
			if _, e = io.ReadFull(f, buf); e != nil {
				break
			}
			typ := binary.LittleEndian.Uint16(buf[16:18])
			code := binary.LittleEndian.Uint16(buf[18:20])
			value := int32(binary.LittleEndian.Uint32(buf[20:24]))
			if typ != 1 || value != 1 {
				continue
			}
			switch code {
			case keyVolumeDown:
				go adjustMasterVolume(parent, "volume_down")
			case keyVolumeUp:
				go adjustMasterVolume(parent, "volume_up")
			case keyVoiceTouch:
				log.Printf("mic touch key: muted=%v", !micEnabled())
			}
		}
		close(done)
		f.Close()
		if parent.Err() == nil {
			time.Sleep(time.Second)
		}
	}
}
