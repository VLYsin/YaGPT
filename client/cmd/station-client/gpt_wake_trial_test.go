package main

import "testing"

func TestGPTWakeEvent(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{{`{"t":"gee pee tee"}`, true}, {`{"t":"GPT"}`, false}, {`{"t":"gee pee"}`, false}, {`{"t":"gee pee tee please"}`, false}, {`{"t":""}`, false}, {`not json`, false}} {
		if got := isGPTWakeEvent([]byte(c.s)); got != c.want {
			t.Fatalf("%s: %v", c.s, got)
		}
	}
}
