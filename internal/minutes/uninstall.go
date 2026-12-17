package minutes

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/zhanggc2019/shengji/internal/asrmodel"
)

// managedModelFiles lists only recognized model assets, never following a linked directory.
func (a *App) managedModelFiles(model string) ([]string, error) {
	source, ok := localModelSources[model]
	if !ok {
		return nil, os.ErrInvalid
	}
	names := source.fileNames()
	if len(names) == 0 {
		names = []string{localModelFile, "model.onnx", localTokensFile}
	}
	dir := a.managedModelDir(model)
	dirs := []string{filepath.Dir(dir), dir}
	if model == asrmodel.Qwen3 {
		dirs = append(dirs, filepath.Join(dir, asrmodel.Qwen3Tokenizer))
	}
	for _, path := range dirs {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, os.ErrInvalid
		}
	}
	var files []string
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, os.ErrInvalid
		}
		files = append(files, name)
	}
	return files, nil
}

// removeModelFiles confines removal to a known package and retains optional VAD files and user data.
func (a *App) removeModelFiles(model string, files []string) error {
	root, err := os.OpenRoot(a.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	dir := filepath.Join("models", model)
	for _, name := range files {
		if err := root.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Remove only empty directories. Never recursively remove user-supplied files.
	if model == asrmodel.Qwen3 {
		_ = root.Remove(filepath.Join(dir, asrmodel.Qwen3Tokenizer))
	}
	_ = root.Remove(dir)
	return nil
}

// uninstallLocalModel excludes downloads, direct inference and queued meeting jobs during deletion.
func (a *App) uninstallLocalModel(w http.ResponseWriter, r *http.Request) {
	model := r.PathValue("model")
	if _, ok := localModelSources[model]; !ok {
		fail(w, 404, "未知的本机转录模型")
		return
	}
	if !canManageCredentials(r) {
		fail(w, 403, "请在运行声记的电脑上卸载模型")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelMu.Lock()
	defer a.modelMu.Unlock()
	if a.modelDownloads[model].State == "downloading" {
		fail(w, 409, "模型正在下载或安装，请稍后再试")
		return
	}
	var pending bool
	err := a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM jobs WHERE kind='transcription'
		AND state IN ('queued','running') AND CASE WHEN config='' THEN 1 ELSE
		json_extract(config,'$.asr_provider')='sherpa' AND
		(json_extract(config,'$.asr_model')=? OR (?='campplus' AND json_extract(config,'$.diarize')=1)) END)`, model, model).Scan(&pending)
	if err != nil {
		serverFailure(w, err)
		return
	}
	if pending || a.modelUsers[model] > 0 {
		fail(w, 409, "该模型仍有转录任务，请等任务完成后再卸载")
		return
	}
	files, err := a.managedModelFiles(model)
	if err != nil || len(files) == 0 {
		fail(w, 409, "未找到可卸载的本机模型文件。仅支持卸载声记模型目录中的文件。")
		return
	}
	if err := a.removeModelFiles(model, files); err != nil {
		a.notify()
		fail(w, 500, "部分模型文件未能删除，请检查文件占用和目录权限后重试")
		return
	}
	delete(a.modelDownloads, model)
	if model == "campplus" {
		// Automatic imports must remain usable when their optional speaker model is removed.
		if _, err = a.db.Exec("UPDATE settings SET value=json_remove(value,'$.diarize') WHERE id=1"); err != nil {
			a.notify()
			serverFailure(w, err)
			return
		}
	}
	a.notify()
	w.WriteHeader(http.StatusNoContent)
}
