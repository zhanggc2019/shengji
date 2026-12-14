package minutes

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/zhanggc2019/shengji/internal/transcript"
)

type gatedTranscriber struct {
	testAI
	started chan string
	release chan struct{}
}

// Transcribe reports partial progress and waits so the test can inspect the live queue.
func (f *gatedTranscriber) Transcribe(ctx context.Context, config Settings, path, language string) ([]Segment, error) {
	config.asrProgress(transcript.Progress{ProcessedSeconds: 450, AudioSeconds: 1800})
	f.started <- filepath.Base(path)
	select {
	case <-f.release:
		return f.testAI.Transcribe(ctx, config, path, language)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestParallelTranscriptionQueue keeps two of ten jobs active and exposes their progress over WebSocket.
func TestParallelTranscriptionQueue(t *testing.T) {
	old := runtime.GOMAXPROCS(4)
	defer runtime.GOMAXPROCS(old)
	fake := &gatedTranscriber{started: make(chan string, 10), release: make(chan struct{})}
	app, err := Open(t.TempDir(), nil, fake)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	writeLocalModelFixture(t, app.managedModelDir(defaultSettings.ASRModel))
	h := app.Handler(nil, false)
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	ids := make([]string, 10)
	for i := range ids {
		id := newID()
		ids[i] = id
		if _, err := app.createMeeting(id, "批量转录", id+".wav", modeMeeting, 1800); err != nil {
			t.Fatal(err)
		}
		call(t, h, "POST", "/api/meetings/"+id+"/jobs/transcription", nil, 202)
	}
	var queue *transcriptionQueue
	for {
		var event browserEvent
		if err := wsjson.Read(ctx, conn, &event); err != nil {
			t.Fatal(err)
		}
		queue = event.Transcriptions
		if queue != nil && len(queue.Tasks) == 10 && queue.Tasks[0].ProcessedSeconds == 450 && queue.Tasks[1].ProcessedSeconds == 450 {
			break
		}
	}
	if queue.Limit != 2 || queue.Tasks[0].State != "running" || queue.Tasks[1].State != "running" {
		t.Fatalf("unexpected parallel queue: %+v", queue)
	}
	for i, task := range queue.Tasks[2:] {
		if task.MeetingID != ids[i+2] || task.State != "queued" || task.Position != i+1 {
			t.Fatalf("unexpected queued task: %+v", task)
		}
	}
	call(t, h, "POST", "/api/meetings/"+ids[2]+"/jobs/transcription", nil, 409)
	started := make(map[string]bool)
	for range 2 {
		select {
		case name := <-fake.started:
			started[name] = true
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if !started[ids[0]+".wav"] || !started[ids[1]+".wav"] {
		t.Fatalf("workers did not pick the oldest queued jobs: %v", started)
	}
	select {
	case fake.release <- struct{}{}:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case name := <-fake.started:
		if name != ids[2]+".wav" {
			t.Fatalf("next transcription was %s, want %s", name, ids[2]+".wav")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(fake.release)
	for _, id := range ids {
		waitJob(t, h, "/api/meetings/"+id, "completed")
	}
}

// TestTranscriptionEstimate measures from processed audio and leaves unknown progress indeterminate.
func TestTranscriptionEstimate(t *testing.T) {
	runs := transcriptionRuns{active: map[int64]transcriptionRun{1: {started: time.Now().Add(-2 * time.Minute)}}}
	task := transcriptionTask{}
	runs.measure(1, &task)
	if task.ElapsedSeconds < 120 || task.RemainingSeconds != 0 {
		t.Fatalf("unexpected estimate before progress: %+v", task)
	}
	runs.update(1, transcript.Progress{ProcessedSeconds: 450, AudioSeconds: 1800})
	runs.measure(1, &task)
	if task.RemainingSeconds < 360 || task.RemainingSeconds > 365 {
		t.Fatalf("unexpected estimate after one quarter: %+v", task)
	}
}

// TestNativeProgressDiagnostics keeps worker updates separate from the useful failure message.
func TestNativeProgressDiagnostics(t *testing.T) {
	output := strings.NewReader("worker diagnostic\n" + transcript.ProgressPrefix + `{"processed_seconds":25,"audio_seconds":1800}` + "\n" + strings.Repeat("x", 1<<17))
	var actual transcript.Progress
	diagnostics := readLocalASRDiagnostics(output, func(progress transcript.Progress) { actual = progress })
	if actual.ProcessedSeconds != 25 || actual.AudioSeconds != 1800 || diagnostics != "worker diagnostic\n" {
		t.Fatalf("unexpected worker output: %+v %q", actual, diagnostics)
	}
	if output.Len() != 0 {
		t.Fatalf("worker diagnostics were not drained: %d bytes remain", output.Len())
	}
}
