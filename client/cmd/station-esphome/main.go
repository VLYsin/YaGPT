// Command station-esphome serves a minimal ESPHome Native API endpoint for
// Home Assistant (plaintext, phase 1 protocol foundation).
//
// Voice audio capture and TTS playback are not wired yet: the server answers
// Hello/DeviceInfo/Ping/ListEntities and accepts Voice Assistant subscriptions,
// audio and announce messages, logging them. See client/docs/pulsar.md.
package main

import (
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"yagpt-client/internal/esphomeapi"
)

func main() {
	listen := flag.String("listen", ":6053", "listen address")
	name := flag.String("name", "yagpt-station", "device name")
	friendly := flag.String("friendly-name", "YaGPT Station", "friendly name")
	mac := flag.String("mac", "", "MAC address, e.g. AA:BB:CC:DD:EE:FF")
	model := flag.String("model", "Yandex Station Mini 2 (YA00020)", "device model")
	suggested := flag.String("area", "", "suggested area")
	flag.Parse()
	log.SetFlags(log.LstdFlags | log.LUTC)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	srv := esphomeapi.NewServer(esphomeapi.Config{
		Name:          *name,
		FriendlyName:  *friendly,
		MACAddress:    *mac,
		Model:         *model,
		SuggestedArea: *suggested,
	}, esphomeapi.Callbacks{
		OnVoiceAssistantSubscribe: func(s *esphomeapi.Session, sub bool, flags uint32) {
			log.Printf("voice assistant subscribe=%t flags=%d", sub, flags)
		},
		OnVoiceAssistantAudio: func(s *esphomeapi.Session, data []byte, end bool) {
			log.Printf("voice assistant audio: %d bytes end=%t (playback not wired in phase 1)", len(data), end)
		},
		OnVoiceAssistantEvent: func(s *esphomeapi.Session, ev esphomeapi.VoiceAssistantEventResponse) {
			log.Printf("voice assistant event=%d data=%v", ev.EventType, ev.Data)
		},
		OnVoiceAssistantAnnounce: func(s *esphomeapi.Session, req esphomeapi.VoiceAssistantAnnounceRequest) {
			log.Printf("voice assistant announce: %q", req.Text)
		},
	})
	log.Printf("ESPHOME_API_READY addr=%s name=%s", ln.Addr(), *name)
	if err := srv.Serve(ctx, ln); err != nil {
		log.Fatal(err)
	}
}
