package main

// wakeSegment keeps a fixed pre-roll. Waiting for speech does not allocate
// one slice every 10 ms or retain earlier utterances.
type wakeSegment struct {
	pre           [wakePreRoll][wakeBlockOut]int16
	next, count   int
	pcm           []int16
	voiced, quiet int
	splitAt       int // voiced frames before the first substantial internal break
}

// Ignore names first heard over 1.2 s after speech onset. Pre-roll is
// independent of speech duration and must not penalize short wake words.
func (s *wakeSegment) inNameWindow() bool {
	return len(s.pcm)-s.count*wakeBlockOut <= 120*wakeBlockOut
}

// A bare timer keyword should be a short utterance, not a match anywhere
// in a conversation. Count internal pauses, but not pre-roll or end silence.
func (s *wakeSegment) shortCommand() bool {
	// Do not take a classifier hit in the second word of a phrase (e.g.
	// a missed name followed by "pause") as a standalone timer request.
	return len(s.pcm)/wakeBlockOut-s.count-s.quiet <= 130 &&
		(s.splitAt == 0 || s.voiced-s.splitAt < 20)
}

// A 50 ms word boundary may span just four whole quiet blocks. If so,
// count the quiet edges of the adjacent speech blocks at sample precision.
func (s *wakeSegment) wordBreak(next []int16) bool {
	if s.quiet != 4 {
		return s.quiet >= 5
	}
	end := len(s.pcm) - 4*wakeBlockOut
	if end < wakeBlockOut || len(next) != wakeBlockOut {
		return false
	}
	prev := s.pcm[end-wakeBlockOut : end]
	last, first := len(prev)-1, 0
	for last >= 0 && prev[last] >= -200 && prev[last] <= 200 {
		last--
	}
	for first < len(next) && next[first] >= -200 && next[first] <= 200 {
		first++
	}
	return last >= 0 && first < len(next) && first > last
}

func (s *wakeSegment) reset() {
	clear(s.pcm)
	s.pcm = s.pcm[:0]
	s.voiced, s.quiet, s.count, s.next, s.splitAt = 0, 0, 0, 0, 0
}

// add returns only the newly appended samples, including the pre-roll once.
// Callers can feed a streaming detector without repeating old audio.
func (s *wakeSegment) add(block []int16, speech, question bool) ([]int16, bool) {
	start := len(s.pcm)
	if s.voiced == 0 {
		if !speech {
			copy(s.pre[s.next][:], block)
			s.next = (s.next + 1) % wakePreRoll
			s.count = min(s.count+1, wakePreRoll)
			return nil, false
		}
		for i := 0; i < s.count; i++ {
			pos := (s.next + wakePreRoll - s.count + i) % wakePreRoll
			s.pcm = append(s.pcm, s.pre[pos][:]...)
		}
	}
	if speech && s.splitAt == 0 && s.voiced >= 20 && s.wordBreak(block) {
		s.splitAt = s.voiced
	}
	s.pcm = append(s.pcm, block...)
	if speech {
		s.voiced++
		s.quiet = 0
	} else {
		s.quiet++
	}
	if question {
		return s.pcm[start:], s.quiet >= 45 || len(s.pcm) >= wakeMaxFu
	}
	return s.pcm[start:], s.quiet >= wakeSilence || len(s.pcm) >= wakeMaxUtt
}
