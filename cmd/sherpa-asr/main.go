//go:build windows && amd64 && cgo && sherpa

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
	"github.com/zhanggc2019/shengji/internal/asrmodel"
	"github.com/zhanggc2019/shengji/internal/transcript"
)

type options struct {
	family     string
	speakerDir string
	track      string
	dir        string
	audio      string
	language   string
	threads    int
	progress   bool
}

const pcmRate = 16000

// main runs one local inference request and writes provider-neutral segments to stdout.
func main() {
	var opt options
	flag.StringVar(&opt.family, "family", "sensevoice", "sensevoice, paraformer or qwen3-asr")
	flag.StringVar(&opt.dir, "model-dir", "", "directory containing the ONNX model package")
	flag.StringVar(&opt.audio, "audio", "", "input PCM16 mono WAV")
	flag.StringVar(&opt.speakerDir, "speaker-dir", "", "directory containing CAM++ and Silero VAD")
	flag.StringVar(&opt.language, "language", "auto", "recognition language")
	flag.Parse()
	opt.threads = min(4, runtime.NumCPU())
	if threads, err := strconv.Atoi(os.Getenv("SHENGJI_ASR_THREADS")); err == nil && threads > 0 {
		opt.threads = min(opt.threads, threads)
	}
	opt.progress = os.Getenv("SHENGJI_ASR_PROGRESS") == "1"
	opt.track = os.Getenv("SHENGJI_ASR_TRACK")
	if runLive(opt) {
		return
	}
	segments, err := recognize(opt)
	if err == nil {
		err = json.NewEncoder(os.Stdout).Encode(segments)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// modelFile prefers the official int8 export and falls back to the full precision package.
func modelFile(dir string) (string, error) {
	for _, name := range []string{"model.int8.onnx", "model.onnx"} {
		if asrmodel.FilePresent(dir, name) {
			return filepath.Join(dir, name), nil
		}
	}
	return "", errors.New("模型目录缺少 model.int8.onnx 或 model.onnx")
}

// makeRecognizer loads the selected offline model package using Sherpa's native API.
func makeRecognizer(opt options) (*sherpa.OfflineRecognizer, error) {
	if strings.TrimSpace(opt.dir) == "" {
		return nil, errors.New("缺少模型包目录参数")
	}
	config := sherpa.OfflineRecognizerConfig{
		FeatConfig:     sherpa.FeatureConfig{SampleRate: pcmRate, FeatureDim: 80},
		ModelConfig:    sherpa.OfflineModelConfig{NumThreads: opt.threads, Provider: "cpu"},
		DecodingMethod: "greedy_search",
	}
	switch opt.family {
	case asrmodel.Qwen3:
		if missing := asrmodel.MissingQwen3File(opt.dir); missing != "" {
			return nil, fmt.Errorf("Qwen3-ASR 模型目录缺少 %s", missing)
		}
		config.ModelConfig.Qwen3ASR = sherpa.OfflineQwen3ASRModelConfig{
			ConvFrontend: filepath.Join(opt.dir, asrmodel.Qwen3Frontend),
			Encoder:      filepath.Join(opt.dir, asrmodel.Qwen3Encoder),
			Decoder:      filepath.Join(opt.dir, asrmodel.Qwen3Decoder),
			Tokenizer:    filepath.Join(opt.dir, asrmodel.Qwen3Tokenizer),
			MaxTotalLen:  1024, MaxNewTokens: 512, Temperature: 1e-6, TopP: 0.8, Seed: 42,
		}
	case "sensevoice", "paraformer":
		model, err := modelFile(opt.dir)
		if err != nil {
			return nil, err
		}
		if !asrmodel.FilePresent(opt.dir, "tokens.txt") {
			return nil, errors.New("模型目录缺少 tokens.txt")
		}
		config.ModelConfig.Tokens = filepath.Join(opt.dir, "tokens.txt")
		if opt.family == "sensevoice" {
			language := strings.TrimSpace(opt.language)
			if language == "" {
				language = "auto"
			}
			config.ModelConfig.SenseVoice = sherpa.OfflineSenseVoiceModelConfig{
				Model: model, Language: language, UseInverseTextNormalization: 1,
			}
		} else {
			config.ModelConfig.Paraformer = sherpa.OfflineParaformerModelConfig{Model: model}
		}
	default:
		return nil, errors.New("不支持所选的本机转录模型")
	}
	rec := sherpa.NewOfflineRecognizer(&config)
	if rec == nil {
		return nil, errors.New("无法加载 ONNX 模型，请核对模型家族与文件")
	}
	return rec, nil
}

// qwen3LanguageHint converts the workbench's language codes to Qwen's prompt language names.
func qwen3LanguageHint(language string) string {
	return map[string]string{
		"zh": "Chinese", "en": "English", "yue": "Cantonese", "ar": "Arabic", "de": "German",
		"fr": "French", "es": "Spanish", "pt": "Portuguese", "id": "Indonesian", "it": "Italian",
		"ko": "Korean", "ru": "Russian", "th": "Thai", "vi": "Vietnamese", "ja": "Japanese",
		"tr": "Turkish", "hi": "Hindi", "ms": "Malay", "nl": "Dutch", "sv": "Swedish",
		"da": "Danish", "fi": "Finnish", "pl": "Polish", "cs": "Czech", "fil": "Filipino",
		"fa": "Persian", "el": "Greek", "hu": "Hungarian", "mk": "Macedonian", "ro": "Romanian",
	}[strings.ToLower(strings.TrimSpace(language))]
}

// recognize runs one channel through speech detection, ASR and optional meeting-local speaker clustering.
func recognize(opt options) ([]transcript.Segment, error) {
	audio, err := openAudio(opt.audio, opt.speakerDir != "")
	if err != nil {
		return nil, err
	}
	if audio.file != nil {
		defer audio.file.Close()
	}
	report := waveProgress(audio, opt.progress)
	report(0)
	rec, err := makeRecognizer(opt)
	if err != nil {
		return nil, err
	}
	defer sherpa.DeleteOfflineRecognizer(rec)
	decoder := speechDecoder{rec: rec, rate: audio.rate, lines: []transcript.Segment{}}
	if opt.family == asrmodel.Qwen3 {
		decoder.language = qwen3LanguageHint(opt.language)
	}
	vadPath := filepath.Join(opt.dir, "silero_vad.onnx")
	_, vadErr := os.Stat(vadPath)
	if shared := os.Getenv("SHENGJI_ASR_VAD"); vadErr != nil && shared != "" {
		vadPath = shared
		_, vadErr = os.Stat(vadPath)
	}
	if opt.speakerDir != "" {
		vadPath = filepath.Join(opt.speakerDir, "silero_vad.onnx")
		if opt.track != "mic" {
			decoder.extractor = sherpa.NewSpeakerEmbeddingExtractor(&sherpa.SpeakerEmbeddingExtractorConfig{
				Model: filepath.Join(opt.speakerDir, "campplus.onnx"), NumThreads: opt.threads, Provider: "cpu",
			})
			if decoder.extractor == nil {
				return nil, errors.New("无法加载 CAM++ 说话人分离模型，请重新下载")
			}
			defer sherpa.DeleteSpeakerEmbeddingExtractor(decoder.extractor)
		}
	}
	switch {
	case opt.speakerDir != "" || (vadErr == nil && audio.rate == pcmRate):
		err = detectSpeech(audio, vadPath, decoder.turn, report)
	case opt.track != "" || opt.family == "paraformer" || opt.family == "sensevoice":
		// Keep pauses on the source clock even for a single imported track with no Silero package.
		err = detectTrackActivity(audio, decoder.turn, report)
	default:
		err = audio.blocks(audio.rate*25, func(start int, samples []float32) error {
			if err := decoder.turn(start, samples); err != nil {
				return err
			}
			report(start + len(samples))
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	if decoder.extractor != nil {
		transcript.AssignSpeakers(decoder.lines, decoder.features)
	}
	report(audio.count)
	return decoder.lines, nil
}

// waveProgress sends throttled audio offsets without mixing updates into the final JSON result.
func waveProgress(audio *audioInput, enabled bool) func(int) {
	var sent time.Time
	samples, rate := audio.count, float64(audio.rate)
	return func(processed int) {
		if !enabled || (processed != samples && time.Since(sent) < time.Second) {
			return
		}
		value := transcript.Progress{ProcessedSeconds: float64(processed) / rate, AudioSeconds: float64(samples) / rate}
		data, _ := json.Marshal(value)
		_, _ = fmt.Fprintf(os.Stderr, "%s%s\n", transcript.ProgressPrefix, data)
		sent = time.Now()
	}
}

// detectSpeech emits bounded utterances with absolute offsets from Silero's VAD.
func detectSpeech(audio *audioInput, vadPath string, consume func(int, []float32) error, report func(int)) error {
	const step = 512
	config := sherpa.VadModelConfig{
		SileroVad:  sherpa.SileroVadModelConfig{Model: vadPath, Threshold: 0.5, MinSilenceDuration: 0.3, MinSpeechDuration: 0.18, WindowSize: step, MaxSpeechDuration: 14},
		SampleRate: pcmRate, NumThreads: 1, Provider: "cpu",
	}
	vad := sherpa.NewVoiceActivityDetector(&config, 30)
	if vad == nil {
		return errors.New("无法加载 Silero VAD 模型，请重新下载")
	}
	defer sherpa.DeleteVoiceActivityDetector(vad)
	drain := func() error {
		for !vad.IsEmpty() {
			voice := vad.Front()
			vad.Pop()
			if voice.Start < 0 || voice.Start >= audio.count || len(voice.Samples) == 0 {
				continue
			}
			if err := consume(voice.Start, voice.Samples[:min(len(voice.Samples), audio.count-voice.Start)]); err != nil {
				return err
			}
		}
		return nil
	}
	err := audio.blocks(step, func(start int, samples []float32) error {
		if len(samples) < step {
			block := make([]float32, step)
			copy(block, samples)
			samples = block
		}
		vad.AcceptWaveform(samples)
		if err := drain(); err != nil {
			return err
		}
		report(start)
		return nil
	})
	if err != nil {
		return err
	}
	vad.Flush()
	return drain()
}

// decode converts inference output into timed segments and only uses tokens with genuine model timestamps.
func decode(rec *sherpa.OfflineRecognizer, samples []float32, offset, rate int, languageHint string) (transcript.Segment, error) {
	stream := sherpa.NewOfflineStream(rec)
	if stream == nil {
		return transcript.Segment{}, errors.New("无法创建 Sherpa-ONNX 识别流")
	}
	defer sherpa.DeleteOfflineStream(stream)
	if languageHint != "" {
		stream.SetOption("language", languageHint)
	}
	stream.AcceptWaveform(rate, samples)
	rec.Decode(stream)
	raw := stream.GetResult()
	if raw == nil {
		return transcript.Segment{}, errors.New("推理未返回结果")
	}
	start, end := float64(offset)/float64(rate), float64(offset+len(samples))/float64(rate)
	text := strings.TrimSpace(raw.Text)
	if text == "" {
		return transcript.Segment{}, nil
	}
	return transcript.Segment{Text: text, Start: start, End: end, Words: timedTokens(raw, start, end)}, nil
}

// timedTokens keeps valid model token onsets and bounds inferred end points to the audio segment.
func timedTokens(raw *sherpa.OfflineRecognizerResult, start, end float64) []transcript.Word {
	words := []transcript.Word{}
	if len(raw.Tokens) != len(raw.Timestamps) {
		return words
	}
	for i, token := range raw.Tokens {
		label := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(token, "▁"), "@@"))
		t0 := float64(raw.Timestamps[i]) + start
		if label == "" || strings.HasPrefix(label, "<|") || strings.HasPrefix(label, "<blank") || math.IsNaN(t0) || t0 < start || t0 >= end {
			continue
		}
		// An onset only identifies when a word begins. A long pause is not part of that word.
		t1 := min(end, t0+0.8)
		if i+1 < len(raw.Timestamps) {
			t1 = min(t1, float64(raw.Timestamps[i+1])+start)
		}
		if i < len(raw.Durations) && raw.Durations[i] > 0 {
			t1 = min(end, t0+float64(raw.Durations[i]))
		}
		if t1 > t0 {
			words = append(words, transcript.Word{Text: label, Start: t0, End: t1})
		}
	}
	return words
}
