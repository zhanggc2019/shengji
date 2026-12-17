package minutes

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
)

// markLiveIncomplete warns about a failed worker or dropped frames even after a restart.
func (a *App) markLiveIncomplete(id string) {
	if _, err := a.db.Exec("UPDATE recording_plans SET incomplete=1 WHERE meeting_id=?", id); err != nil {
		log.Printf("记录实时转录中断失败: %v", err)
	}
}

// prepareRecording freezes the user's processing choice before capture, including for crash recovery.
func (a *App) prepareRecording(m Meeting) error {
	cfg, err := a.settings()
	if err != nil {
		return err
	}
	var snapshot string
	if cfg.AfterRecording != "" {
		if m.Mode == modeTranscript {
			cfg.AfterRecording = "transcribe"
		}
		cfg.Diarize = cfg.Diarize && m.Mode == modeMeeting && cfg.ASRProvider == "sherpa"
		cfg.SummaryPrompt = ""
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		snapshot = string(raw)
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE meetings SET recording='recording' WHERE id=?", m.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM live_lines WHERE meeting_id=?", m.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO recording_plans(meeting_id,action,config) VALUES(?,?,?)", m.ID, cfg.AfterRecording, snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

// saveCaption replaces only revisions of the same utterance. Empty model output cannot erase a usable draft.
func (a *App) saveCaption(id string, line captionLine) error {
	if line.Text == "" {
		return nil
	}
	_, err := a.db.Exec(`INSERT INTO live_lines(meeting_id,start_sample,source,end_sample,text,partial)
  VALUES(?,?,?,?,?,?) ON CONFLICT(meeting_id,start_sample,source) DO UPDATE SET
  end_sample=excluded.end_sample,text=excluded.text,partial=excluded.partial WHERE live_lines.partial=1`,
		id, line.start, line.Source, line.end, line.Text, line.Draft)
	return err
}

// readDraft orders both channels on the recording clock and clips interrupted recovery at the WAV boundary.
func readDraft(tx *sql.Tx, id, mode string, limit int64) ([]Segment, error) {
	rows, err := tx.Query("SELECT start_sample,end_sample,source,text FROM live_lines WHERE meeting_id=? ORDER BY start_sample,source", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lines := []Segment{}
	for rows.Next() {
		var start, end int64
		var line Segment
		if err = rows.Scan(&start, &end, &line.Source, &line.Text); err != nil {
			return nil, err
		}
		if limit > 0 {
			end = min(limit, end)
		}
		if end <= start {
			continue
		}
		line.Start = float64(start) / sampleRate
		line.End = float64(end) / sampleRate
		if mode == modeTranscript {
			line.Source = ""
		} else if line.Source == "system" {
			line.Speaker = "远端"
		} else {
			line.Speaker = "本地"
		}
		lines = append(lines, line)
	}
	if mode == modeMeeting {
		mergeTracks(lines)
	}
	return lines, rows.Err()
}

// liveDraft provides the original live result independently of later edits and model runs.
func (a *App) liveDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tx, err := a.db.Begin()
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	var mode string
	if err = tx.QueryRow("SELECT mode FROM meetings WHERE id=?", id).Scan(&mode); err == sql.ErrNoRows {
		fail(w, 404, "记录不存在")
		return
	} else if err != nil {
		serverFailure(w, err)
		return
	}
	lines, err := readDraft(tx, id, mode, 0)
	if err != nil {
		serverFailure(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		serverFailure(w, err)
		return
	}
	respond(w, 200, lines)
}

// commitRecording publishes the playable audio, its draft and the optional first job atomically.
// A restart between the file rename and this transaction retries only unpublished recordings.
func (a *App) commitRecording(id, state, audio string, samples int64) error {
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mode, config string
	err = tx.QueryRow(`SELECT m.mode,COALESCE(p.config,'') FROM meetings m
  LEFT JOIN recording_plans p ON p.meeting_id=m.id
  WHERE m.id=? AND m.recording IN ('recording','paused') AND m.audio=''`, id).Scan(&mode, &config)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	lines, err := readDraft(tx, id, mode, samples)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE meetings SET recording=?,audio=?,duration=?,
  segments=CASE WHEN segments='[]' THEN ? ELSE segments END WHERE id=?`,
		state, audio, float64(samples)/sampleRate, string(raw), id); err != nil {
		return err
	}
	if config != "" && audio != "" {
		if _, err = tx.Exec("INSERT INTO jobs(meeting_id,kind,config) VALUES(?,'transcription',?)", id, config); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`UPDATE recording_plans SET action='',config='',incomplete=incomplete OR EXISTS(
  SELECT 1 FROM live_lines WHERE meeting_id=? AND (partial=1 OR ?!='stopped')) WHERE meeting_id=?`, id, state, id); err != nil {
		return err
	}
	return tx.Commit()
}
