package minutes

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhanggc2019/shengji/internal/transcript"
)

type transcriptionRuns struct {
	mu       sync.Mutex
	active   map[int64]transcriptionRun
	revision atomic.Uint64
}

type transcriptionRun struct {
	started time.Time
	transcript.Progress
}

type transcriptionQueue struct {
	Limit int                 `json:"limit"`
	Tasks []transcriptionTask `json:"tasks"`
}

type transcriptionTask struct {
	MeetingID        string  `json:"meeting_id"`
	State            string  `json:"state"`
	Position         int     `json:"position,omitempty"`
	ElapsedSeconds   float64 `json:"elapsed_seconds,omitempty"`
	RemainingSeconds float64 `json:"remaining_seconds,omitempty"`
	transcript.Progress
}

// start tracks wall-clock time for the current inference attempt only.
func (r *transcriptionRuns) start(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active[id] = transcriptionRun{started: time.Now()}
	r.revision.Add(1)
}

// finish discards live progress when the durable job leaves the worker.
func (r *transcriptionRuns) finish(id int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, id)
	r.revision.Add(1)
}

// update accepts increasing progress for an active attempt without touching SQLite.
func (r *transcriptionRuns) update(id int64, progress transcript.Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.active[id]
	if !ok || progress.AudioSeconds <= 0 || progress.ProcessedSeconds < run.ProcessedSeconds {
		return
	}
	progress.ProcessedSeconds = min(progress.ProcessedSeconds, progress.AudioSeconds)
	if progress != run.Progress {
		run.Progress = progress
		r.active[id] = run
		r.revision.Add(1)
	}
}

// liveTranscriptions combines the durable queue order with current inference progress.
func (a *App) liveTranscriptions(ctx context.Context) (*transcriptionQueue, error) {
	queue := &transcriptionQueue{Limit: cap(a.asrSlot), Tasks: []transcriptionTask{}}
	rows, err := a.db.QueryContext(ctx, `SELECT j.id,j.meeting_id,j.state,m.duration FROM jobs j
		JOIN meetings m ON m.id=j.meeting_id WHERE j.kind='transcription' AND j.state IN ('queued','running') ORDER BY j.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	position := 0
	for rows.Next() {
		var id int64
		var task transcriptionTask
		if err := rows.Scan(&id, &task.MeetingID, &task.State, &task.AudioSeconds); err != nil {
			return nil, err
		}
		if task.State == "queued" {
			position++
			task.Position = position
		} else {
			a.transcriptions.measure(id, &task)
		}
		queue.Tasks = append(queue.Tasks, task)
	}
	return queue, rows.Err()
}

// measure estimates the remaining time after enough audio has actually been processed.
func (r *transcriptionRuns) measure(id int64, task *transcriptionTask) {
	r.mu.Lock()
	run, ok := r.active[id]
	r.mu.Unlock()
	if !ok {
		return
	}
	task.ElapsedSeconds = time.Since(run.started).Seconds()
	if run.AudioSeconds > 0 {
		task.Progress = run.Progress
	}
	if task.ElapsedSeconds >= 2 && task.ProcessedSeconds >= min(10, task.AudioSeconds*0.05) &&
		task.ProcessedSeconds > 0 && task.ProcessedSeconds < task.AudioSeconds {
		task.RemainingSeconds = task.ElapsedSeconds * (task.AudioSeconds - task.ProcessedSeconds) / task.ProcessedSeconds
	}
}
