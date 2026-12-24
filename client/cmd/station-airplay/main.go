// Command station-airplay runs the Go AirPlay 2 audio receiver on the station.
//
// The receiver itself is provided by github.com/skrashevich/station-airplay
// (Apache-2.0); this command adds YaGPT defaults, lifecycle handling and
// playback status logging. The binary must be packaged with the embedded PCM
// helper by scripts/build-airplay.sh before it can open ALSA output.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	airplay "github.com/skrashevich/station-airplay"
)

var version = "dev"

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC)
	var cfg airplay.Config
	delay := 160 * time.Millisecond
	volume := -20.0
	flag.StringVar(&cfg.Name, "name", "YaGPT AirPlay", "Name shown in AirPlay")
	flag.StringVar(&cfg.Interface, "interface", "", "Network interface (automatic by default)")
	flag.StringVar(&cfg.ListenAddress, "listen", ":7000", "IPv4 RTSP address and port")
	flag.StringVar(&cfg.DataDir, "data-dir", "/data/opt/etc/yagpt-client/airplay", "Persistent identity and pairing directory")
	flag.StringVar(&cfg.Device, "device", "default", "ALSA PCM name")
	flag.DurationVar(&delay, "output-delay", delay, "Estimated audio output latency")
	flag.Float64Var(&volume, "volume", volume, "Initial AirPlay volume in dB (-144..0)")
	check := flag.Bool("check", false, "Check prerequisites without opening listeners or audio")
	allowConcurrent := flag.Bool("allow-concurrent", false, "Allow starting next to another AirPlay receiver (not recommended)")
	showVersion := flag.Bool("version", false, "Print build version")
	flag.Parse()

	if *showVersion {
		fmt.Printf("yagpt-station-airplay %s\n", version)
		return
	}
	cfg.OutputDelay = &delay
	cfg.InitialVolumeDB = &volume
	if !*check && !*allowConcurrent {
		if other := findOtherAudioReceiver(); other != "" {
			log.Fatalf("another AirPlay receiver is already running (%s): quasar-bridge v0.6.0+ has built-in AirPlay and uses the same ports (TCP 7000, UDP 319/320). Stop it or use its built-in receiver; pass -allow-concurrent to override", other)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, *check); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg airplay.Config, check bool) error {
	receiver, err := airplay.New(cfg)
	if err != nil {
		return err
	}
	if check {
		res, err := receiver.Check(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("interface=%s ip=%s device=%s data_dir=%s\n", res.Interface, res.IP, res.Device, res.DataDir)
		return nil
	}
	if err := receiver.Start(ctx); err != nil {
		return err
	}
	st := receiver.Status()
	log.Printf("airplay ready: name=%q address=%s", st.Name, st.Address)
	go logPlayback(ctx, receiver)
	err = receiver.Wait(context.Background())
	stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if serr := receiver.Stop(stopCtx); serr != nil && !errors.Is(serr, airplay.ErrStopping) {
		err = errors.Join(err, serr)
	}
	return err
}

func logPlayback(ctx context.Context, receiver *airplay.Receiver) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var previous airplay.Status
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		st := receiver.Status()
		if st.State != previous.State || st.Connected != previous.Connected || st.Playing != previous.Playing {
			log.Printf("airplay state=%s connected=%t playing=%t volume_db=%.1f", st.State, st.Connected, st.Playing, st.VolumeDB)
			previous = st
		}
	}
}
