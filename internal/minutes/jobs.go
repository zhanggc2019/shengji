package minutes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/zhanggc2019/shengji/internal/transcript"
)

// AI implements the two provider operations used by the durable worker.
type AI interface {
	Transcribe(context.Context, Settings, string, string) ([]Segment, error)
	Summarize(context.Context, Settings, []Segment) (string, error)
}

// jobActive checks whether a meeting is being modified by the worker.
func (a *App) jobActive(id string) (bool, error) {
	var active bool
	err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE meeting_id=? AND state IN ('queued','running'))", id).Scan(&active)
	return active, err
}

// nextJob claims the oldest queued request of this kind before running external I/O.
func (a *App) nextJob(kind string) (Job, error) {
	var j Job
	err := a.db.QueryRowContext(a.ctx, `UPDATE jobs SET state='running' WHERE id=(SELECT id FROM jobs WHERE state='queued' AND kind=? ORDER BY id LIMIT 1)
		RETURNING id,meeting_id,kind,state,language,error,config`, kind).Scan(&j.ID, &j.MeetingID, &j.Kind, &j.State, &j.Language, &j.Error, &j.config)
	return j, err
}

// work runs a bounded pool for transcription and a separate worker for summaries.
func (a *App) work() {
	defer close(a.done)
	var workers sync.WaitGroup
	for range cap(a.asrSlot) {
		workers.Go(func() { a.workKind("transcription", a.asrWake) })
	}
	workers.Go(func() { a.workKind("summary", a.summaryWake) })
	workers.Wait()
}

// workKind drains one queue and waits when there are no jobs of its kind.
func (a *App) workKind(kind string, wake <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for a.ctx.Err() == nil {
		err := a.runNextJob(kind)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) && a.ctx.Err() == nil {
			log.Printf("处理任务失败: %v", err)
		}
		select {
		case <-a.ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
		}
	}
}

// runNextJob claims a transcription only when a slot shared with direct ASR is available.
func (a *App) runNextJob(kind string) error {
	if kind == "transcription" {
		if err := a.acquireASR(a.ctx); err != nil {
			return err
		}
		defer func() { <-a.asrSlot }()
	}
	job, err := a.nextJob(kind)
	if err != nil {
		return err
	}
	if kind == "transcription" {
		a.transcriptions.start(job.ID)
		defer a.transcriptions.finish(job.ID)
	}
	a.revision.Add(1)
	defer a.revision.Add(1)
	if err := a.runJob(job); err != nil {
		return fmt.Errorf("任务 %d: %w", job.ID, err)
	}
	return nil
}

// runJob validates the provider result before replacing any existing transcript or summary.
func (a *App) runJob(job Job) error {
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	key := jobRef{job.MeetingID, job.ID}
	a.jobCancels.Store(key, cancel)
	defer a.jobCancels.Delete(key)
	// A queued request can be cancelled after claim but before the worker registers its context.
	var running bool
	if err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM jobs WHERE id=? AND meeting_id=? AND state='running')", job.ID, job.MeetingID).Scan(&running); err != nil || !running {
		return err
	}
	m, err := a.getMeeting(job.MeetingID)
	var segments []Segment
	var summary string
	if err == nil {
		var config Settings
		if job.config == "" {
			config, err = a.settings()
			config.AfterRecording = ""
			if err == nil {
				var snapshot []byte
				snapshot, err = json.Marshal(config)
				job.config = string(snapshot)
			}
		} else {
			err = json.Unmarshal([]byte(job.config), &config)
		}
		if err == nil {
			switch job.Kind {
			case "transcription":
				if isLegacyASR(config.ASRProvider) {
					err = errors.New("原转录服务已移除，请在「模型设置」选择转录服务后重新生成")
					break
				}
				if !m.HasAudio {
					err = errors.New("没有可转录的音频")
					break
				}
				config.asrProgress = func(progress transcript.Progress) { a.transcriptions.update(job.ID, progress) }
				var elapsed int64
				segments, elapsed, err = a.transcribeMeeting(ctx, config, m, job.Language)
				job.TranscriptionMetrics = &TranscriptionMetrics{AudioSeconds: m.Duration, ElapsedMS: elapsed}
				if m.Mode == modeTranscript {
					for i := range segments {
						segments[i].Speaker = ""
						segments[i].Source = ""
						segments[i].Echo = false
					}
				}
				if err == nil && len(segments) == 0 {
					err = errors.New("转录服务没有返回可用文本")
				}
			case "summary":
				config.summaryKey, err = a.credential(config.summaryCredentialScope())
				if err != nil {
					break
				}
				summary, err = a.ai.Summarize(ctx, config, m.Segments)
				if err == nil && summary == "" {
					err = errors.New("模型没有返回摘要")
				}
			default:
				err = fmt.Errorf("未知任务类型 %q", job.Kind)
			}
		}
	}
	if a.ctx.Err() != nil {
		_, err = a.db.Exec("UPDATE jobs SET state='queued' WHERE id=? AND meeting_id=? AND state='running'", job.ID, job.MeetingID)
		return err
	}
	if err != nil {
		_, updateErr := a.db.Exec("UPDATE jobs SET state='failed',error=? WHERE id=? AND meeting_id=? AND state='running'", err.Error(), job.ID, job.MeetingID)
		return updateErr
	}
	return a.commitJob(job, segments, summary)
}

// commitJob persists the result and terminal status in the same transaction.
func (a *App) commitJob(job Job, segments []Segment, summary string) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The transaction owns the result only if cancellation has not already won.
	var seconds, elapsed any
	if metrics := job.TranscriptionMetrics; metrics != nil {
		seconds, elapsed = metrics.AudioSeconds, metrics.ElapsedMS
	}
	result, err := tx.Exec("UPDATE jobs SET state='completed',error='',config=?,audio_seconds=?,elapsed_ms=? WHERE id=? AND meeting_id=? AND state='running'",
		job.config, seconds, elapsed, job.ID, job.MeetingID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if job.Kind == "transcription" {
		if _, err = tx.Exec(`INSERT OR REPLACE INTO transcript_backup(meeting_id,job_id,segments,summary)
			SELECT id,?,segments,summary FROM meetings WHERE id=? AND segments!='[]'`, job.ID, job.MeetingID); err != nil {
			return err
		}
		var data []byte
		data, err = json.Marshal(segments)
		if err == nil {
			_, err = tx.Exec("UPDATE meetings SET segments=?,summary='' WHERE id=?", string(data), job.MeetingID)
		}
		if err == nil {
			_, err = tx.Exec("DELETE FROM transcript_undo WHERE meeting_id=?", job.MeetingID)
		}
	} else {
		_, err = tx.Exec("UPDATE meetings SET summary=? WHERE id=?", summary, job.MeetingID)
	}
	if err != nil {
		return err
	}
	// Complete the first job before inserting its successor under the one-active-job constraint.
	if job.Kind == "transcription" {
		var cfg Settings
		if err = json.Unmarshal([]byte(job.config), &cfg); err != nil {
			return err
		}
		if cfg.AfterRecording == "summary" {
			if _, err = tx.Exec(`INSERT INTO jobs(meeting_id,kind,config)
				SELECT id,'summary',? FROM meetings WHERE id=? AND mode='meeting'`, job.config, job.MeetingID); err != nil {
				return err
			}
		}
	}
	if err = tx.Commit(); err == nil {
		a.notify()
	}
	return err
}
