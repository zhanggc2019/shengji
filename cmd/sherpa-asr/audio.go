//go:build windows && amd64 && cgo && sherpa

package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
)

// audioInput streams the application's PCM files. Sherpa handles other valid mono WAV layouts.
type audioInput struct {
	file        *os.File
	data        []float32
	rate, count int
}

// openAudio avoids allocating a complete float copy of each track of long meetings.
func openAudio(path string, require16k bool) (*audioInput, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	var head [44]byte
	if _, err = io.ReadFull(file, head[:]); err == nil &&
		string(head[:4]) == "RIFF" && string(head[8:16]) == "WAVEfmt " &&
		binary.LittleEndian.Uint32(head[16:]) == 16 && binary.LittleEndian.Uint16(head[20:]) == 1 &&
		binary.LittleEndian.Uint16(head[22:]) == 1 && binary.LittleEndian.Uint32(head[24:]) == pcmRate &&
		binary.LittleEndian.Uint16(head[34:]) == 16 && string(head[36:40]) == "data" {
		size := int(binary.LittleEndian.Uint32(head[40:]))
		if size > 0 && size%2 == 0 {
			return &audioInput{file: file, count: size / 2, rate: pcmRate}, nil
		}
	}
	_ = file.Close()
	wave := sherpa.ReadWave(path)
	if wave == nil || wave.SampleRate < 1 || len(wave.Samples) == 0 {
		return nil, errors.New("本机模式需要 16 位单声道 PCM WAV")
	}
	if require16k && wave.SampleRate != pcmRate {
		if wave.SampleRate < 8000 || wave.SampleRate > 192000 {
			return nil, errors.New("说话人分离需要采样率在 8 至 192 kHz 的 WAV 音频")
		}
		wave.Samples = toPCMRate(wave.Samples, wave.SampleRate)
		wave.SampleRate = pcmRate
	}
	return &audioInput{data: wave.Samples, count: len(wave.Samples), rate: wave.SampleRate}, nil
}

// toPCMRate averages input intervals for downsampling and interpolates lower-rate speech.
func toPCMRate(input []float32, rate int) []float32 {
	out := make([]float32, len(input)*pcmRate/rate)
	for i := range out {
		start := i * rate / pcmRate
		end := (i + 1) * rate / pcmRate
		if rate < pcmRate {
			remainder := float32(i*rate%pcmRate) / pcmRate
			out[i] = input[start]*(1-remainder) + input[min(start+1, len(input)-1)]*remainder
			continue
		}
		for _, v := range input[start:end] {
			out[i] += v
		}
		out[i] /= float32(end - start)
	}
	return out
}

// blocks passes consecutive borrowed buffers to an inference stage without retaining the waveform.
func (a *audioInput) blocks(step int, consume func(int, []float32) error) error {
	var reader *bufio.Reader
	var raw []byte
	var block []float32
	if a.file != nil {
		reader = bufio.NewReaderSize(a.file, 64<<10)
		raw = make([]byte, step*2)
		block = make([]float32, step)
	}
	for start := 0; start < a.count; start += step {
		end := min(a.count, start+step)
		if a.file == nil {
			block = a.data[start:end]
		} else {
			block = block[:end-start]
			if _, err := io.ReadFull(reader, raw[:2*len(block)]); err != nil {
				return err
			}
			for i := range block {
				block[i] = float32(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
			}
		}
		if err := consume(start, block); err != nil {
			return err
		}
	}
	return nil
}
