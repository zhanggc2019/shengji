//go:build windows && sherpa_integration

package minutes

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNativeLiveCaptions exercises a single resident subprocess across multiple preview requests.
func TestNativeLiveCaptions(t *testing.T) {
	wav := os.Getenv("SHENGJI_CAMPPLUS_WAV")
	dir := os.Getenv("SHENGJI_SENSEVOICE_DIR")
	worker := os.Getenv("SHENGJI_OFFLINE_WORKER")
	if wav == "" || dir == "" || worker == "" {
		t.Skip("provide a synthetic 16 kHz fixture, SenseVoice and the offline worker")
	}
	raw, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	offset := bytes.Index(raw, []byte("data")) + 8
	if offset < 44 || len(raw)-offset < 8*sampleRate {
		t.Fatal("need four seconds of speech")
	}
	pcm := make([]int16, sampleRate*4)
	if err := binary.Read(bytes.NewReader(raw[offset:]), binary.LittleEndian, pcm); err != nil {
		t.Fatal(err)
	}
	app := &App{ai: &HTTPAI{NativeASR: worker}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	decode, closeWorker, err := app.liveDecoder(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer closeWorker()
	for _, length := range []int{sampleRate * 2, len(pcm)} {
		text, err := decode(pcm[:length])
		if err != nil || text == "" {
			t.Fatalf("empty preview for %d samples: %v", length, err)
		}
	}
}

// TestNativeMeetingSpeakers uses an opt-in alternating-speaker fixture as both remote sound and mic leakage.
func TestNativeMeetingSpeakers(t *testing.T) {
	speakerPath, wav := os.Getenv("SHENGJI_CAMPPLUS_DIR"), os.Getenv("SHENGJI_CAMPPLUS_WAV")
	if speakerPath == "" || wav == "" {
		t.Skip("set SHENGJI_CAMPPLUS_DIR and SHENGJI_CAMPPLUS_WAV to a package and a two-speaker 16k PCM fixture")
	}
	raw, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	offset := bytes.Index(raw, []byte("data")) + 8
	if offset < 44 || offset >= len(raw) || binary.LittleEndian.Uint32(raw[24:]) != sampleRate || binary.LittleEndian.Uint16(raw[22:]) != 1 || binary.LittleEndian.Uint16(raw[34:]) != 16 {
		t.Fatal("expected a 16 kHz mono PCM16 WAV")
	}
	pcm := make([]int16, (len(raw)-offset)/2)
	if err = binary.Read(bytes.NewReader(raw[offset:]), binary.LittleEndian, pcm); err != nil {
		t.Fatal(err)
	}
	samples := make(chan func([]int16, []int16) error, 1)
	a, err := Open(t.TempDir(), fakeCapture(samples), &HTTPAI{NativeASR: os.Getenv("SHENGJI_OFFLINE_WORKER")})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	dir := a.managedModelDir("campplus")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, asset := range speakerAssets {
		data, err := os.ReadFile(filepath.Join(speakerPath, asset.name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, asset.name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	config := defaultSettings
	config.ASRModelDir = os.Getenv("SHENGJI_SENSEVOICE_DIR")
	h := a.Handler(nil, false)
	call(t, h, "PUT", "/api/settings", config, 200)
	m, err := a.createMeeting(newID(), "双路识别与回声", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/meetings/" + m.ID
	call(t, h, "POST", path+"/record/start", CaptureOptions{SystemAudio: true}, 200)
	push := <-samples
	if err = push(pcm, pcm); err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", path+"/record/stop", nil, 200)
	call(t, h, "POST", path+"/jobs/transcription", map[string]any{"language": "zh", "diarize": true}, 202)
	m = waitJobWithin(t, h, path, "completed", 3*time.Minute)
	remote := map[string]bool{}
	echo, local := 0, 0
	for _, line := range m.Segments {
		switch line.Source {
		case "mic":
			local++
			if line.Echo {
				echo++
			}
		case "system":
			if strings.HasPrefix(line.Speaker, "远端 ") {
				remote[line.Speaker] = true
			}
		}
	}
	t.Logf("segments=%d local=%d remoteSpeakers=%d echoes=%d", len(m.Segments), local, len(remote), echo)
	if local < 1 || len(remote) < 2 || echo < 1 {
		t.Fatal("missing channel, voice or echo labels")
	}
}
