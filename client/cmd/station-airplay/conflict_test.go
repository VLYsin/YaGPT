package main

import "testing"

func TestIsReceiverInvocation(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"/data/opt/quasar-bridge/app/quasar-bridge"}, true},
		{[]string{"/data/opt/bin/station-airplay"}, true},
		{[]string{"yagpt-station-airplay", "-check"}, true},
		{[]string{"/data/opt/bin/yagpt-station"}, false},
		{[]string{"sh", "-c", "quasar-bridge"}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := isReceiverInvocation(tc.args); got != tc.want {
			t.Fatalf("isReceiverInvocation(%v)=%v, want %v", tc.args, got, tc.want)
		}
	}
}
