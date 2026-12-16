package minutes

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zhanggc2019/shengji/internal/asrmodel"
)

// writeLocalModelFixture provides the files needed by the test recognizer.
func writeLocalModelFixture(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{localModelFile, localTokensFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestManagedLocalModelDownload covers a failed download, progress during a retry and reuse after reopening.
func TestManagedLocalModelDownload(t *testing.T) {
	// These tiny tar.bz2 fixtures match the upstream archive layout, including unrelated entries.
	const paraformer = "QlpoOTFBWSZTWSOIsb0AAMP9gcuACABAAffAAQjvr95AAADICDAAuNGAGTTQZDBDTEaMDSmjQG1GQAAANAikmlG1HqYRvUTxEBm1Gmlcy9sIYyIBcvJBTbuOrD6DSlNre3KJAMBn/duEsJ7NZbxbhC5gVxy5TV5FrvwPeZFAlJgt3+bjqwsHYSamLUmWRP4OpmVof5XTCp7EoMJ6alr4iUYWFOqHn3qyjDgMGUIQSQjYvmMSDEtZo6r7DcfKIeBdyRThQkCOIsb0"
	const qwen3 = "QlpoOTFBWSZTWf8ez8AAAcffg8qAQAH/yANkAAD/u7/QEAbACAgIMAF4ADDQ00ANAAaAAGQ0GGhpoAaAA0AAMhoCqmSamQ0U9MSNqaNP1JmoPTUA3qnl0j79aRrGYgXWi61LCdAKaNm3dEzu6CRiFt7hgww3Co1BSAapEU+Yg48OKp5+MR5ckQ9JiKbC9VeqQYDGhwQKNgmQoyyZZMssBRr7u6deulPdFbZcq1svhafAVvjInTQlWL9I0sLWtdXUI1XfEuHBkqqPNI/BzejLejm8e+5cVrYxHgg0i1tToNB+R1eazFmMBtdWxB1bDmSMBJuFyDsKQgQpiXkmhTtcTaOZLUpiliLz+Z555zGfePYN5TMSS1odj1JWH+NpvUQ9vdERERC4cTtHqNq9oSs5MxZS85B4g/4u5IpwoSH+PZ+A"
	t.Run("paraformer", func(t *testing.T) { checkArchiveDownload(t, "paraformer", paraformer, 2) })
	t.Run(asrmodel.Qwen3, func(t *testing.T) { checkArchiveDownload(t, asrmodel.Qwen3, qwen3, 4) })
}

// checkArchiveDownload exercises each archive through the managed model API.
func checkArchiveDownload(t *testing.T, family, packed string, expectedEntries int) {
	t.Helper()
	archive, err := base64.RawStdEncoding.DecodeString(packed)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	half := len(archive) / 2
	served := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			// The first response is interrupted after returning a partial archive.
			w.Write(archive[:half])
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
		w.Write(archive[:half])
		w.(http.Flusher).Flush()
		select {
		case <-served:
			w.Write(archive[half:])
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	previous := localModelSources[family]
	source := previous
	source.archives = []string{server.URL}
	if source.archiveDigest != "" {
		source.archiveDigest = fmt.Sprintf("%x", sha256.Sum256(archive))
	}
	localModelSources[family] = source
	defer func() { localModelSources[family] = previous }()

	root := t.TempDir()
	app, err := Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	endpoint := "/api/asr/models/" + family
	const settingsEndpoint = "/api/settings"
	directory := filepath.Join(root, "models", family)
	status := func(handler http.Handler, method string) localModelStatus {
		t.Helper()
		var model localModelStatus
		if err := json.Unmarshal(call(t, handler, method, endpoint, nil, 200), &model); err != nil {
			t.Fatal(err)
		}
		return model
	}
	waitFor := func(state string, received int64) {
		t.Helper()
		for range 200 {
			if model := status(h, "GET"); model.State == state && model.Directory == directory && model.Received == received {
				if state == "downloading" && (model.Stage != "archive" || model.Total != int64(len(archive))) {
					t.Fatalf("incorrect download progress: %+v", model)
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("model did not reach %s: %+v", state, status(h, "GET"))
	}
	config := defaultSettings
	config.ASRModel = family
	call(t, h, "PUT", settingsEndpoint, config, 200)
	if got := status(h, "GET"); got.State != "missing" || got.Directory != directory {
		t.Fatal(got)
	}
	status(h, "POST")
	waitFor("failed", 0)
	if hasLocalModel(family, directory) {
		t.Fatal("partial model was published")
	}
	for range 2 {
		if got := status(h, "POST"); got.State != "downloading" {
			t.Fatal(got)
		}
	}
	waitFor("downloading", int64(half))
	call(t, h, "DELETE", endpoint, nil, 409)
	close(served)
	waitFor("ready", 0)
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != expectedEntries {
		t.Fatalf("unexpected model files: %v %v", entries, err)
	}
	app.Close()
	app, err = Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h = app.Handler(nil, false)
	if got := status(h, "POST"); got.State != "ready" || got.Directory != directory || requests.Load() != 2 {
		t.Fatalf("installed model was downloaded again: %+v, %d requests", got, requests.Load())
	}
	var settings struct {
		ASRModelReady bool `json:"asr_model_ready"`
	}
	if err = json.Unmarshal(call(t, h, "GET", settingsEndpoint, nil, 200), &settings); err != nil || !settings.ASRModelReady {
		t.Fatalf("installed model unavailable after reopening: %+v %v", settings, err)
	}
	if !status(h, "GET").CanUninstall {
		t.Fatal("installed package should support removal")
	}
	call(t, h, "DELETE", endpoint, nil, 204)
	if _, err = os.Stat(directory); !os.IsNotExist(err) || status(h, "GET").State != "missing" {
		t.Fatalf("package still present after removal: %v", err)
	}
	if err = json.Unmarshal(call(t, h, "GET", settingsEndpoint, nil, 200), &settings); err != nil || settings.ASRModelReady {
		t.Fatal("removed model is still available in settings")
	}
}

// TestUninstallModelBoundaries keeps other packages, optional files and external directories intact.
func TestUninstallModelBoundaries(t *testing.T) {
	a, err := Open(t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, true)
	const model, endpoint = "sensevoice", "/api/asr/models/sensevoice"
	managed, other, external := a.managedModelDir(model), a.managedModelDir("paraformer"), t.TempDir()
	writeLocalModelFixture(t, external)
	config := defaultSettings
	config.ASRModelDir = external
	call(t, h, "PUT", "/api/settings", config, 200)
	call(t, h, "DELETE", endpoint, nil, 409)
	call(t, h, "DELETE", "/api/asr/models/unknown", nil, 404)
	writeLocalModelFixture(t, managed)
	writeLocalModelFixture(t, other)
	vad := filepath.Join(managed, "silero_vad.onnx")
	if err = os.WriteFile(vad, []byte("optional"), 0600); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("DELETE", "http://127.0.0.1"+endpoint, nil)
	req.RemoteAddr = "192.168.1.11:5555"
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	if resp.Code != 403 {
		t.Fatalf("remote removal returned %d", resp.Code)
	}
	a.modelUsers[model]++
	call(t, h, "DELETE", endpoint, nil, 409)
	a.modelUsers[model]--
	m, err := a.createMeeting(newID(), "正在转录", "test.wav", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("INSERT INTO jobs(meeting_id,kind,state,config) VALUES(?,'transcription','running',?)", m.ID, `{"asr_provider":"sherpa","asr_model":"sensevoice"}`); err != nil {
		t.Fatal(err)
	}
	call(t, h, "DELETE", endpoint, nil, 409)
	if _, err = a.db.Exec("UPDATE jobs SET state='completed' WHERE meeting_id=?", m.ID); err != nil {
		t.Fatal(err)
	}
	call(t, h, "DELETE", endpoint, nil, 204)
	for _, file := range []string{localModelFile, localTokensFile} {
		if _, err = os.Stat(filepath.Join(managed, file)); !os.IsNotExist(err) {
			t.Fatalf("%s was not removed: %v", file, err)
		}
	}
	if _, err = os.Stat(vad); err != nil || !hasLocalModel("paraformer", other) || !hasLocalModel(model, external) {
		t.Fatal("unrelated files removed")
	}
}
