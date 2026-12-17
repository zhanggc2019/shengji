package transcript

import (
	"math"
	"strconv"
)

// VoiceSimilarity returns cosine similarity, treating missing or invalid embeddings as unusable.
func VoiceSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return -1
	}
	var dot, aa, bb float64
	for i, x := range a {
		u, v := float64(x), float64(b[i])
		dot += u * v
		aa += u * u
		bb += v * v
	}
	if aa <= 0 || bb <= 0 || math.IsNaN(dot) || math.IsInf(dot, 0) {
		return -1
	}
	return dot / math.Sqrt(aa*bb)
}

// nearestVoice compares one utterance with meeting-local sums of unit vectors.
func nearestVoice(voices [][]float32, feature []float32) (int, float64) {
	index, score := -1, -1.0
	for i, voice := range voices {
		if s := VoiceSimilarity(voice, feature); s > score {
			index, score = i, s
		}
	}
	return index, score
}

// AssignSpeakers estimates voice centers from longer utterances, then scores shorter replies.
// The feature vectors stay in the worker process. Only meeting-local labels reach the transcript.
func AssignSpeakers(lines []Segment, features [][]float32) {
	if len(lines) != len(features) {
		return
	}
	const maxVoices = 32
	var voices [][]float32
	for i, line := range lines {
		v := features[i]
		if line.End-line.Start < 1.5 || VoiceSimilarity(v, v) < 0 {
			continue
		}
		id, score := nearestVoice(voices, v)
		if score < 0.58 {
			if len(voices) == maxVoices {
				continue
			}
			id = len(voices)
			voices = append(voices, make([]float32, len(v)))
		}
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		scale := float32(1 / math.Sqrt(norm))
		for j, x := range v {
			voices[id][j] += x * scale
		}
	}
	// Ambiguous short replies neither create a new speaker nor inherit a neighbor's identity.
	for i, feature := range features {
		id, score := nearestVoice(voices, feature)
		if id >= 0 && score >= 0.48 {
			lines[i].Speaker = "说话人 " + strconv.Itoa(id+1)
		}
	}
}
