package minutes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// archiveFixture uses synthetic PCM and an in-process decoder without microphone or network access.
func archiveFixture(t *testing.T, root, id, action, mode string, ai AI) (*App, func([]int16, []int16) error) {
	t.Helper()
	samples := make(chan func([]int16, []int16) error, 1)
	app, err := Open(root, fakeCapture(samples), ai)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	app.openDecoder = func(context.Context, string) (captionDecoder, func(), error) {
		return func(p []int16) (string, error) {
			if len(p) == sampleRate*3/2 {
				return "进行中", nil
			}
			return "最后一句", nil
		}, func() {}, nil
	}
	writeLocalModelFixture(t, app.managedModelDir("sensevoice"))
	cfg := defaultSettings
	cfg.AfterRecording = action
	if err = app.saveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err = app.createMeeting(id, "测试录音", "", mode, 0); err != nil {
		t.Fatal(err)
	}
	call(t, app.Handler(nil, false), "POST", "/api/meetings/"+id+"/record/start", map[string]bool{"live": true, "system_audio": true}, 200)
	return app, <-samples
}

// voicedPCM returns a sustained test utterance with no trailing silence.
func voicedPCM(count int) []int16 {
	samples := make([]int16, count)
	for i := range samples {
		samples[i] = 1000
	}
	return samples
}

// awaitPartial confirms that a revision reached SQLite before either stopping or crashing.
func awaitPartial(t *testing.T, app *App, id string) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		var n int
		if err := app.db.QueryRow("SELECT COUNT(*) FROM live_lines WHERE meeting_id=? AND partial=1", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("live draft was not durable before stop")
}

// TestLiveArchiveAndTray verifies partial replacement, dual-track tails, marks, ownership and cleanup.
func TestLiveArchiveAndTray(t *testing.T) {
	id := newID()
	app, push := archiveFixture(t, t.TempDir(), id, "", modeMeeting, &testAI{})
	path := "/api/meetings/" + id
	h := app.Handler(nil, false)
	if err := push(voicedPCM(2*sampleRate), nil); err != nil {
		t.Fatal(err)
	}
	awaitPartial(t, app, id)
	if b := call(t, h, "GET", path+"/live-draft", nil, 200); !bytes.Contains(b, []byte("进行中")) {
		t.Fatalf("draft missing: %s", b)
	}
	if err := app.ControlRecorder(id, "pause"); err != nil {
		t.Fatal(err)
	}
	if err := push(nil, voicedPCM(sampleRate)); err != nil {
		t.Fatal(err)
	}
	if err := app.ControlRecorder(id, "mark"); err != nil {
		t.Fatal(err)
	}
	if err := app.ControlRecorder(id, "resume"); err != nil {
		t.Fatal(err)
	}
	if err := push(nil, voicedPCM(sampleRate/2)); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(app.ControlRecorder(newID(), "stop"), errRecordState) {
		t.Fatal("stale menu stopped another meeting")
	}
	if err := app.ControlRecorder(id, "stop"); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(app.ControlRecorder(id, "stop"), errRecordState) {
		t.Fatal("duplicate stop")
	}
	m := getMeeting(t, h, path)
	if !m.DualTrack || len(m.Jobs) != 0 || len(m.Segments) != 2 || m.LiveCount != 2 || m.LiveIncomplete || m.Duration != 2.5 || len(m.Marks) != 1 || m.Marks[0].Seconds != 2 {
		t.Fatalf("bad saved meeting: %+v", m)
	}
	if first, last := m.Segments[0], m.Segments[1]; first.Text != "最后一句" || first.Start != 0 || first.End != 2 || last.Source != "system" || last.Start != 1.8 || last.End != 2.5 {
		t.Fatalf("bad sample clock: %+v", m.Segments)
	}
	cfg := defaultSettings
	cfg.AfterRecording = "summary"
	if err := app.saveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", path+"/jobs/transcription", nil, 202)
	m = waitJob(t, h, path, "completed")
	if len(m.Jobs) != 1 || m.Segments[0].Text != "发布计划" || m.LiveCount != 2 {
		t.Fatalf("manual job started a chain: %+v", m)
	}
	if b := call(t, h, "GET", path+"/live-draft", nil, 200); !bytes.Contains(b, []byte("最后一句")) {
		t.Fatalf("missing archive: %s", b)
	}
	call(t, h, "DELETE", path, nil, 204)
	var count int
	if err := app.db.QueryRow("SELECT COUNT(*) FROM live_lines").Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphan draft %d %v", count, err)
	}
}

// TestLiveCrashRecovery runs a second process that exits without closing the capture or database.
func TestLiveCrashRecovery(t *testing.T) {
	const id = "abcd0000000000000000000000000000"
	if root := os.Getenv("SHENGJI_TEST_CRASH_DIR"); root != "" {
		app, push := archiveFixture(t, root, id, "summary", modeMeeting, &testAI{})
		if err := push(voicedPCM(2*sampleRate), nil); err != nil {
			t.Fatal(err)
		}
		awaitPartial(t, app, id)
		if err := app.ControlRecorder(id, "pause"); err != nil {
			t.Fatal(err)
		}
		if err := app.saveSettings(defaultSettings); err != nil {
			t.Fatal(err)
		}
		os.Exit(42)
	}
	root := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLiveCrashRecovery$")
	cmd.Env = append(os.Environ(), "SHENGJI_TEST_CRASH_DIR="+root)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 42 {
		t.Fatalf("crash setup: %s %v", out, err)
	}
	for i := 0; i < 2; i++ {
		app, err := Open(root, nil, &testAI{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(app.Close)
		h := app.Handler(nil, false)
		path := "/api/meetings/" + id
		m := waitJob(t, h, path, "completed")
		if !m.HasAudio || m.Duration != 2 || !m.DualTrack || m.Recording != "recovered" || !m.LiveIncomplete || m.LiveCount != 1 || len(m.Jobs) != 2 || m.Jobs[0].Kind != "summary" || m.Summary == "" {
			t.Fatalf("restart %d: %+v", i, m)
		}
		var lines []Segment
		if err = json.Unmarshal(call(t, h, "GET", path+"/live-draft", nil, 200), &lines); err != nil || len(lines) != 1 || lines[0].Text != "进行中" {
			t.Fatalf("lost crash draft: %v %v", lines, err)
		}
		app.Close()
	}
}

// TestPostMeetingProcessing covers the failure path, opt-in levels, and transcript-only mode.
func TestPostMeetingProcessing(t *testing.T) {
	for _, tc := range []struct {
		mode, plan           string
		failASR, failSummary bool
		jobs                 int
	}{
		{modeMeeting, "summary", true, false, 1},
		{modeMeeting, "summary", false, true, 2},
		{modeTranscript, "summary", false, false, 1},
		{modeMeeting, "transcribe", false, false, 1},
	} {
		id := newID()
		ai := &testAI{}
		ai.failASR.Store(tc.failASR)
		ai.failSummary.Store(tc.failSummary)
		app, push := archiveFixture(t, t.TempDir(), id, tc.plan, tc.mode, ai)
		if err := push(voicedPCM(sampleRate), nil); err != nil {
			t.Fatal(err)
		}
		if err := app.ControlRecorder(id, "stop"); err != nil {
			t.Fatal(err)
		}
		state := "completed"
		if tc.failASR || tc.failSummary {
			state = "failed"
		}
		m := waitJob(t, app.Handler(nil, false), "/api/meetings/"+id, state)
		if len(m.Jobs) != tc.jobs || m.Summary != "" || len(m.Segments) == 0 || (m.Segments[0].Text == "最后一句") != tc.failASR || m.LiveCount != 1 {
			t.Fatalf("processing plan %+v: %+v", tc, m)
		}
		app.Close()
	}
}

// TestCancelAndRestore stops in-flight ASR and restores edited speakers and the prior summary after a retry.
func TestCancelAndRestore(t *testing.T) {
	id := newID()
	ai := &gatedTranscriber{started: make(chan string, 8), release: make(chan struct{})}
	app, push := archiveFixture(t, t.TempDir(), id, "summary", modeMeeting, ai)
	path := "/api/meetings/" + id
	h := app.Handler(nil, false)
	if err := push(voicedPCM(sampleRate), nil); err != nil {
		t.Fatal(err)
	}
	if err := app.ControlRecorder(id, "stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ai.started:
	case <-time.After(3 * time.Second):
		t.Fatal("transcriber not started")
	}
	m := getMeeting(t, h, path)
	job := m.Jobs[0]
	cancelPath := path + "/jobs/" + strconv.FormatInt(job.ID, 10)
	call(t, h, "DELETE", cancelPath, nil, 204)
	call(t, h, "DELETE", cancelPath, nil, 409)
	close(ai.release)
	// Simulate a provider ignoring cancellation and returning a late success.
	if err := app.commitJob(job, []Segment{{Text: "过期结果"}}, ""); err != nil {
		t.Fatal(err)
	}
	m = getMeeting(t, h, path)
	if m.Jobs[0].State != "cancelled" || len(m.Jobs) != 1 || m.Segments[0].Text != "最后一句" {
		t.Fatalf("cancelled result applied: %+v", m)
	}
	call(t, h, "PATCH", path+"/segments/0", map[string]string{"speaker": "王老师", "text": "已校对"}, 200)
	call(t, h, "POST", path+"/jobs/summary", nil, 202)
	before := waitJob(t, h, path, "completed")
	call(t, h, "POST", path+"/jobs/transcription", nil, 202)
	m = waitJob(t, h, path, "completed")
	if m.RestoreJob == 0 || m.Summary != "" || m.TranscriptionSource == nil {
		t.Fatalf("no restore point: %+v", m)
	}
	restorePath := path + "/restore-transcript/" + strconv.FormatInt(m.RestoreJob, 10)
	call(t, h, "POST", restorePath, nil, 204)
	call(t, h, "POST", restorePath, nil, 409)
	m = getMeeting(t, h, path)
	if m.Summary != before.Summary || m.Summary == "" || m.Segments[0].Speaker != "王老师" || m.Segments[0].Text != "已校对" || m.TranscriptionSource != nil || m.RestoreJob != 0 {
		t.Fatalf("failed restore: %+v", m)
	}
}

// TestCaptionGap preserves wall positions even when the decoder queue drops an entire interval.
func TestCaptionGap(t *testing.T) {
	session := liveSession{ctx: context.Background(), frames: make(chan captionFrame, 2)}
	session.frames <- captionFrame{mic: voicedPCM(sampleRate)}
	session.frames <- captionFrame{mic: voicedPCM(sampleRate), offset: 3 * sampleRate}
	close(session.frames)
	var lines []captionLine
	err := session.run(func([]int16) (string, error) { return "测试", nil }, func(line captionLine) { lines = append(lines, line) })
	if err != nil || len(lines) != 2 || lines[0].end != sampleRate || lines[1].start != 3*sampleRate {
		t.Fatalf("timeline collapsed: %+v %v", lines, err)
	}
}
