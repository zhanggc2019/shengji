package minutes

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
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

// TestManagedLocalModelDownload covers a failed download, a retry and reuse after reopening the library.
func TestManagedLocalModelDownload(t *testing.T) {
	// A bzip2 tar with a nested model and vocabulary, plus one unrelated entry.
	const packed = "QlpoOTFBWSZTWSOIsb0AAMP9gcuACABAAffAAQjvr95AAADICDAAuNGAGTTQZDBDTEaMDSmjQG1GQAAANAikmlG1HqYRvUTxEBm1Gmlcy9sIYyIBcvJBTbuOrD6DSlNre3KJAMBn/duEsJ7NZbxbhC5gVxy5TV5FrvwPeZFAlJgt3+bjqwsHYSamLUmWRP4OpmVof5XTCp7EoMJ6alr4iUYWFOqHn3qyjDgMGUIQSQjYvmMSDEtZo6r7DcfKIeBdyRThQkCOIsb0"
	archive, err := base64.RawStdEncoding.DecodeString(packed)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	served := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			// The first response is interrupted after returning a partial archive.
			w.Write(archive[:len(archive)/2])
			return
		}
		select {
		case <-served:
			w.Write(archive)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	previous := localModelSources["paraformer"]
	localModelSources["paraformer"] = localModelSource{archives: []string{server.URL}}
	defer func() { localModelSources["paraformer"] = previous }()

	root := t.TempDir()
	app, err := Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h := app.Handler(nil, false)
	const endpoint = "/api/asr/models/paraformer"
	const settingsEndpoint = "/api/settings"
	directory := filepath.Join(root, "models", "paraformer")
	status := func(handler http.Handler, method string) localModelStatus {
		t.Helper()
		var model localModelStatus
		if err := json.Unmarshal(call(t, handler, method, endpoint, nil, 200), &model); err != nil {
			t.Fatal(err)
		}
		return model
	}
	waitFor := func(state string) {
		t.Helper()
		for range 200 {
			if model := status(h, "GET"); model.State == state && model.Directory == directory {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("model did not reach %s: %+v", state, status(h, "GET"))
	}
	config := defaultSettings
	config.ASRModel = "paraformer"
	call(t, h, "PUT", settingsEndpoint, config, 200)
	if got := status(h, "GET"); got.State != "missing" || got.Directory != directory {
		t.Fatal(got)
	}
	status(h, "POST")
	waitFor("failed")
	if hasLocalModel(directory) {
		t.Fatal("partial model was published")
	}
	for range 2 {
		if got := status(h, "POST"); got.State != "downloading" {
			t.Fatal(got)
		}
	}
	close(served)
	waitFor("ready")
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 2 {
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
}
