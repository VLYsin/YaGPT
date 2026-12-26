package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"yagpt-client/internal/spotter"
)

// This command never loads station credentials, opens the microphone or dials Core.
func runWakeTest(args []string, out io.Writer) error {
	f := flag.NewFlagSet("wake-test", flag.ContinueOnError)
	model := f.String("model", "", "path to the bundled wake-custom/model.tflite")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *model == "" || f.NArg() == 0 {
		return errors.New("usage: wake-test -model MODEL FILE.wav ...")
	}
	detector, err := spotter.Load(*model)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	for i, path := range f.Args() {
		if err = scoreWakeWAV(detector, path); err != nil {
			return fmt.Errorf("input %d: %w", i+1, err)
		}
		if err = encoder.Encode(detector.Result()); err != nil {
			return err
		}
	}
	return nil
}

func scoreWakeWAV(detector *spotter.Detector, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := bounded(f, maxInput)
	if err != nil || !validWAV(raw, true) {
		return errors.New("expected mono PCM16 16 kHz WAV, 0.1–20 seconds")
	}
	detector.Reset()
	// validWAV checked each chunk, including odd-sized padding.
	for off := 12; off+8 <= len(raw); {
		n := int(binary.LittleEndian.Uint32(raw[off+4:]))
		if string(raw[off:off+4]) == "data" {
			data := raw[off+8 : off+8+n]
			var mono [wakeBlockOut]int16
			for len(data) > 0 {
				count := min(len(data)/2, len(mono))
				for j := 0; j < count; j++ {
					mono[j] = int16(binary.LittleEndian.Uint16(data[2*j:]))
				}
				detector.Push(mono[:count])
				data = data[count*2:]
			}
			return nil
		}
		off += 8 + n + n%2
	}
	return errors.New("missing audio")
}
