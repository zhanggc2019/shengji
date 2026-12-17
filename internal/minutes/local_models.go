package minutes

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zhanggc2019/shengji/internal/asrmodel"
)

const (
	localModelFile     = "model.int8.onnx"
	localTokensFile    = "tokens.txt"
	maxModelDownload   = 512 << 20
	maxArchiveDownload = 1 << 30
	maxModelArchive    = 2 << 30
)

type localModelSource struct {
	model, tokens string
	archives      []string
	archiveFiles  []string
	archiveDigest string
	assets        []modelAsset
}

const senseVoiceRepo = "https://www.modelscope.cn/api/v1/models/WEAAEW/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-2024-07-17/repo"
const paraformerArchive = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-paraformer-zh-2023-09-14.tar.bz2"
const qwen3Archive = "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-qwen3-asr-0.6B-int8-2026-03-25.tar.bz2"

var localModelSources = map[string]localModelSource{
	"campplus": {assets: speakerAssets},
	"sensevoice": {
		model:  senseVoiceRepo + "?Revision=860e3f03644fb4d979bfd93c4ef345c93c0feaf8&FilePath=model.int8.onnx",
		tokens: senseVoiceRepo + "?Revision=6652fb804909a130d070d533690dd578e983784d&FilePath=tokens.txt",
	},
	"paraformer": {archives: []string{paraformerArchive, "https://gh-proxy.com/" + paraformerArchive}},
	asrmodel.Qwen3: {
		archives:      []string{qwen3Archive, "https://gh-proxy.com/" + qwen3Archive},
		archiveFiles:  asrmodel.Qwen3Files(),
		archiveDigest: "393f8a14e2f5fb96746aaab342997a40641001fbd5bf9592a080a8329178ee96",
	},
}

type localModelStatus struct {
	Directory    string `json:"directory"`
	State        string `json:"state"`
	CanUninstall bool   `json:"can_uninstall,omitempty"`
	Error        string `json:"error,omitempty"`
	modelDownloadProgress
}

type modelDownloadProgress struct {
	Stage    string `json:"stage,omitempty"`
	Received int64  `json:"received,omitempty"`
	Total    int64  `json:"total,omitempty"`
}

// managedModelDir locates each model under the persistent library directory.
func (a *App) managedModelDir(model string) string {
	return filepath.Join(a.dir, "models", model)
}

// hasLocalModel checks the files needed by the selected recognizer.
func hasLocalModel(model, dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	if model == asrmodel.Qwen3 {
		return asrmodel.MissingQwen3File(dir) == ""
	}
	if model == "campplus" {
		for _, asset := range localModelSources[model].assets {
			info, err := os.Lstat(filepath.Join(dir, asset.name))
			if err != nil || !info.Mode().IsRegular() || info.Size() != asset.size {
				return false
			}
		}
		return true
	}
	return asrmodel.FilePresent(dir, localTokensFile) &&
		(asrmodel.FilePresent(dir, localModelFile) || asrmodel.FilePresent(dir, "model.onnx"))
}

// resolveLocalModelDir prefers the fixed directory and reuses a configured package from earlier versions.
func (a *App) resolveLocalModelDir(model string, config Settings) string {
	if _, ok := localModelSources[model]; !ok {
		return ""
	}
	if dir := a.managedModelDir(model); hasLocalModel(model, dir) {
		return dir
	}
	if config.ASRProvider == "sherpa" && config.ASRModel == model && hasLocalModel(model, config.ASRModelDir) {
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
	if status.State != "downloading" && status.Directory == a.managedModelDir(model) && canManageCredentials(r) {
		files, err := a.managedModelFiles(model)
		status.CanUninstall = err == nil && len(files) > 0
	}
	respond(w, http.StatusOK, status)
}

// downloadLocalModel finishes in the background even if the settings dialog closes.
func (a *App) downloadLocalModel(model, dir string, source localModelSource) {
	defer a.modelWorkers.Done()
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Minute)
	defer cancel()
	err := installLocalModel(ctx, dir, source, func(progress modelDownloadProgress) {
		a.modelMu.Lock()
		status := a.modelDownloads[model]
		status.modelDownloadProgress = progress
		a.modelDownloads[model] = status
		a.modelMu.Unlock()
	})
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
func installLocalModel(ctx context.Context, dir string, source localModelSource, report func(modelDownloadProgress)) error {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".model-download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	files := source.fileNames()
	if len(files) == 0 {
		files = []string{localModelFile, localTokensFile}
	}
	if len(source.assets) != 0 {
		for _, asset := range source.assets {
			if err = asset.install(ctx, stage, report); err != nil {
				return err
			}
		}
	} else if len(source.archives) != 0 {
		for _, address := range source.archives {
			err = fetchModel(ctx, address, "archive", report, func(body io.Reader) error {
				return extractModelArchive(stage, body, files, source.archiveDigest)
			})
			if err == nil || ctx.Err() != nil {
				break
			}
		}
	} else {
		err = fetchModel(ctx, source.model, "model", report, func(body io.Reader) error { return writeModelFile(stage, localModelFile, body) })
		if err == nil {
			err = fetchModel(ctx, source.tokens, "tokens", report, func(body io.Reader) error { return writeModelFile(stage, localTokensFile, body) })
		}
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	report(modelDownloadProgress{Stage: "installing"})
	if _, err = os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return os.Rename(stage, dir)
	} else if err != nil {
		return err
	}
	// Keep optional files, such as a user-supplied VAD model, when repairing a package.
	var existing, missing []string
	for _, name := range files {
		if asrmodel.FilePresent(dir, name) {
			existing = append(existing, name)
		} else {
			missing = append(missing, name)
		}
	}
	// Install missing assets last so the model stays unavailable until the repair completes.
	for _, name := range append(existing, missing...) {
		destination := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			return err
		}
		if err = os.Rename(filepath.Join(stage, name), destination); err != nil {
			return err
		}
	}
	return nil
}

// fetchModel reports network bytes before handing the response to the model writer or archive decoder.
func fetchModel(ctx context.Context, address, stage string, report func(modelDownloadProgress), consume func(io.Reader) error) error {
	progress := modelDownloadProgress{Stage: stage}
	report(progress)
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
	limit := int64(maxModelDownload)
	if stage == "archive" {
		limit = maxArchiveDownload
	}
	if resp.ContentLength > limit {
		return errors.New("模型下载超过大小限制")
	}
	progress.Total = max(0, resp.ContentLength)
	report(progress)
	reader := &modelProgressReader{Reader: io.LimitReader(resp.Body, limit+1), progress: progress, report: report}
	if err := consume(reader); err != nil {
		return err
	}
	if reader.progress.Received > limit {
		return errors.New("模型下载超过大小限制")
	}
	return nil
}

type modelProgressReader struct {
	io.Reader
	progress modelDownloadProgress
	report   func(modelDownloadProgress)
	last     time.Time
}

// Read updates the first and final byte counts promptly and coalesces intermediate updates.
func (r *modelProgressReader) Read(buffer []byte) (int, error) {
	count, err := r.Reader.Read(buffer)
	r.progress.Received += int64(count)
	if err != nil || r.progress.Received == r.progress.Total || time.Since(r.last) >= 250*time.Millisecond {
		r.report(r.progress)
		r.last = time.Now()
	}
	return count, err
}

// extractModelArchive stages only the required files and verifies a pinned archive digest when provided.
func extractModelArchive(dir string, body io.Reader, files []string, digest string) error {
	hash := sha256.New()
	if digest != "" {
		body = io.TeeReader(body, hash)
	}
	decoded := &io.LimitedReader{R: bzip2.NewReader(body), N: maxModelArchive + 1}
	archive := tar.NewReader(decoded)
	required := make(map[string]bool, len(files))
	for _, name := range files {
		required[name] = true
	}
	for {
		entry, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(entry.Name, "./")
		if !required[name] {
			// Published archives wrap the model in one top-level directory.
			_, name, _ = strings.Cut(name, "/")
		}
		if entry.Typeflag != tar.TypeReg || !required[name] {
			continue
		}
		if err := writeModelFile(dir, name, archive); err != nil {
			return err
		}
		delete(required, name)
	}
	if _, err := io.Copy(io.Discard, decoded); err != nil {
		return err
	}
	if len(required) != 0 || decoded.N == 0 {
		return errors.New("模型压缩包不完整或超过解压大小限制")
	}
	if digest != "" {
		if _, err := io.Copy(io.Discard, body); err != nil {
			return err
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != digest {
			return errors.New("模型压缩包 SHA-256 校验失败")
		}
	}
	return nil
}

// writeModelFile writes a complete nonempty model asset into the staging directory.
func writeModelFile(dir, name string, body io.Reader) error {
	destination := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	file, err := os.Create(destination)
	if err != nil {
		return err
	}
	size, copyErr := io.Copy(file, io.LimitReader(body, maxArchiveDownload+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return err
	}
	if size == 0 || size > maxArchiveDownload {
		return errors.New("模型文件大小无效")
	}
	return nil
}
