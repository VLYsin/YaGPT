package main

import (
	"time"
	"yagpt-client/internal/wakediag"
)

func lastWakeStatus(now time.Time) (wakediag.Record, bool) { return wakediag.Read(wakediag.Dir, now) }
