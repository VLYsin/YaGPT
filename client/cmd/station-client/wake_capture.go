package main

import (
	"context"
	"encoding/binary"
	"io"
	"time"
)

const wakeCheckTimeout = 8 * time.Second

type wakeFrame struct {
	at     time.Time
	pcm    [wakeBlockOut]int16
	speech bool
}

// Downmix before buffering: 32 kB/s of mono PCM, not 576 kB/s of 6-channel input.
type wakeMixer struct {
	in                        [wakeBlockIn * 6 * 2]byte
	energy                    [4]uint64
	chosen, candidate, streak int
}

func (m *wakeMixer) read(raw io.Reader) (wakeFrame, error) {
	var frame wakeFrame
	if _, err := io.ReadFull(raw, m.in[:]); err != nil {
		return frame, err
	}
	frame.at = time.Now()
	for ch := 0; ch < 4; ch++ {
		var sum uint64
		for j := 0; j < wakeBlockIn; j++ {
			v := int16(binary.LittleEndian.Uint16(m.in[(j*6+ch)*2:]))
			sum += uint64(int64(v) * int64(v))
		}
		m.energy[ch] = (m.energy[ch]*9 + sum) / 10
	}
	top := m.chosen
	for ch := 0; ch < 4; ch++ {
		if m.energy[ch] > m.energy[top] {
			top = ch
		}
	}
	if top != m.chosen && m.energy[top] > m.energy[m.chosen]+m.energy[m.chosen]/2 {
		if top == m.candidate {
			m.streak++
		} else {
			m.candidate, m.streak = top, 1
		}
		if m.streak >= 10 {
			m.chosen, m.streak = top, 0
		}
	} else {
		m.streak = 0
	}
	var peak int
	var absSum int
	for j := 0; j < wakeBlockOut; j++ {
		var s int32
		for i := 0; i < 3; i++ {
			s += int32(int16(binary.LittleEndian.Uint16(m.in[(j*3+i)*6*2+m.chosen*2:])))
		}
		v := int16(s / 3)
		frame.pcm[j] = v
		a := int(v)
		if a < 0 {
			a = -a
		}
		absSum += a
		if a > peak {
			peak = a
		}
	}
	frame.speech = absSum/wakeBlockOut > 60 && peak > 200
	return frame, nil
}

type wakeRead func() (wakeFrame, error)

// A synchronous network check must not stop draining arecord's small pipe.
// Bound read-ahead to one check. Closing the pipe releases a blocked read
// before the caller waits for arecord. Never mix audio across workers.
func bufferedWake(ctx context.Context, raw io.ReadCloser, read wakeRead) (wakeRead, func()) {
	const capacity = wakeCheckTimeout / (10 * time.Millisecond)
	frames := make(chan wakeFrame, capacity)
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(done)
		defer close(frames)
		for ctx.Err() == nil {
			frame, err := read()
			if err != nil {
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	next := func() (wakeFrame, error) {
		select {
		case frame, ok := <-frames:
			if !ok {
				return wakeFrame{}, io.EOF
			}
			// Discard the whole backlog rather than treating stale room audio
			// as a fresh call after several slow checks.
			if time.Since(frame.at) > wakeCheckTimeout {
				return wakeFrame{}, context.DeadlineExceeded
			}
			return frame, nil
		case <-ctx.Done():
			return wakeFrame{}, ctx.Err()
		}
	}
	stop := func() {
		cancel()
		_ = raw.Close()
		<-done
		for range frames {
		} // release queued PCM on mute, answer or failure
	}
	return next, stop
}
