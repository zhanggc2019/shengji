package minutes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhanggc2019/shengji/internal/transcript"
)

// TestTrackEchoMatching keeps short replies, negations, changed amounts and repeated ideas.
func TestTrackEchoMatching(t *testing.T) {
	for _, tc := range []struct {
		mic, remote string
		delay       float64
		echo        bool
	}{
		{"我们今天发布，第二个版本。", "我们今天发布第二个版本", 0.25, true},
		{"我们今天发布第二个版本", "我们今天发布第二个版本", -0.08, true},
		{"我们今天发布第二个版本", "我们今天发布第二个版本", 2, false},
		{"我们今天不发布第二个版本", "我们今天发布第二个版本", 0, false},
		{"我们将预算定为3.2万", "我们将预算定为32万", 0, false},
		{"好的", "好的", 0, false},
	} {
		lines := []Segment{
			{Text: tc.mic, Source: "mic", Start: 5 + tc.delay, End: 8 + tc.delay, Words: []Word{{Text: "词"}}},
			{Text: tc.remote, Source: "system", Start: 5, End: 8},
		}
		mergeTracks(lines)
		if lines[0].Start > lines[1].Start {
			t.Fatal("track order")
		}
		for _, s := range lines {
			if s.Source == "mic" && (s.Echo != tc.echo || s.Text != tc.mic || len(s.Words) != 1) || s.Source == "system" && s.Echo {
				t.Fatalf("echo mark changed text, tokens or channel: %#v", lines)
			}
		}
	}
}

type channelASR struct {
	testAI
	vadPath string
}

// Transcribe identifies the file that was actually supplied to the fake recognizer.
func (f *channelASR) Transcribe(_ context.Context, c Settings, path, _ string) ([]Segment, error) {
	if c.asrProgress != nil {
		c.asrProgress(transcript.Progress{AudioSeconds: 4, ProcessedSeconds: 4})
	}
	if c.asrTrack == "" {
		f.vadPath = c.vadModel
		if c.Diarize || c.speakerModel != "" || strings.Count(filepath.Base(path), ".") != 1 {
			return nil, errors.New("incorrect mixed request")
		}
		return []Segment{{Text: "混音"}}, nil
	}
	if !strings.HasSuffix(path, "."+c.asrTrack+".wav") {
		return nil, errors.New("wrong source track")
	}
	if c.Diarize && filepath.Base(c.speakerModel) != "campplus" {
		return nil, errors.New("CAM++ missing")
	}
	if c.asrTrack == "mic" {
		return []Segment{{Text: "收到", Start: 3, End: 4}}, nil
	}
	return []Segment{{Text: "本周五前提交", Start: 1, End: 2, Speaker: "说话人 2"}}, nil
}

// TestSharedSpeechDetection reuses one verified detector across imports without enabling speaker labels.
func TestSharedSpeechDetection(t *testing.T) {
	speakerFixture(t)
	probe := &channelASR{}
	app, err := Open(t.TempDir(), nil, probe)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	writeLocalModelFixture(t, app.managedModelDir("sensevoice"))
	dir := app.managedModelDir("campplus")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, asset := range localModelSources["campplus"].assets {
		if err := os.WriteFile(filepath.Join(dir, asset.name), []byte(asset.name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := defaultSettings
	config.Diarize = true
	detector := filepath.Join(dir, "silero_vad.onnx")
	for _, name := range []string{"first.wav", "second.wav", "corrupt.wav"} {
		want := detector
		if name == "corrupt.wav" {
			if err := os.WriteFile(detector, []byte("SILERO_VAD.ONNX"), 0600); err != nil {
				t.Fatal(err)
			}
			want = ""
		}
		m := Meeting{Mode: modeTranscript, audio: name}
		_, _, err := app.transcribeMeeting(t.Context(), config, m, "zh")
		if err != nil || probe.vadPath != want || app.modelUsers["campplus"] != 0 {
			t.Fatalf("%s: detector=%q users=%d err=%v", name, probe.vadPath, app.modelUsers["campplus"], err)
		}
	}
}

// TestMeetingTrackSelection verifies the durable job's routing and progress for dual-track recordings.
func TestMeetingTrackSelection(t *testing.T) {
	speakerFixture(t)
	app, err := Open(t.TempDir(), nil, &channelASR{})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	id := newID()
	m, err := app.createMeeting(id, "线上会议", id+".wav", modeMeeting, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range app.recordingPaths(id) {
		if err = os.WriteFile(path, append(wavHeader(8), make([]byte, 8)...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/meetings/" + id
	m, err = app.getMeeting(id)
	if err != nil {
		t.Fatal(err)
	}
	writeLocalModelFixture(t, app.managedModelDir("sensevoice"))
	diarize := map[string]bool{"diarize": true}
	call(t, h, "POST", path+"/jobs/transcription", diarize, 409)
	config := defaultSettings
	var progress []float64
	config.asrProgress = func(p transcript.Progress) { progress = append(progress, p.ProcessedSeconds) }
	segments, _, err := app.transcribeMeeting(t.Context(), config, m, "zh")
	if err != nil || len(segments) != 2 || segments[0].Speaker != "远端" || segments[1].Speaker != "本地" || len(progress) != 2 || progress[0] != 2 || progress[1] != 4 {
		t.Fatalf("dual inference: %+v %v progress=%v", segments, err, progress)
	}
	m.Mode = modeTranscript
	config.Diarize = true
	segments, _, err = app.transcribeMeeting(t.Context(), config, m, "zh")
	if err != nil || len(segments) != 1 || segments[0].Text != "混音" {
		t.Fatalf("plain transcript: %+v, %v", segments, err)
	}
	m.Mode = modeMeeting
	config.ASRProvider = "openai"
	segments, _, err = app.transcribeMeeting(t.Context(), config, m, "zh")
	if err != nil || len(segments) != 1 || segments[0].Text != "混音" {
		t.Fatalf("cloud upload: %+v, %v", segments, err)
	}
	dir := app.managedModelDir("campplus")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, asset := range localModelSources["campplus"].assets {
		if err = os.WriteFile(filepath.Join(dir, asset.name), []byte(asset.name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call(t, h, "POST", path+"/jobs/transcription", diarize, 202)
	m = waitJob(t, h, path, "completed")
	if len(m.Segments) != 2 || m.Segments[0].Speaker != "远端 2" || m.Segments[1].Source != "mic" || m.TranscriptionSource == nil || !strings.Contains(m.TranscriptionSource.Label, "CAM++") {
		t.Fatalf("job did not retain channel and model: %+v", m)
	}
}
