package minutes

import (
	"errors"
	"slices"
	"testing"
	"time"
)

type mockCaptureStream struct {
	audioEndpoint
	dropped bool
	closed  bool
}

// close tracks release of unplugged endpoints without using a real microphone.
func (s *mockCaptureStream) close() {
	s.closed = true
}

// drain simulates WASAPI notifying the reader that a device was removed.
func (s *mockCaptureStream) drain(_, _ int64) error {
	if s.dropped {
		return errors.New("已拔出")
	}
	return nil
}

// TestReconnectSelectedDevice verifies gap filling and avoids switching to a different microphone.
func TestReconnectSelectedDevice(t *testing.T) {
	now := time.Now()
	var input *mockCaptureStream
	attempts := 0
	lane := &captureLane{
		selected: "fixed", samples: make([]int16, 4),
		defaultID: func() (string, error) { t.Fatal("switched away from selected input"); return "", nil },
		open: func(id string) (captureStream, error) {
			if id != "fixed" {
				t.Fatalf("unexpected endpoint %q", id)
			}
			attempts++
			if attempts == 2 {
				return nil, errors.New("尚未接回")
			}
			input = &mockCaptureStream{}
			input.packets = []pcmPacket{{start: 0, samples: []int16{5, 6, 7, 8}}}
			return input, nil
		},
	}
	if err := lane.connect(now); err != nil {
		t.Fatal(err)
	}
	defer lane.close()
	if got := lane.block(0); !slices.Equal(got, []int16{5, 6, 7, 8}) {
		t.Fatal(got)
	}
	input.dropped = true
	if lane.drain(0, 0, now, false, false) || !input.closed {
		t.Fatal("device loss was missed")
	}
	if got := lane.block(4); !slices.Equal(got, []int16{0, 0, 0, 0}) {
		t.Fatalf("stale samples: %v", got)
	}
	if lane.drain(0, 0, now.Add(200*time.Millisecond), false, false) || attempts != 1 {
		t.Fatal("retry was not throttled")
	}
	if lane.drain(0, 0, now.Add(time.Second), false, false) || attempts != 2 {
		t.Fatal("failed reconnect did not leave a gap")
	}
	if !lane.drain(0, 0, now.Add(2*time.Second), false, false) || attempts != 3 {
		t.Fatal("reconnect failed")
	}
	if !lane.drain(0, 0, now.Add(2*time.Second), false, true) || !input.closed || lane.stream != nil {
		t.Fatal("mute did not release the device")
	}
	if got := lane.block(0); !slices.Equal(got, []int16{0, 0, 0, 0}) {
		t.Fatalf("muted source leaked its jitter buffer: %v", got)
	}
	if !lane.drain(0, 0, now.Add(2100*time.Millisecond), false, false) || attempts != 4 {
		t.Fatal("unmute did not reopen the selected device")
	}
}

// TestFollowDefaultAudio verifies seamless default selection and the shared time base after a switch.
func TestFollowDefaultAudio(t *testing.T) {
	now := time.Now()
	activeID := "speakers"
	var sources []*mockCaptureStream
	lane := &captureLane{
		samples:   make([]int16, 4),
		defaultID: func() (string, error) { return activeID, nil },
		open: func(id string) (captureStream, error) {
			if id != activeID {
				t.Fatalf("wrong output %q", id)
			}
			src := &mockCaptureStream{}
			src.packets = []pcmPacket{{start: 5, samples: []int16{4, 5, 6, 7, 8}}}
			sources = append(sources, src)
			return src, nil
		},
	}
	if err := lane.connect(now); err != nil {
		t.Fatal(err)
	}
	defer lane.close()
	if !lane.drain(0, 0, now.Add(time.Second), false, false) || len(sources) != 1 {
		t.Fatal("unchanged endpoint was reopened")
	}
	activeID = "headphones"
	if !lane.drain(0, 0, now.Add(2*time.Second), false, false) || len(sources) != 2 || !sources[0].closed {
		t.Fatal("did not follow the new default")
	}
	if got := lane.block(4); !slices.Equal(got, []int16{0, 4, 5, 6}) {
		t.Fatal(got)
	}
	if got := lane.block(8); !slices.Equal(got, []int16{7, 8, 0, 0}) {
		t.Fatal(got)
	}
	var disabled *captureLane
	if !disabled.drain(0, 0, now, false, false) || disabled.block(0) != nil {
		t.Fatal("a disabled lane was treated as disconnected")
	}
	if reconnectWarning(false, false) == "" || reconnectWarning(false, true) == reconnectWarning(true, false) || reconnectWarning(true, true) != "" {
		t.Fatal("incorrect reconnect status")
	}
}
