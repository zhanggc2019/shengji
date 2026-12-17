//go:build windows && amd64 && cgo && sherpa

package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
)

var liveMode = flag.Bool("live", false, "decode length-prefixed 16 kHz PCM previews from stdin")

// runLive keeps one model resident for the lifetime of a single recording.
func runLive(opt options) bool {
	if !*liveMode {
		return false
	}
	if err := captionStream(opt, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}

// captionStream accepts bounded frames and acknowledges readiness before the first preview.
func captionStream(opt options, in io.Reader, out io.Writer) error {
	rec, err := makeRecognizer(opt)
	if err != nil {
		return err
	}
	defer sherpa.DeleteOfflineRecognizer(rec)
	reply := json.NewEncoder(out)
	if err = reply.Encode("ready"); err != nil {
		return err
	}
	for {
		var count uint32
		if err = binary.Read(in, binary.LittleEndian, &count); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if count == 0 || count > pcmRate*12 {
			return errors.New("字幕采样长度无效")
		}
		raw := make([]int16, count)
		if err := binary.Read(in, binary.LittleEndian, raw); err != nil {
			return err
		}
		samples := make([]float32, count)
		for i, sample := range raw {
			samples[i] = float32(sample) / 32768
		}
		segment, err := decode(rec, samples, 0, pcmRate, "")
		if err != nil {
			return err
		}
		if err := reply.Encode(segment.Text); err != nil {
			return err
		}
	}
}
