package minutes

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestQuickLive verifies startup, setup failures and repeated shortcuts without using audio hardware.
func TestQuickLive(t *testing.T) {
	const endpoint = "/api/audio/live"
	worker := filepath.Join(t.TempDir(), "fixture.exe")
	unavailable := func(context.Context, CaptureOptions, chan<- error, func([]int16, []int16) error) error {
		return errors.New("麦克风不可用")
	}
	app, err := Open(t.TempDir(), unavailable, &HTTPAI{NativeASR: worker})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	opts := CaptureOptions{SystemAudio: true}
	call(t, h, "POST", endpoint, opts, 501)
	// A placeholder lets preflight succeed while the decoder itself cannot run.
	if err := os.WriteFile(worker, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if body := call(t, h, "POST", endpoint, opts, 409); !bytes.Contains(body, []byte("sensevoice_required")) {
		t.Fatalf("missing setup action: %s", body)
	}
	writeLocalModelFixture(t, app.managedModelDir("sensevoice"))
	call(t, h, "POST", endpoint, opts, 500)
	if list, err := app.listMeetings("", "", 50, 0); err != nil || len(list) != 0 {
		t.Fatalf("unsuccessful quick start left a record: %+v %v", list, err)
	}
	samples := make(chan func([]int16, []int16) error, 1)
	app.capture = fakeCapture(samples)
	started := call(t, h, "POST", endpoint, opts, 201)
	view := app.liveRecording()
	live := app.live.Load()
	if !view.SystemAudio || view.SystemOnly || live == nil || live.MeetingID != view.MeetingID || !bytes.Contains(started, []byte(view.MeetingID)) {
		t.Fatalf("missing live session: %s %+v %+v", started, view, live)
	}
	if err := (<-samples)(make([]int16, sampleRate), make([]int16, sampleRate)); err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + view.MeetingID
	call(t, h, "POST", path+"/record/pause", nil, 200)
	repeated := call(t, h, "POST", endpoint, CaptureOptions{}, 200)
	if !bytes.Equal(started, repeated) || app.liveRecording().State != "paused" {
		t.Fatalf("repeated shortcut changed recording: %s", repeated)
	}
	call(t, h, "POST", path+"/record/stop", nil, 200)
	m := getMeeting(t, h, path)
	if !m.HasAudio || !m.DualTrack || m.Mode != modeMeeting || !strings.HasPrefix(m.Title, "实时转录") {
		t.Fatalf("unexpected saved recording: %+v", m)
	}
}

// TestMeetingMarks verifies that pauses, playback marks and meeting changes use the correct clock.
func TestMeetingMarks(t *testing.T) {
	samples := make(chan func([]int16, []int16) error, 1)
	app, err := Open(t.TempDir(), fakeCapture(samples), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	m, err := app.createMeeting(newID(), "双路录音", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + m.ID
	call(t, h, "POST", path+"/marks", nil, 409)
	call(t, h, "POST", path+"/record/start", map[string]bool{"system_audio": true, "live": true}, 200)
	if live := app.live.Load(); live == nil || live.State != "error" {
		t.Fatal("missing captions model should leave recorder running with an explanation")
	}
	push := <-samples
	voice := make([]int16, sampleRate)
	voice[0] = 123
	if err := push(voice, nil); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", path+"/record/pause", nil, 200)
	if err := push(voice, nil); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", path+"/marks", map[string]any{"seconds": 99}, 201)
	call(t, h, "POST", path+"/record/resume", nil, 200)
	if err := push(nil, voice); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", path+"/record/stop", nil, 200)
	if app.live.Load() != nil {
		t.Fatal("live text survived end of capture")
	}
	call(t, h, "POST", path+"/marks", map[string]float64{"seconds": 0.4}, 201)
	call(t, h, "POST", path+"/marks", map[string]float64{"seconds": 3}, 409)
	m = getMeeting(t, h, path)
	if !m.DualTrack || len(m.Marks) != 2 || m.Marks[0].Seconds != 0.4 || m.Marks[1].Seconds != 1 {
		t.Fatalf("incorrect markers: %+v", m.Marks)
	}
	for source, first := range map[string]uint16{"system": 0, "mic": 123} {
		data := call(t, h, "GET", path+"/audio?track="+source, nil, 200)
		if binary.LittleEndian.Uint16(data[44:]) != first {
			t.Fatalf("wrong playback source %s", source)
		}
	}
	call(t, h, "GET", path+"/audio?track=unknown", nil, 404)
	call(t, h, "PATCH", path+"/marks/"+m.Marks[0].ID, map[string]string{"note": "交付日期"}, 204)
	call(t, h, "DELETE", path+"/marks/"+m.Marks[1].ID, nil, 204)
	if marks := getMeeting(t, h, path).Marks; len(marks) != 1 || marks[0].Note != "交付日期" {
		t.Fatalf("edited markers: %+v", marks)
	}
	call(t, h, "DELETE", path, nil, 204)
	var count int
	if err := app.db.QueryRow("SELECT COUNT(*) FROM recording_marks").Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphan marks: %d %v", count, err)
	}
}

// TestEchoAndSpeakerUndo protects hidden echoes, manual identity merges, and previous minutes.
func TestEchoAndSpeakerUndo(t *testing.T) {
	a, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, false)
	m, err := a.createMeeting(newID(), "周会", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + m.ID
	lines := []Segment{{Text: "测试通过", Speaker: "远端 1", Source: "system"}, {Text: "重复文本", Speaker: "本地", Source: "mic", Echo: true}, {Text: "发布", Speaker: "远端 1", Source: "system"}}
	raw, _ := json.Marshal(lines)
	if _, err := a.db.Exec("UPDATE meetings SET segments=?,summary='已有纪要' WHERE id=?", string(raw), m.ID); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(call(t, h, "GET", path+"/export?part=transcript&format=md", nil, 200), []byte("重复文本")) {
		t.Fatal("echo leaked into export")
	}
	call(t, h, "PATCH", path+"/segments/0", map[string]any{"speaker": "小王", "rename_speaker": true}, 200)
	m = getMeeting(t, h, path)
	if !m.CanUndoEdit || m.Segments[2].Speaker != "小王" || m.Segments[1].Speaker != "本地" || m.Summary != "已有纪要" {
		t.Fatalf("rename %+v", m)
	}
	call(t, h, "POST", path+"/undo-edit", nil, 200)
	call(t, h, "POST", path+"/undo-edit", nil, 409)
	call(t, h, "PATCH", path+"/segments/1", map[string]bool{"restore_echo": true}, 200)
	m = getMeeting(t, h, path)
	if m.Segments[2].Speaker != "远端 1" || m.Segments[1].Echo || m.Segments[1].Source != "mic" {
		t.Fatalf("restored %+v", m)
	}
	call(t, h, "POST", path+"/undo-edit", nil, 200)
	if !getMeeting(t, h, path).Segments[1].Echo {
		t.Fatal("echo restoration not reversible")
	}
}

// TestSummaryTemplates checks bounded CRUD, job snapshots and echo exclusion in chunks and final merge.
func TestSummaryTemplates(t *testing.T) {
	const prompt = "按负责人整理讨论结论"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Messages) != 1 {
			t.Errorf("bad request %v", err)
			w.WriteHeader(400)
			return
		}
		request := payload.Messages[0].Content
		if !strings.Contains(request, prompt) || strings.Contains(request, "被折叠的文本") {
			t.Error("incorrect template or echo handling")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": "已安排"}})
	}))
	defer server.Close()
	app, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	config := defaultSettings
	config.LLMURL = server.URL
	call(t, h, "PUT", "/api/settings", config, 200)
	call(t, h, "PATCH", "/api/settings/meeting-watch", map[string]bool{"enabled": true}, 204)
	if saved, err := app.settings(); err != nil || !saved.MeetingWatch || saved.LLMURL != server.URL {
		t.Fatalf("watch setting changed provider %v", err)
	}
	m, err := app.createMeeting(newID(), "模板", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]Segment{{Text: "被折叠的文本", Echo: true}, {Text: strings.Repeat("交付", chunkRunes)}})
	if _, err := app.db.Exec("UPDATE meetings SET segments=? WHERE id=?", string(raw), m.ID); err != nil {
		t.Fatal(err)
	}
	const templates = "/api/summary/templates"
	var saved summaryTemplate
	body := map[string]string{"name": "个人周报", "prompt": prompt}
	if err := json.Unmarshal(call(t, h, "POST", templates, body, 200), &saved); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", templates, body, 409)
	call(t, h, "POST", templates, map[string]string{"name": "空白"}, 400)
	call(t, h, "DELETE", templates+"/general", nil, 404)
	call(t, h, "PUT", templates+"/weekly", body, 409)
	if !bytes.Contains(call(t, h, "GET", templates, nil, 200), []byte(prompt)) {
		t.Fatal("custom template missing")
	}
	path := "/api/meetings/" + m.ID
	call(t, h, "POST", path+"/jobs/summary", map[string]string{"template": "missing"}, 400)
	call(t, h, "POST", path+"/jobs/summary", map[string]string{"template": saved.ID}, 202)
	body["prompt"] = "完全不同的要求"
	call(t, h, "PUT", templates+"/"+saved.ID, body, 200)
	call(t, h, "DELETE", templates+"/"+saved.ID, nil, 204)
	if m := waitJob(t, h, path, "completed"); m.Summary != "已安排" {
		t.Fatalf("missing summary %q", m.Summary)
	}
	var snapshot string
	if err := app.db.QueryRow("SELECT config FROM jobs WHERE meeting_id=?", m.ID).Scan(&snapshot); err != nil || !strings.Contains(snapshot, prompt) {
		t.Fatalf("snapshot not retained %v", err)
	}
}

// TestCaptionWindows verifies draft replacement, silence gating and bounded recorder backpressure.
func TestCaptionWindows(t *testing.T) {
	voice := make([]int16, 2*sampleRate)
	for i := range voice {
		voice[i] = 1000
	}
	s := liveSession{ctx: context.Background(), frames: make(chan captionFrame, 1)}
	s.feed(voice, nil)
	s.feed(nil, voice)
	voice[0] = 0
	frame := <-s.frames
	if !s.skipped.Load() || frame.mic[0] == 0 {
		t.Fatal("caption queue did not isolate the recorder")
	}
	lane := captionLane{source: "mic"}
	var output []captionLine
	decode := func(pcm []int16) (string, error) {
		var buf bytes.Buffer
		result, err := requestCaption(&buf, json.NewDecoder(strings.NewReader("\" 测试 \"")), pcm)
		if int(binary.LittleEndian.Uint32(buf.Bytes())) != len(pcm) || buf.Len() != 4+2*len(pcm) {
			t.Fatal("incorrect PCM framing")
		}
		return result, err
	}
	publish := func(line captionLine) { output = append(output, line) }
	for _, part := range [][]int16{make([]int16, sampleRate), frame.mic, make([]int16, sampleRate)} {
		if err := lane.add(part, true, decode, publish); err != nil {
			t.Fatal(err)
		}
	}
	if len(output) != 2 || !output[0].Draft || output[1].Draft || output[1].Text != "测试" || output[1].Source != "mic" {
		t.Fatalf("unexpected live result %+v", output)
	}
}
