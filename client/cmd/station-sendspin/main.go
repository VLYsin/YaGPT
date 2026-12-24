// Command station-sendspin connects to a Sendspin server (Music Assistant) as
// a player@v1 client and writes received PCM s16le audio to a file or stdout.
//
// Example: station-sendspin -server 192.0.2.10:8927 -out - | aplay -t raw -f S16_LE -c 2 -r 48000
package main

import (
	"context"
	"encoding/base64"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"yagpt-client/internal/sendspin"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	server := flag.String("server", "", "Sendspin server host:port (e.g. 192.0.2.10:8927)")
	path := flag.String("path", "/sendspin", "WebSocket path")
	name := flag.String("name", "YaGPT Station", "player name")
	identityPath := flag.String("identity", "/data/opt/etc/yagpt-client/sendspin/identity.json", "persistent identity file")
	pskFlag := flag.String("psk", "", "optional pairing PSK (base64, 32 bytes); empty uses the Sentinel PSK")
	outPath := flag.String("out", "-", "PCM output file, or - for stdout")
	flag.Parse()
	if *server == "" {
		log.Fatal("sendspin: -server is required")
	}
	var psk []byte
	if *pskFlag != "" {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
			if b, err := enc.DecodeString(*pskFlag); err == nil && len(b) == 32 {
				psk = b
				break
			}
		}
		if psk == nil {
			log.Fatal("sendspin: -psk must be base64 of 32 bytes")
		}
	}
	var out io.Writer = os.Stdout
	if *outPath != "-" {
		f, err := os.OpenFile(*outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		out = f
	}
	var mu sync.Mutex
	client := sendspin.NewClient(sendspin.ClientConfig{
		ServerAddr:   *server,
		Path:         *path,
		Name:         *name,
		IdentityPath: *identityPath,
		PSK:          psk,
		Logf:         log.Printf,
		OnStreamStart: func(f sendspin.AudioFormat) {
			log.Printf("sendspin stream: codec=%s rate=%d channels=%d bit_depth=%d", f.Codec, f.SampleRate, f.Channels, f.BitDepth)
		},
		OnAudio: func(ch sendspin.AudioChunk, _ sendspin.AudioFormat) {
			mu.Lock()
			defer mu.Unlock()
			if _, err := out.Write(ch.Data); err != nil {
				log.Printf("sendspin: output write failed: %v", err)
			}
		},
	})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := client.Run(ctx); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
