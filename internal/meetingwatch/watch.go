// Package meetingwatch suggests meeting transitions without starting or stopping recordings.
package meetingwatch

import (
	"context"
	"slices"
	"time"
)

const (
	startDelay = 5 * time.Second
	endGrace   = 30 * time.Second
)

// Event contains only a known product name. Paths and microphone timestamps stay local.
type Event struct {
	Phase string `json:"phase"`
	App   string `json:"app,omitempty"`
	Error string `json:"error,omitempty"`
}

type detector struct {
	candidate string
	since     time.Time
	active    string
	idleSince time.Time
	ended     bool
	failed    bool
}

// observe treats concurrent meeting apps as one call until all have released their mics.
func (d *detector) observe(now time.Time, apps []string, err error) Event {
	if err != nil {
		// Failed reads cannot count as evidence that a call started or ended.
		d.candidate, d.idleSince = "", time.Time{}
		if !d.failed {
			d.failed = true
			return Event{Phase: "error", Error: "暂时无法读取 Windows 麦克风使用状态，会议提醒将在恢复后继续。"}
		}
		return Event{}
	}
	d.failed = false
	if len(apps) == 0 {
		d.candidate = ""
		if d.active == "" {
			return Event{}
		}
		if d.idleSince.IsZero() {
			d.idleSince = now
			// Remove an unanswered start suggestion as soon as the app releases its mic.
			return Event{Phase: "cancel", App: d.active}
		}
		if now.Sub(d.idleSince) >= endGrace {
			app := d.active
			*d = detector{ended: true}
			return Event{Phase: "end", App: app}
		}
		return Event{}
	}
	if d.active != "" {
		d.idleSince = time.Time{}
		if !slices.Contains(apps, d.active) {
			d.active = apps[0]
		}
		return Event{}
	}
	if !slices.Contains(apps, d.candidate) {
		d.candidate, d.since = apps[0], now
	}
	if d.ended {
		d.ended = false
		return Event{Phase: "cancel", App: d.candidate}
	}
	if now.Sub(d.since) >= startDelay {
		d.active, d.candidate = d.candidate, ""
		return Event{Phase: "start", App: d.active}
	}
	return Event{}
}

// Run polls only during an enabled desktop session. Cancellation discards in-flight reads.
func Run(ctx context.Context, read func() ([]string, error), publish func(Event)) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var calls detector
	for ctx.Err() == nil {
		apps, err := read()
		if event := calls.observe(time.Now(), apps, err); event.Phase != "" && ctx.Err() == nil {
			publish(event)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
