//go:build windows && amd64 && cgo && sherpa && sherpa_integration

package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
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
