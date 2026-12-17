package minutes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// openPreview uses real loopback HTTP to exercise progressive flushes and client cancellation.
func openPreview(t *testing.T, server *httptest.Server) *http.Response {
	t.Helper()
	client := &http.Client{Transport: server.Client().Transport, Timeout: 5 * time.Second}
	body := strings.NewReader(`{"system_audio":true,"mic_device":"test-mic","system_device":"test-speaker"}`)
	resp, err := client.Post(server.URL+"/api/audio/check", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-ndjson" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("preview response: %d %v", resp.StatusCode, resp.Header)
	}
	return resp
}

// assertNoPreviewFiles verifies the preview neither writes audio nor creates a library item.
func assertNoPreviewFiles(t *testing.T, a *App) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(a.dir, "audio"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("preview wrote files: %v (%v)", entries, err)
	}
	var count int
	if err := a.db.QueryRow("SELECT COUNT(*) FROM meetings").Scan(&count); err != nil || count != 0 {
		t.Fatalf("preview created %d meetings: %v", count, err)
	}
	if v := a.liveRecording(); v.State != "idle" {
		t.Fatalf("preview started a recording: %v", v)
	}
}

// TestAudioPreviewLevels checks per-window peaks, warnings, no PCM disclosure and client disconnect.
func TestAudioPreviewLevels(t *testing.T) {
	done := make(chan struct{})
	clearWarning := make(chan struct{})
	capture := func(ctx context.Context, opts CaptureOptions, ready chan<- error, push func([]int16, []int16) error) error {
		defer close(done)
		deadline, bounded := ctx.Deadline()
		if !bounded || time.Until(deadline) > 30*time.Second || opts.MicDevice != "test-mic" || opts.SystemDevice != "test-speaker" || !opts.SystemAudio {
			return errors.New("unexpected preview options")
		}
		opts.warning("正在重连")
		if err := push([]int16{-16384, 5}, []int16{8192, -1}); err != nil {
			return err
		}
		if err := push([]int16{30}, []int16{-40}); err != nil {
			return err
		}
		ready <- nil
		select {
		case <-clearWarning:
			opts.warning("")
			<-ctx.Done()
		case <-ctx.Done():
		}
		return nil
	}
	a, err := Open(t.TempDir(), capture, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	server := httptest.NewServer(a.Handler(nil, false))
	t.Cleanup(server.Close)
	response := openPreview(t, server)
	decoder := json.NewDecoder(response.Body)
	var level map[string]any
	if err := decoder.Decode(&level); err != nil {
		t.Fatal(err)
	}
	if len(level) != 3 || level["mic"] != 0.5 || level["system"] != 0.25 || level["warning"] != "正在重连" {
		t.Fatalf("unexpected level: %v", level)
	}
	assertNoPreviewFiles(t, a)
	close(clearWarning)
	for {
		level = nil
		if err := decoder.Decode(&level); err != nil {
			t.Fatal(err)
		}
		if _, stillWarning := level["warning"]; !stillWarning {
			break
		}
	}
	if len(level) != 2 || level["mic"] != float64(0) || level["system"] != float64(0) {
		t.Fatalf("stale preview peak: %v", level)
	}
	response.Body.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("client disconnect did not release devices")
	}
	server.Close()
	if a.preview != nil {
		t.Fatal("closed client retained preview ownership")
	}
	assertNoPreviewFiles(t, a)
}

// TestPreviewYieldsToCapture checks serial device ownership across previews, recording and app exit.
func TestPreviewYieldsToCapture(t *testing.T) {
	var active, starts atomic.Int32
	capture := func(ctx context.Context, _ CaptureOptions, ready chan<- error, push func([]int16, []int16) error) error {
		defer active.Add(-1)
		if active.Add(1) != 1 {
			return errors.New("overlapping capture")
		}
		starts.Add(1)
		ready <- nil
		if err := push([]int16{11}, []int16{40}); err != nil {
			return err
		}
		<-ctx.Done()
		return nil
	}
	a, err := Open(t.TempDir(), capture, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, false)
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	first := openPreview(t, server)
	second := openPreview(t, server)
	if _, err := io.Copy(io.Discard, first.Body); err != nil {
		t.Fatal(err)
	}
	assertNoPreviewFiles(t, a)
	m, err := a.createMeeting(newID(), "准备录音", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + m.ID
	call(t, h, "POST", path+"/record/start", CaptureOptions{}, 200)
	if _, err := io.Copy(io.Discard, second.Body); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", "/api/audio/check", CaptureOptions{}, 409)
	if active.Load() != 1 || starts.Load() != 3 {
		t.Fatalf("active=%d starts=%d", active.Load(), starts.Load())
	}
	call(t, h, "POST", path+"/record/stop", nil, 200)
	checkTrackPCM(t, call(t, h, "GET", path+"/audio", nil, 200), []int16{11})
	last := openPreview(t, server)
	a.Close()
	if _, err := io.Copy(io.Discard, last.Body); err != nil {
		t.Fatal(err)
	}
	if active.Load() != 0 || starts.Load() != 4 {
		t.Fatalf("active=%d starts=%d", active.Load(), starts.Load())
	}
	call(t, h, "POST", "/api/audio/check", CaptureOptions{}, 409)
}

// TestAudioPreviewFailure rejects non-local requests before opening the device and reports startup errors.
func TestAudioPreviewFailure(t *testing.T) {
	var attempts atomic.Int32
	capture := func(_ context.Context, _ CaptureOptions, ready chan<- error, _ func([]int16, []int16) error) error {
		if attempts.Add(1) == 2 {
			ready <- errors.New("测试麦克风不可用")
			return nil
		}
		return errors.New("测试麦克风不可用")
	}
	a, err := Open(t.TempDir(), capture, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, true)
	for _, test := range []struct{ method, path string }{{"GET", "/api/audio/devices"}, {"POST", "/api/audio/check"}} {
		req := httptest.NewRequest(test.method, "http://192.168.1.5"+test.path, strings.NewReader("{}"))
		req.RemoteAddr = "192.168.1.6:56432"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != 403 {
			t.Fatalf("LAN request returned %d", res.Code)
		}
	}
	call(t, h, "POST", "/api/audio/check", map[string]bool{"unexpected": true}, 400)
	for n := int32(1); n <= 2; n++ {
		data := call(t, h, "POST", "/api/audio/check", CaptureOptions{}, 200)
		var status struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(data, &status); err != nil || status.Error != "测试麦克风不可用" || attempts.Load() != n {
			t.Fatalf("unexpected preview failure: %q (%v)", data, err)
		}
		if a.preview != nil {
			t.Fatal("failed preview retained device ownership")
		}
	}
	assertNoPreviewFiles(t, a)
}
