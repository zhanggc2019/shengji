package minutes

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"
)

type recordingMark struct {
	ID      string  `json:"id"`
	Seconds float64 `json:"seconds"`
	Note    string  `json:"note"`
}

// readMarks attaches the meeting's recording-time bookmarks independently of any transcript.
func readMarks(tx *sql.Tx, m *Meeting) error {
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM transcript_undo WHERE meeting_id=?)", m.ID).Scan(&m.CanUndoEdit); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT id,seconds,note FROM recording_marks WHERE meeting_id=? ORDER BY seconds,rowid", m.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mark recordingMark
		if err := rows.Scan(&mark.ID, &mark.Seconds, &mark.Note); err != nil {
			return err
		}
		m.Marks = append(m.Marks, mark)
	}
	return rows.Err()
}

// mark takes the clock from the recorder so pauses and client clock drift never shift a bookmark.
func (a *App) mark(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note    string   `json:"note"`
		Seconds *float64 `json:"seconds"`
	}
	if r.Method != http.MethodDelete && r.ContentLength != 0 && !readJSON(w, r, &input) {
		return
	}
	input.Note = strings.TrimSpace(input.Note)
	if utf8.RuneCountInString(input.Note) > 160 {
		fail(w, 400, "重点说明最多 160 字")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	m, ok := a.lookup(w, r)
	if !ok {
		return
	}
	mark := recordingMark{ID: r.PathValue("mark"), Note: input.Note}
	if r.Method == http.MethodPost {
		mark.ID = newID()
		if rec := a.recording; rec != nil && rec.view.MeetingID == m.ID {
			rec.mu.Lock()
			mark.Seconds = rec.view.Seconds
			rec.mu.Unlock()
		} else if input.Seconds != nil && m.HasAudio && *input.Seconds >= 0 && *input.Seconds <= m.Duration {
			mark.Seconds = *input.Seconds
		} else {
			fail(w, 409, "请在录音或回听时标记重点")
			return
		}
		if _, err := a.db.Exec("INSERT INTO recording_marks VALUES(?,?,?,?)", mark.ID, m.ID, mark.Seconds, mark.Note); err != nil {
			serverFailure(w, err)
			return
		}
		a.notify()
		respond(w, 201, mark)
		return
	}
	statement, args := "DELETE FROM recording_marks WHERE meeting_id=? AND id=?", []any{m.ID, mark.ID}
	if r.Method == http.MethodPatch {
		statement, args = "UPDATE recording_marks SET note=? WHERE meeting_id=? AND id=?", []any{mark.Note, m.ID, mark.ID}
	}
	result, err := a.db.Exec(statement, args...)
	if err != nil {
		serverFailure(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		fail(w, 404, "重点不存在")
		return
	}
	a.notify()
	w.WriteHeader(204)
}

// storeEdit checkpoints the transcript in the same transaction as a speaker, echo or text correction.
func (a *App) storeEdit(m Meeting) error {
	raw, err := json.Marshal(m.Segments)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT OR REPLACE INTO transcript_undo SELECT id,segments FROM meetings WHERE id=?", m.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE meetings SET segments=? WHERE id=?", string(raw), m.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// undoEdit atomically restores the last manual edit while keeping the summary and audio intact.
func (a *App) undoEdit(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	m, ok := a.lookup(w, r)
	if !ok || !a.mutationAllowed(w, m.ID) {
		return
	}
	if !m.CanUndoEdit {
		fail(w, 409, "没有可撤销的修改")
		return
	}
	tx, err := a.db.Begin()
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE meetings SET segments=(SELECT segments FROM transcript_undo WHERE meeting_id=?) WHERE id=?", m.ID, m.ID); err == nil {
		_, err = tx.Exec("DELETE FROM transcript_undo WHERE meeting_id=?", m.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.notify()
	a.meeting(w, r)
}
