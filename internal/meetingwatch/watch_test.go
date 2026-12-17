package meetingwatch

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestCallLifecycle exercises a short access, a real call, a reconnect, and a second call.
func TestCallLifecycle(t *testing.T) {
	var calls detector
	base := time.Unix(100, 0)
	for _, step := range []struct {
		sec        int
		apps       []string
		phase, app string
	}{
		{0, nil, "", ""},
		{1, []string{"Teams"}, "", ""},
		{4, []string{"飞书"}, "", ""},
		{8, []string{"飞书", "Zoom"}, "", ""},
		{9, []string{"Zoom", "飞书"}, "start", "飞书"},
		{10, []string{"飞书"}, "", ""},
		{12, nil, "cancel", "飞书"},
		{41, nil, "", ""},
		{42, []string{"飞书"}, "", ""},
		{60, []string{"Zoom", "飞书"}, "", ""},
		{65, []string{"Zoom"}, "", ""},
		{70, nil, "cancel", "Zoom"},
		{99, nil, "", ""},
		{100, nil, "end", "Zoom"},
		{160, nil, "", ""},
		{180, []string{"腾讯会议"}, "cancel", "腾讯会议"},
		{184, []string{"腾讯会议"}, "", ""},
		{185, []string{"腾讯会议"}, "start", "腾讯会议"},
		{3600, []string{"腾讯会议"}, "", ""},
	} {
		now := base.Add(time.Duration(step.sec) * time.Second)
		if got := calls.observe(now, step.apps, nil); got != (Event{Phase: step.phase, App: step.app}) {
			t.Errorf("at %ds got %+v, want %s %s", step.sec, got, step.phase, step.app)
		}
	}
}

// TestReadFailure rejects false transitions during outages and repeated error notifications.
func TestReadFailure(t *testing.T) {
	var calls detector
	failure := errors.New("private path")
	mic := []string{"钉钉"}
	for _, step := range []struct {
		sec   int64
		apps  []string
		err   error
		phase string
	}{
		{1, mic, nil, ""},
		{4, nil, failure, "error"},
		{5, nil, failure, ""},
		{7, mic, nil, ""},
		{12, mic, nil, "start"},
		{13, nil, nil, "cancel"},
		{43, nil, failure, "error"},
		{73, nil, nil, "cancel"},
		{102, nil, nil, ""},
		{103, nil, nil, "end"},
	} {
		got := calls.observe(time.Unix(step.sec, 0), step.apps, step.err)
		if got.Phase != step.phase || got.Error == failure.Error() || (step.phase == "error" && got.Error == "") {
			t.Errorf("at %ds got %+v, want %s", step.sec, got, step.phase)
		}
	}
}

// TestCancellation skips both reads before startup and reports after a concurrent opt-out.
func TestCancellation(t *testing.T) {
	for _, alreadyCancelled := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		if alreadyCancelled {
			cancel()
		}
		reads := 0
		Run(ctx, func() ([]string, error) {
			reads++
			cancel()
			return nil, errors.New("read interrupted")
		}, func(event Event) {
			t.Fatalf("unexpected late event: %+v", event)
		})
		cancel()
		if (reads == 0) != alreadyCancelled {
			t.Errorf("already cancelled %v, got %d reads", alreadyCancelled, reads)
		}
	}
}
