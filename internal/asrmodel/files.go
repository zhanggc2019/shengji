package asrmodel

import (
	"os"
	"path/filepath"
)

const (
	Qwen3          = "qwen3-asr"
	Qwen3Frontend  = "conv_frontend.onnx"
	Qwen3Encoder   = "encoder.int8.onnx"
	Qwen3Decoder   = "decoder.int8.onnx"
	Qwen3Tokenizer = "tokenizer"
)

// Qwen3Files returns the required paths in the published INT8 model package.
func Qwen3Files() []string {
	return []string{Qwen3Frontend, Qwen3Encoder, Qwen3Decoder,
		Qwen3Tokenizer + "/merges.txt", Qwen3Tokenizer + "/tokenizer_config.json", Qwen3Tokenizer + "/vocab.json"}
}

// MissingQwen3File returns the first missing or unusable file in the model directory.
func MissingQwen3File(dir string) string {
	for _, name := range Qwen3Files() {
		if !FilePresent(dir, name) {
			return name
		}
	}
	return ""
}

// FilePresent excludes directories and empty files left by interrupted copies.
func FilePresent(dir, name string) bool {
	file, err := os.Stat(filepath.Join(dir, name))
	return err == nil && file.Mode().IsRegular() && file.Size() > 0
}
