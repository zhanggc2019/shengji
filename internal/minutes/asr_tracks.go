package minutes

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zhanggc2019/shengji/internal/transcript"
)

// transcribeMeeting keeps the user's single mixed upload for cloud ASR and plain transcripts.
func (a *App) transcribeMeeting(ctx context.Context, config Settings, m Meeting, language string) ([]Segment, int64, error) {
	mixed := filepath.Join(a.dir, "audio", m.audio)
	if config.ASRProvider != "sherpa" || m.Mode == modeTranscript {
		config.Diarize = false
		return a.transcribe(ctx, config, mixed, language)
	}
	if config.Diarize {
		config.speakerModel = a.resolveLocalModelDir("campplus", config)
		if config.speakerModel == "" {
			return nil, 0, errors.New("请在「模型设置」下载 CAM++ 说话人分离模型后重试")
		}
		if err := localModelSources["campplus"].verifyAssets(config.speakerModel); err != nil {
			return nil, 0, errors.New("CAM++ 说话人模型校验失败，请在「模型设置」中卸载并重新下载")
		}
	}
	// A clip shorter than one voice activity window cannot contain a usable exchange.
	if m.Duration < 0.2 || !m.DualTrack {
		return a.transcribe(ctx, config, mixed, language)
	}
	mic, system := a.recordingTracks(m.ID)
	if mic == "" || system == "" {
		return a.transcribe(ctx, config, mixed, language)
	}
	// Sequential inference stays in one worker slot and avoids loading two large models at once.
	report := config.asrProgress
	var elapsed int64
	var lines []Segment
	for i, track := range []struct{ id, label, path string }{{"mic", "本地", mic}, {"system", "远端", system}} {
		config.asrTrack = track.id
		if report != nil {
			config.asrProgress = func(p transcript.Progress) {
				p.ProcessedSeconds = (float64(i)*p.AudioSeconds + p.ProcessedSeconds) / 2
				report(p)
			}
		}
		segments, ms, err := a.transcribe(ctx, config, track.path, language)
		elapsed += ms
		if err != nil {
			return nil, elapsed, fmt.Errorf("%s音轨转录失败: %w", track.label, err)
		}
		for _, line := range segments {
			line.Source = track.id
			if track.id == "system" && config.Diarize && line.Speaker != "" {
				line.Speaker = "远端 " + strings.TrimPrefix(line.Speaker, "说话人 ")
			} else {
				line.Speaker = track.label
			}
			lines = append(lines, line)
		}
	}
	mergeTracks(lines)
	return lines, elapsed, nil
}

// mergeTracks orders both channels and flags likely loudspeaker leakage without deleting text.
func mergeTracks(lines []Segment) {
	slices.SortStableFunc(lines, func(a, b Segment) int { return cmp.Compare(a.Start, b.Start) })
	lastRemote := -1
	for i := range lines {
		if lines[i].Source == "system" {
			lastRemote = i
			continue
		}
		// Only a small clock skew or a delayed microphone copy of the same utterance is plausible.
		for j := lastRemote; j >= 0 && lines[i].Start-lines[j].Start <= 0.8; j-- {
			if lines[j].Source == "system" && likelyEcho(lines[i], lines[j]) {
				lines[i].Echo = true
				break
			}
		}
		for j := i + 1; !lines[i].Echo && j < len(lines) && lines[j].Start-lines[i].Start <= 0.2; j++ {
			if lines[j].Source == "system" && likelyEcho(lines[i], lines[j]) {
				lines[i].Echo = true
			}
		}
	}
}

// likelyEcho requires substantial time overlap and identical words, including negations and digits.
func likelyEcho(mic, remote Segment) bool {
	longer := max(mic.End-mic.Start, remote.End-remote.Start)
	overlap := min(mic.End, remote.End) - max(mic.Start, remote.Start)
	if longer < 1 || overlap < 0.75*longer || math.Abs(mic.End-remote.End) > 1 {
		return false
	}
	local := echoWords(mic.Text)
	return utf8.RuneCountInString(local) >= 8 && local == echoWords(remote.Text)
}

// echoWords ignores sentence punctuation and whitespace but preserves signs and decimal points.
func echoWords(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("，。！？、,!?；;：:", r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}
