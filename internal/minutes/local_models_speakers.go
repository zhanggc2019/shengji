package minutes

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// modelAsset describes one directly downloaded file, pinned across all its mirrors.
type modelAsset struct {
	name   string
	urls   []string
	size   int64
	digest string
}

const camFile = "3dspeaker_speech_campplus_sv_zh-cn_16k-common.onnx"

// Both files are managed as one optional package, independent of any ASR family.
var speakerAssets = []modelAsset{
	{
		name: "campplus.onnx",
		urls: []string{
			"https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/" + camFile,
			"https://hf-mirror.com/csukuangfj/speaker-embedding-models/resolve/main/" + camFile,
		},
		size:   28281139,
		digest: "e6af4d4c444f3dab01d991bb9b7d5af98eb979e329f6c8880a19d5553561ed25",
	},
	{
		name: "silero_vad.onnx",
		urls: []string{
			"https://huggingface.co/csukuangfj/vad/resolve/main/silero_vad.onnx",
			"https://hf-mirror.com/csukuangfj/vad/resolve/main/silero_vad.onnx",
		},
		size:   1807522,
		digest: "a35ebf52fd3ce5f1469b2a36158dba761bc47b973ea3382b3186ca15b1f5af28",
	},
}

// fileNames keeps staged installations and safe removals on the same allowlist.
func (s localModelSource) fileNames() []string {
	if len(s.assets) == 0 {
		return s.archiveFiles
	}
	names := make([]string, len(s.assets))
	for i, asset := range s.assets {
		names[i] = asset.name
	}
	return names
}

// verifyAssets checks the installed model once per meeting, keeping the settings poll lightweight.
func (s localModelSource) verifyAssets(dir string) error {
	for _, asset := range s.assets {
		if err := asset.verify(dir); err != nil {
			return err
		}
	}
	return nil
}

// verify checks the selected asset without loading unrelated models into memory.
func (asset modelAsset) verify(dir string) error {
	file, err := os.Open(filepath.Join(dir, asset.name))
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(file, asset.size+1))
	if err != nil {
		return err
	}
	if size != asset.size || fmt.Sprintf("%x", hash.Sum(nil)) != asset.digest {
		return fmt.Errorf("%s 大小或 SHA-256 校验失败", asset.name)
	}
	return nil
}

// install rejects truncated or changed model files before they reach the live directory.
func (a modelAsset) install(ctx context.Context, dir string, report func(modelDownloadProgress)) error {
	err := fmt.Errorf("缺少 %s 下载地址", a.name)
	for _, url := range a.urls {
		err = fetchModel(ctx, url, "model", report, func(body io.Reader) error {
			hash := sha256.New()
			limited := &io.LimitedReader{R: body, N: a.size + 1}
			if err := writeModelFile(dir, a.name, io.TeeReader(limited, hash)); err != nil {
				return err
			}
			if limited.N != 1 || fmt.Sprintf("%x", hash.Sum(nil)) != a.digest {
				return fmt.Errorf("%s 大小或 SHA-256 校验失败", a.name)
			}
			return nil
		})
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	return err
}
