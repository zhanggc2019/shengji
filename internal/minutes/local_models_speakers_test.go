package minutes

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

// speakerFixture replaces only the known CAM++ assets with tiny files of the same names.
func speakerFixture(t *testing.T) {
	t.Helper()
	original := localModelSources["campplus"]
	source := original
	source.assets = append([]modelAsset(nil), source.assets...)
	for i, asset := range source.assets {
		source.assets[i].size = int64(len(asset.name))
		source.assets[i].digest = fmt.Sprintf("%x", sha256.Sum256([]byte(asset.name)))
	}
	localModelSources["campplus"] = source
	t.Cleanup(func() { localModelSources["campplus"] = original })
}

// TestSpeakerPackage verifies digest rejection, retry, install isolation and in-use removal protection.
func TestSpeakerPackage(t *testing.T) {
	speakerFixture(t)
	var corrupt atomic.Bool
	corrupt.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if corrupt.Load() && name == "silero_vad.onnx" {
			name = strings.ToUpper(name)
		}
		_, _ = io.WriteString(w, name)
	}))
	defer server.Close()
	assets := localModelSources["campplus"].assets
	for i := range assets {
		assets[i].urls = []string{server.URL + "/" + assets[i].name}
	}
	a, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, false)
	const endpoint = "/api/asr/models/campplus"
	config := defaultSettings
	config.ASRModel = "campplus"
	call(t, h, "PUT", "/api/settings", config, 400)
	waitFor := func(want string) localModelStatus {
		t.Helper()
		var status localModelStatus
		for range 200 {
			status = localModelStatus{}
			if err = json.Unmarshal(call(t, h, "GET", endpoint, nil, 200), &status); err != nil {
				t.Fatal(err)
			}
			if status.State == want {
				return status
			}
			time.Sleep(time.Millisecond * 10)
		}
		t.Fatalf("wanted %s, got %+v", want, status)
		return status
	}
	call(t, h, "POST", endpoint, nil, 200)
	if failed := waitFor("failed"); failed.CanUninstall {
		t.Fatal("corrupt file published")
	}
	corrupt.Store(false)
	call(t, h, "POST", endpoint, nil, 200)
	ready := waitFor("ready")
	if !ready.CanUninstall || !hasLocalModel("campplus", ready.Directory) {
		t.Fatal(ready)
	}
	if err = localModelSources["campplus"].verifyAssets(ready.Directory); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(ready.Directory, assets[0].name), []byte(strings.ToUpper(assets[0].name)), 0600); err != nil {
		t.Fatal(err)
	}
	if err = localModelSources["campplus"].verifyAssets(ready.Directory); err == nil {
		t.Fatal("changed model was allowed to run")
	}
	other := filepath.Join(ready.Directory, "notes.txt")
	if err = os.WriteFile(other, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := a.createMeeting(newID(), "测试", "test.wav", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("INSERT INTO jobs(meeting_id,kind,state,config) VALUES(?,'transcription','running',?)", m.ID, `{"asr_provider":"sherpa","asr_model":"sensevoice","diarize":true}`); err != nil {
		t.Fatal(err)
	}
	call(t, h, "DELETE", endpoint, nil, 409)
	if _, err = a.db.Exec("UPDATE jobs SET state='completed' WHERE meeting_id=?", m.ID); err != nil {
		t.Fatal(err)
	}
	config = defaultSettings
	config.Diarize = true
	if err = a.saveSettings(config); err != nil {
		t.Fatal(err)
	}
	call(t, h, "DELETE", endpoint, nil, 204)
	if saved, err := a.settings(); err != nil || saved.Diarize || saved.ASRModel != config.ASRModel {
		t.Fatalf("unexpected default after uninstall %+v %v", saved, err)
	}
	waitFor("missing")
	files, err := os.ReadDir(ready.Directory)
	if err != nil || len(files) != 1 || files[0].Name() != "notes.txt" {
		t.Fatalf("wrong files left: %+v %v", files, err)
	}
}
