// Command station-esphome serves the ESPHome Native API (plaintext or Noise)
// and bridges Home Assistant Voice Assistant pipelines to station audio.
//
// Audio commands default to arecord/aplay at 16 kHz mono s16le; override with
// -capture-cmd / -play-cmd. Trigger a pipeline with SIGUSR1 or (with
// -trigger-stdin) a line on stdin. See client/docs/pulsar.md.
package main

import (
	"bufio"
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"yagpt-client/internal/esphomeapi"
	"yagpt-client/internal/esphomevoice"
)

func main() {
	listen := flag.String("listen", ":6053", "listen address")
	name := flag.String("name", "yagpt-station", "device name")
	friendly := flag.String("friendly-name", "YaGPT Station", "friendly name")
	mac := flag.String("mac", "", "MAC address, e.g. AA:BB:CC:DD:EE:FF")
	model := flag.String("model", "Yandex Station Mini 2 (YA00020)", "device model")
	area := flag.String("area", "", "suggested area")
	apiKey := flag.String("api-key", "", "ESPHome API encryption key (base64, 32 bytes); empty = plaintext")
	captureCmd := flag.String("capture-cmd", "", "microphone capture command (raw 16 kHz mono s16le)")
	playCmd := flag.String("play-cmd", "", "TTS playback command (raw 16 kHz mono s16le on stdin)")
	triggerStdin := flag.Bool("trigger-stdin", false, "trigger a voice pipeline on each stdin line")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)

	audio := esphomevoice.DefaultCommandAudio()
	if *captureCmd != "" {
		audio.CaptureCommand = esphomevoice.ParseCommand(*captureCmd)
	}
	if *playCmd != "" {
		audio.PlaybackCommand = esphomevoice.ParseCommand(*playCmd)
	}
	sat := esphomevoice.New(&audio, log.Printf)
	cfg := esphomeapi.Config{
		Name:          *name,
		FriendlyName:  *friendly,
		MACAddress:    *mac,
		Model:         *model,
		SuggestedArea: *area,
	}
	if *apiKey != "" {
		key, err := esphomeapi.ParseEncryptionKey(*apiKey)
		if err != nil {
			log.Fatal(err)
		}
		cfg.EncryptionKey = key
	}
	srv := esphomeapi.NewServer(cfg, sat.Callbacks())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}

	trigger := func() {
		if err := sat.Trigger(ctx, "wake"); err != nil {
			log.Printf("trigger: %v", err)
			return
		}
	}
	usr1 := make(chan os.Signal, 1)
	signal.Notify(usr1, syscall.SIGUSR1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-usr1:
				trigger()
			}
		}
	}()
	if *triggerStdin {
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				trigger()
			}
		}()
	}
	go func() {
		<-ctx.Done()
		sat.Stop()
	}()
	log.Printf("ESPHOME_API_READY addr=%s name=%s encryption=%t", ln.Addr(), cfg.Name, len(cfg.EncryptionKey) > 0)
	if err := srv.Serve(ctx, ln); err != nil {
		log.Fatal(err)
	}
}
