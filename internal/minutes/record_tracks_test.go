package minutes

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// checkTrackPCM checks both the public WAV headers and the exact channel samples.
func checkTrackPCM(t *testing.T, data []byte, want []int16) {
	t.Helper()
	if len(data) != 44+len(want)*2 || !slices.Equal(data[:44], wavHeader(uint32(2*len(want)))) {
		t.Fatalf("invalid WAV for %d samples: length=%d", len(want), len(data))
	}
	for i, expected := range want {
		if value := int16(binary.LittleEndian.Uint16(data[44+i*2:])); value != expected {
			t.Fatalf("sample %d = %d, want %d", i, value, expected)
		}
	}
}

// TestDualTracksAndLive verifies mute, pause, uneven device buffers, level meters and deletion.
func TestDualTracksAndLive(t *testing.T) {
	samples := make(chan func([]int16, []int16) error, 1)
	var options CaptureOptions
	capture := func(ctx context.Context, opts CaptureOptions, ready chan<- error, push func([]int16, []int16) error) error {
		options = opts
		return fakeCapture(samples)(ctx, opts, ready, push)
	}
	a, err := Open(t.TempDir(), capture, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	m, err := a.createMeeting(newID(), "双路会议", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler(nil, false)
	path := "/api/meetings/" + m.ID
	start := CaptureOptions{SystemAudio: true, MicDevice: "test-mic", SystemDevice: "test-output"}
	call(t, h, "POST", path+"/record/start", start, 200)
	push := <-samples
	if !options.SystemAudio || options.SystemOnly || options.MicDevice != start.MicDevice || options.SystemDevice != start.SystemDevice {
		t.Fatal("selected devices did not reach capture")
	}
	if mic, system := a.recordingTracks(m.ID); mic != "" || system != "" {
		t.Fatal("unfinished audio became available")
	}
	options.warning("测试掉线")
	if a.liveRecording().Warning != "测试掉线" {
		t.Fatal("missing device notification")
	}
	options.warning("")
	var liveMic, liveSystem []int16
	closed := false
	a.mu.Lock()
	a.recording.bindLive(func(mic, system []int16) {
		liveMic = append(liveMic, mic...)
		liveSystem = append(liveSystem, system...)
	}, func() { closed = true })
	a.recording.syncAt = time.Now().Add(-2 * time.Second)
	a.mu.Unlock()
	write := func() {
		t.Helper()
		if err := push([]int16{400, -600}, []int16{1600, 200, 100}); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if view := a.liveRecording(); !view.SystemAudio || view.SystemOnly || view.MicPeak == 0 || view.SystemPeak == 0 || view.Warning != "" {
		t.Fatal(view)
	}
	call(t, h, "POST", path+"/record/pause", nil, 200)
	if micOff, systemOff := options.suspended(); !micOff || !systemOff {
		t.Fatal("pause did not suspend both devices")
	}
	write()
	call(t, h, "POST", path+"/record/resume", nil, 200)
	call(t, h, "POST", path+"/record/mute", nil, 200)
	if micOff, systemOff := options.suspended(); !micOff || systemOff {
		t.Fatal("mic mute did not isolate microphone")
	}
	write()
	if view := a.liveRecording(); !view.MicMuted || view.MicPeak != 0 || view.SystemPeak == 0 {
		t.Fatal(view)
	}
	call(t, h, "POST", path+"/record/unmute", nil, 200)
	if micOff, systemOff := options.suspended(); micOff || systemOff {
		t.Fatal("unmute did not release device gate")
	}
	write()
	call(t, h, "POST", path+"/record/stop", nil, 200)
	call(t, h, "POST", path+"/record/mute", nil, 409)
	mic := []int16{400, -600, 0, 0, 0, 0, 400, -600, 0}
	system := []int16{1600, 200, 100, 1600, 200, 100, 1600, 200, 100}
	if !closed || !slices.Equal(liveMic, mic) || !slices.Equal(liveSystem, system) {
		t.Fatalf("live callback: %v, %v, closed=%t", liveMic, liveSystem, closed)
	}
	if !getMeeting(t, h, path).DualTrack {
		t.Fatal("dual recording was not exposed")
	}
	checkTrackPCM(t, call(t, h, "GET", path+"/audio?track=mic", nil, 200), mic)
	checkTrackPCM(t, call(t, h, "GET", path+"/audio?track=system", nil, 200), system)
	checkTrackPCM(t, call(t, h, "GET", path+"/audio", nil, 200), []int16{1000, -200, 50, 800, 100, 50, 1000, -200, 50})
	call(t, h, "GET", path+"/audio?track=unknown", nil, 404)
	call(t, h, "DELETE", path, nil, 204)
	if files, _ := os.ReadDir(filepath.Join(a.dir, "audio")); len(files) != 0 {
		t.Fatalf("recording left after deletion: %v", files)
	}
}

// TestSelectedSingleTrack ensures disabled sources cannot leak into a file or caption preview.
func TestSelectedSingleTrack(t *testing.T) {
	for _, onlySystem := range []bool{false, true} {
		samples := make(chan func([]int16, []int16) error, 1)
		a, err := Open(t.TempDir(), fakeCapture(samples), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.Close)
		m, err := a.createMeeting(newID(), "单路会议", "", modeMeeting, 0)
		if err != nil {
			t.Fatal(err)
		}
		h := a.Handler(nil, false)
		path := "/api/meetings/" + m.ID
		call(t, h, "POST", path+"/record/start", CaptureOptions{SystemOnly: onlySystem}, 200)
		if onlySystem {
			call(t, h, "POST", path+"/record/mute", nil, 409)
		}
		a.mu.Lock()
		a.recording.bindLive(func(mic, system []int16) {
			if (mic == nil) != onlySystem || (system == nil) == onlySystem {
				t.Errorf("wrong preview source: %v %v", mic, system)
			}
		}, nil)
		a.mu.Unlock()
		push := <-samples
		if err := push([]int16{500}, []int16{-1000}); err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", path+"/record/stop", nil, 200)
		want := []int16{500}
		if onlySystem {
			want = []int16{-1000}
		}
		checkTrackPCM(t, call(t, h, "GET", path+"/audio", nil, 200), want)
		call(t, h, "GET", path+"/audio?track=system", nil, 404)
		if files, _ := os.ReadDir(filepath.Join(a.dir, "audio")); len(files) != 1 {
			t.Fatalf("unexpected single-source files: %v", files)
		}
	}
}

// TestRecoverTrackPair exercises interrupted publication, delete rollback and orphan cleanup.
func TestRecoverTrackPair(t *testing.T) {
	root := t.TempDir()
	a, err := Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	id := newID()
	if _, err := a.createMeeting(id, "异常恢复", "", modeMeeting, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("UPDATE meetings SET recording='paused' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	paths := a.recordingPaths(id)
	a.Close()
	for i, path := range paths {
		values := []byte{2, 0, 4, 0}
		if i != 0 {
			path += ".part"
			values = append(values, 6, 0)
		}
		if err := os.WriteFile(path, append(wavHeader(0), values...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a, err = Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	m, err := a.getMeeting(id)
	if err != nil || !m.DualTrack || m.Recording != "recovered" {
		t.Fatalf("recovery: %v %+v", err, m)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checkTrackPCM(t, data, []int16{2, 4})
	}
	if _, err := a.db.Exec("CREATE TRIGGER fail_delete BEFORE DELETE ON meetings BEGIN SELECT RAISE(ABORT, '模拟失败'); END"); err != nil {
		t.Fatal(err)
	}
	if err := a.deleteRecording(m); err == nil {
		t.Fatal("expected rollback")
	}
	if mic, system := a.recordingTracks(id); mic != paths[1] || system != paths[2] {
		t.Fatalf("tracks were lost after rollback: %q %q", mic, system)
	}
	a.Close()
	if err := os.Rename(paths[1], paths[1]+".delete"); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(root, "audio", newID()+".system.wav.delete")
	if err := os.WriteFile(orphan, []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(root, "audio", newID()+".notes.delete")
	if err := os.WriteFile(unrelated, []byte{0}, 0600); err != nil {
		t.Fatal(err)
	}
	a, err = Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if mic, _ := a.recordingTracks(id); mic == "" {
		t.Fatal("pending delete was not rolled back")
	}
	if _, err := os.Stat(orphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan: %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file: %v", err)
	}
	if err := os.Truncate(paths[2], 46); err != nil {
		t.Fatal(err)
	}
	if mic, system := a.recordingTracks(id); mic != "" || system != "" {
		t.Fatal("incomplete pair was exposed")
	}
}

// TestEmptyDualCapture verifies both startup and zero-sample failures leave a reusable meeting.
func TestEmptyDualCapture(t *testing.T) {
	failing := func(context.Context, CaptureOptions, chan<- error, func([]int16, []int16) error) error {
		return errors.New("无播放设备")
	}
	a, err := Open(t.TempDir(), failing, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	m, err := a.createMeeting(newID(), "空音频", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler(nil, false)
	path := "/api/meetings/" + m.ID
	opts := CaptureOptions{SystemAudio: true}
	call(t, h, "POST", path+"/record/start", opts, 500)
	samples := make(chan func([]int16, []int16) error, 1)
	a.capture = fakeCapture(samples)
	call(t, h, "POST", path+"/record/start", opts, 200)
	call(t, h, "POST", path+"/record/stop", nil, 409)
	if files, _ := os.ReadDir(filepath.Join(a.dir, "audio")); len(files) != 0 {
		t.Fatalf("unexpected staged files: %v", files)
	}
}
