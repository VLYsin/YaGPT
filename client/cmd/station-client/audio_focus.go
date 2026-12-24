package main

import "sort"

// Single audio focus order inside the station client. Alarms use the shared
// audio lock directly; the job runner uses these priorities so a queued voice
// request is handled before queued music and a voice turn can stop owned music.
const (
	focusPriorityLow     = 10
	focusPriorityNotice  = 30
	focusPrioritySpotify = 40
	focusPriorityMusic   = 50
	focusPriorityVoice   = 80
	focusPriorityAlarm   = 100
)

func operationFocusPriority(op string) int {
	switch op {
	case "say", "listen", "dialog":
		return focusPriorityVoice
	case "radio_play", "soundcloud_play", "media_play", "playback_resume":
		return focusPriorityMusic
	case "spotify_start", "spotify_stop":
		return focusPrioritySpotify
	case "status", "volume_get", "volume_set", "volume_up", "volume_down", "playback_pause", "playback_stop":
		return focusPriorityLow
	default:
		return focusPriorityLow
	}
}

// Stable so jobs with equal priority keep the server order.
func sortJobsByPriority(jobs []stationJob) {
	sort.SliceStable(jobs, func(i, j int) bool {
		return operationFocusPriority(jobs[i].Operation) > operationFocusPriority(jobs[j].Operation)
	})
}
