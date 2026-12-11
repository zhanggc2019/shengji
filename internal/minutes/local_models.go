package minutes

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	localModelFile   = "model.int8.onnx"
	localTokensFile  = "tokens.txt"
	maxModelDownload = 512 << 20
	maxModelArchive  = 2 << 30
)

type localModelSource struct {
	model, tokens string
	archives      []string
}

const senseVoiceRepo = "https://www.modelscope.cn/api/v1/models/WEAAEW/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/repo"
const paraformerArchive = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-paraformer-zh-2023-09-14.tar.bz2"

var localModelSources = map[string]localModelSource{
	"sensevoice": {
		model:  senseVoiceRepo + "?Revision=860e3f03644fb4d979bfd93c4ef345c93c0feaf8&FilePath=model.int8.onnx",
		tokens: senseVoiceRepo + "?Revision=6652fb804909a130d070d533690dd578e983784d&FilePath=tokens.txt",
	},
	"paraformer": {archives: []string{paraformerArchive, "https://gh-proxy.com/" + paraformerArchive}},
}

type localModelStatus struct {
	Directory string `json:"directory"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
}

// managedModelDir locates each model under the persistent library directory.
func (a *App) managedModelDir(model string) string {
	return filepath.Join(a.dir, "models", model)
}

// hasLocalModel checks that both the recognizer and its vocabulary are present.
func hasLocalModel(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	return modelFilePresent(dir, localTokensFile) &&
		(modelFilePresent(dir, localModelFile) || modelFilePresent(dir, "model.onnx"))
}

// modelFilePresent excludes directories and empty files left by interrupted copies.
func modelFilePresent(dir, name string) bool {
	file, err := os.Stat(filepath.Join(dir, name))
	return err == nil && file.Mode().IsRegular() && file.Size() > 0
}

// resolveLocalModelDir prefers the fixed directory and reuses a configured package from earlier versions.
func (a *App) resolveLocalModelDir(model string, config Settings) string {
	if _, ok := localModelSources[model]; !ok {
		return ""
	}
	if dir := a.managedModelDir(model); hasLocalModel(dir) {
		return dir
	}
	if config.ASRProvider == "sherpa" && config.ASRModel == model && hasLocalModel(config.ASRModelDir) {
		return config.ASRModelDir
	}
	return ""
}

// serveLocalModel reports availability and starts a download for a known model on request.
func (a *App) serveLocalModel(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("model")
	source, ok := localModelSources[model]
	if !ok {
		fail(w, http.StatusNotFound, "未知的本机转录模型")
		return
	}
	config, err := a.settings()
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.modelMu.Lock()
	defer a.modelMu.Unlock()
	status := a.modelDownloads[model]
	status.Directory = a.managedModelDir(model)
	if status.State != "downloading" {
		if dir := a.resolveLocalModelDir(model, config); dir != "" {
			status = localModelStatus{Directory: dir, State: "ready"}
		} else if r.Method == http.MethodPost && a.ctx.Err() == nil {
			status = localModelStatus{Directory: status.Directory, State: "downloading"}
			a.modelDownloads[model] = status
			a.modelWorkers.Add(1)
			go a.downloadLocalModel(model, status.Directory, source)
		} else if status.State == "" {
			status.State = "missing"
		}
	}
	respond(w, http.StatusOK, status)
}

// downloadLocalModel finishes in the background even if the settings dialog closes.
func (a *App) downloadLocalModel(model, dir string, source localModelSource) {
	defer a.modelWorkers.Done()
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Minute)
	defer cancel()
	err := installLocalModel(ctx, dir, source)
	a.modelMu.Lock()
	defer a.modelMu.Unlock()
	delete(a.modelDownloads, model)
	if err != nil && a.ctx.Err() == nil {
		log.Printf("安装本机转录模型 %s 失败: %v", model, err)
		a.modelDownloads[model] = localModelStatus{State: "failed", Error: "下载或安装失败，请检查网络和磁盘空间后重试。"}
	}
	a.notify()
}

// installLocalModel stages all required files before publishing them to the persistent model directory.
func installLocalModel(ctx context.Context, dir string, source localModelSource) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".model-download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if len(source.archives) != 0 {
		for _, address := range source.archives {
			err = fetchModel(ctx, address, func(body io.Reader) error { return extractModelArchive(stage, body) })
			if err == nil || ctx.Err() != nil {
				break
			}
		}
	} else {
		err = fetchModel(ctx, source.model, func(body io.Reader) error { return writeModelFile(stage, localModelFile, body) })
		if err == nil {
			err = fetchModel(ctx, source.tokens, func(body io.Reader) error { return writeModelFile(stage, localTokensFile, body) })
		}
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return os.Rename(stage, dir)
	} else if err != nil {
		return err
	}
	// Keep optional files, such as a user-supplied VAD model, when repairing a package.
	files := []string{localModelFile, localTokensFile}
	if modelFilePresent(dir, localTokensFile) {
		// Install the missing asset last so the model stays unavailable until the repair completes.
		files[0], files[1] = files[1], files[0]
	}
	for _, name := range files {
		if err = os.Rename(filepath.Join(stage, name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// fetchModel streams a bounded response from the built-in download source.
func fetchModel(ctx context.Context, address string, consume func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return fmt.Errorf("模型下载响应无效: %s", resp.Status)
	}
	if resp.ContentLength > maxModelDownload {
		return errors.New("模型下载超过大小限制")
	}
	return consume(io.LimitReader(resp.Body, maxModelDownload+1))
}

// extractModelArchive copies only the expected model files to predetermined local names.
func extractModelArchive(dir string, body io.Reader) error {
	decoded := &io.LimitedReader{R: bzip2.NewReader(body), N: maxModelArchive + 1}
	archive := tar.NewReader(decoded)
	var modelFound, tokensFound bool
	for {
		entry, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := path.Base(entry.Name)
		if entry.Typeflag != tar.TypeReg || (name != localModelFile && name != localTokensFile) {
			continue
		}
		if err := writeModelFile(dir, name, archive); err != nil {
			return err
		}
		modelFound = modelFound || name == localModelFile
		tokensFound = tokensFound || name == localTokensFile
	}
	if _, err := io.Copy(io.Discard, decoded); err != nil {
		return err
	}
	if !modelFound || !tokensFound || decoded.N == 0 {
		return errors.New("模型压缩包不完整或超过解压大小限制")
	}
	return nil
}

// writeModelFile writes a complete nonempty model asset into the staging directory.
func writeModelFile(dir, name string, body io.Reader) error {
	file, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	size, copyErr := io.Copy(file, io.LimitReader(body, maxModelDownload+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if size == 0 || size > maxModelDownload {
		return errors.New("模型文件大小无效")
	}
	return nil
}
