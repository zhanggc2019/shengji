//go:build windows && amd64 && cgo && sherpa && sherpa_integration

package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
)

// TestNativePCMBlocks verifies that long recordings use the bounded streaming path.
func TestNativePCMBlocks(t *testing.T) {
	count := 2*pcmRate + 7
	data := make([]byte, 44+2*count)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], pcmRate)
	binary.LittleEndian.PutUint32(data[28:], pcmRate*2)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(count*2))
	for i := range count {
		binary.LittleEndian.PutUint16(data[44+2*i:], uint16(int16(i-1000)))
	}
	path := filepath.Join(t.TempDir(), "meeting.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	audio, err := openAudio(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if audio.file == nil || audio.data != nil {
		t.Fatal("recording was loaded in full")
	}
	defer audio.file.Close()
	next := 0
	err = audio.blocks(512, func(offset int, block []float32) error {
		if offset != next || len(block) > 512 {
			t.Fatal("non-contiguous data")
		}
		for _, v := range block {
			if v != float32(next-1000)/32768 {
				t.Fatalf("bad sample at %d", next)
			}
			next++
		}
		return nil
	})
	if err != nil || next != count {
		t.Fatalf("read %d/%d: %v", next, count, err)
	}
}

// TestQuietTrackOffsets checks that silence does not create phantom text or shift replies.
func TestQuietTrackOffsets(t *testing.T) {
	track := &audioInput{count: 5 * pcmRate, rate: pcmRate, data: make([]float32, 5*pcmRate)}
	var starts []int
	consume := func(start int, _ []float32) error { starts = append(starts, start); return nil }
	if err := detectTrackActivity(track, consume, func(int) {}); err != nil || len(starts) != 0 {
		t.Fatalf("silent channel produced %d lines: %v", len(starts), err)
	}
	for _, start := range []int{1, 4} {
		for i := range pcmRate / 2 {
			track.data[start*pcmRate+i] = 0.08
		}
	}
	if err := detectTrackActivity(track, consume, func(int) {}); err != nil {
		t.Fatal(err)
	}
	if len(starts) != 2 || starts[0] != pcmRate-1920 || starts[1] != 4*pcmRate-1920 {
		t.Fatal(starts)
	}
}

// TestImportedPauseOffsets keeps a quiet interval intact even across the old 25-second boundary.
func TestImportedPauseOffsets(t *testing.T) {
	for _, rate := range []int{8000, 16000, 44100, 48000} {
		audio := &audioInput{count: 29 * rate, rate: rate, data: make([]float32, 29*rate)}
		for _, second := range []int{1, 27} {
			for i := range rate / 2 {
				audio.data[second*rate+i] = 0.08
			}
		}
		var starts []int
		err := detectTrackActivity(audio, func(start int, _ []float32) error {
			starts = append(starts, start)
			return nil
		}, func(int) {})
		preRoll := 6 * (rate / 50)
		if err != nil || len(starts) != 2 || starts[0] != rate-preRoll || starts[1] != 27*rate-preRoll {
			t.Fatalf("rate %d: unexpected sample offsets %v, err=%v", rate, starts, err)
		}
	}
}

// TestTimedTokenPauses limits inferred word lengths while preserving explicit ASR durations.
func TestTimedTokenPauses(t *testing.T) {
	raw := &sherpa.OfflineRecognizerResult{
		Tokens: []string{"甲", "乙", "丙"}, Timestamps: []float32{0.25, 10, 10.25},
	}
	words := timedTokens(raw, 50, 75)
	if len(words) != 3 || words[0].Start != 50.25 || words[0].End != 51.05 ||
		words[1].End != 60.25 || words[2].End != 61.05 {
		t.Fatalf("unexpected word boundaries: %+v", words)
	}
	raw.Durations = []float32{1.25}
	if got := timedTokens(raw, 50, 75)[0].End; got != 51.5 {
		t.Fatalf("explicit duration was lost: %v", got)
	}
}

// TestResampleDuration verifies the CAM++ and VAD clock for common imported WAV rates.
func TestResampleDuration(t *testing.T) {
	for _, rate := range []int{8000, 22050, 44100, 48000} {
		flat := make([]float32, rate)
		for i := range flat {
			flat[i] = 0.125
		}
		out := toPCMRate(flat, rate)
		if len(out) != pcmRate {
			t.Fatalf("wrong clock for %d", rate)
		}
		for _, v := range out {
			if math.Abs(float64(v)-0.125) > 1e-6 {
				t.Fatal("level changed")
			}
		}
	}
}
