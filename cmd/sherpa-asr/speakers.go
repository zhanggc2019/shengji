//go:build windows && amd64 && cgo && sherpa

package main

import (
	"math"

	sherpa "github.com/k2-fsa/sherpa-onnx-go-windows"
	"github.com/zhanggc2019/shengji/internal/transcript"
)

type speechDecoder struct {
	rec       *sherpa.OfflineRecognizer
	extractor *sherpa.SpeakerEmbeddingExtractor
	language  string
	rate      int
	lines     []transcript.Segment
	features  [][]float32
}

// embedding excludes very short sounds that cannot reliably identify a voice.
func (d *speechDecoder) embedding(samples []float32) []float32 {
	if len(samples) < pcmRate*3/4 {
		return nil
	}
	stream := d.extractor.CreateStream()
	defer sherpa.DeleteOnlineStream(stream)
	stream.AcceptWaveform(pcmRate, samples)
	stream.InputFinished()
	if !d.extractor.IsReady(stream) {
		return nil
	}
	return d.extractor.Compute(stream)
}

// turn checks consecutive speech windows for a handoff too quick for the silence detector.
func (d *speechDecoder) turn(start int, samples []float32) error {
	if d.extractor == nil || len(samples) < 4*pcmRate {
		return d.line(start, samples)
	}
	// Use near two-second windows and place any proposed cut in a nearby low-energy gap.
	parts := len(samples) / (2 * pcmRate)
	var previous []float32
	begin := 0
	for i := range parts {
		left, right := i*len(samples)/parts, (i+1)*len(samples)/parts
		current := d.embedding(samples[left:right])
		if len(current) > 0 && len(previous) > 0 && transcript.VoiceSimilarity(previous, current) < 0.39 {
			cut := quietGap(samples, left)
			if err := d.line(start+begin, samples[begin:cut]); err != nil {
				return err
			}
			begin = cut
		}
		previous = current
	}
	return d.line(start+begin, samples[begin:])
}

// quietGap searches within half a second of a voice change for a 50 ms energy minimum.
func quietGap(samples []float32, center int) int {
	const half = pcmRate / 40
	best, minEnergy := center, math.Inf(1)
	for pos := max(half, center-pcmRate/2); pos <= min(len(samples)-half, center+pcmRate/2); pos += pcmRate / 100 {
		energy := 0.0
		for _, v := range samples[pos-half : pos+half] {
			energy += float64(v * v)
		}
		if energy < minEnergy {
			best, minEnergy = pos, energy
		}
	}
	return best
}

// line keeps the temporary feature vector aligned with its successfully decoded text.
func (d *speechDecoder) line(start int, samples []float32) error {
	segment, err := decode(d.rec, samples, start, d.rate, d.language)
	if err != nil {
		return err
	}
	if segment.Text != "" {
		d.lines = append(d.lines, segment)
		if d.extractor != nil {
			d.features = append(d.features, d.embedding(samples))
		}
	}
	return nil
}

// detectTrackActivity omits silent channel gaps when no optional VAD model is installed.
// A short pre-roll protects initial consonants and all offsets stay on the original timeline.
func detectTrackActivity(audio *audioInput, consume func(int, []float32) error, report func(int)) error {
	step := max(1, audio.rate/50)
	preRoll := 6 * step
	var samples []float32
	var recentPower float64
	start, active, quiet := 0, 0, 0
	flush := func() error {
		var err error
		if active >= 4 {
			err = consume(start, samples)
		}
		samples = samples[:0]
		active, quiet = 0, 0
		return err
	}
	err := audio.blocks(step, func(offset int, block []float32) error {
		report(offset)
		energy := 0.0
		for _, v := range block {
			energy += float64(v * v)
		}
		// Suppress low-level bleed between nearby utterances, then ease back for quieter speakers.
		power := energy / float64(len(block))
		recentPower = max(power, recentPower*0.995)
		threshold := max(0.0015*0.0015, min(0.005*0.005, recentPower/250))
		if power > threshold {
			if active == 0 {
				start = offset - len(samples)
			}
			active++
			quiet = 0
		} else {
			quiet++
		}
		samples = append(samples, block...)
		if active == 0 && len(samples) > preRoll {
			copy(samples, samples[len(samples)-preRoll:])
			samples = samples[:preRoll]
		}
		if active > 0 && (quiet >= 18 || len(samples) >= audio.rate*14) {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	return flush()
}
