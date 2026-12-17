package transcript

import (
	"math"
	"testing"
)

// TestAssignSpeakers verifies the offline second pass and rejects weak or invalid samples.
func TestAssignSpeakers(t *testing.T) {
	lines := []Segment{{End: 1.2}, {End: 3}, {End: 2}, {End: 1.2}, {End: 3}, {End: 4}, {End: 3}}
	features := [][]float32{{0, 2, 0}, {1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {0, 0, 0}, {.9, .1, 0}, {float32(math.NaN()), 0, 0}}
	AssignSpeakers(lines, features)
	for i, want := range []string{"说话人 2", "说话人 1", "说话人 2", "", "", "说话人 1", ""} {
		if lines[i].Speaker != want {
			t.Fatalf("line %d got %q, want %q", i, lines[i].Speaker, want)
		}
	}
	next := []Segment{{End: 3}}
	AssignSpeakers(next, [][]float32{{0, 1, 0}})
	if next[0].Speaker != "说话人 1" {
		t.Fatal("identity escaped the previous meeting")
	}
}
