// Package transcript defines the transport-neutral result shared by remote and local ASR.
package transcript

// ProgressPrefix distinguishes structured progress from diagnostics in the local worker's stderr.
const ProgressPrefix = "SHENGJI_ASR_PROGRESS "

// Progress measures the amount of audio processed by a transcription attempt.
type Progress struct {
	ProcessedSeconds float64 `json:"processed_seconds"`
	AudioSeconds     float64 `json:"audio_seconds"`
}

// Word is an individual timed token returned by a transcription provider.
type Word struct {
	Text  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Segment is a line of transcript with its audio range and optional tokens.
type Segment struct {
	Text    string  `json:"text"`
	Speaker string  `json:"speaker,omitempty"`
	Source  string  `json:"source,omitempty"`
	Echo    bool    `json:"echo,omitempty"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Words   []Word  `json:"words,omitempty"`
}
