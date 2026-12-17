package minutes

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
)

// jobRef scopes a running provider call to its meeting even if SQLite reuses a deleted row ID.
type jobRef struct {
	meeting string
	id      int64
}

// cancelJob marks one exact job terminal before interrupting the provider, including for slow remote calls.
func (a *App) cancelJob(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("job"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, 400, "任务编号无效")
		return
	}
	result, err := a.db.Exec(`UPDATE jobs SET state='cancelled',error='' WHERE id=? AND meeting_id=?
  AND state IN ('queued','running')`, id, r.PathValue("id"))
	if err != nil {
		serverFailure(w, err)
		return
	}
	if count, _ := result.RowsAffected(); count != 1 {
		fail(w, 409, "该任务已结束，请刷新后查看")
		return
	}
	if cancel, ok := a.jobCancels.Load(jobRef{r.PathValue("id"), id}); ok {
		cancel.(context.CancelFunc)()
	}
	a.notify()
	w.WriteHeader(http.StatusNoContent)
}

// restoreTranscript restores one previous result including manual speaker edits and its matching summary.
func (a *App) restoreTranscript(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := r.PathValue("id")
	job, err := strconv.ParseInt(r.PathValue("job"), 10, 64)
	if err != nil || job <= 0 {
		fail(w, 400, "版本编号无效")
		return
	}
	if !a.mutationAllowed(w, id) {
		return
	}
	tx, err := a.db.Begin()
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	var segments, summary string
	err = tx.QueryRow("DELETE FROM transcript_backup WHERE meeting_id=? AND job_id=? RETURNING segments,summary", id, job).Scan(&segments, &summary)
	if err == sql.ErrNoRows {
		fail(w, 409, "上一版原文已变更，请刷新后再试")
		return
	}
	if err == nil {
		_, err = tx.Exec("UPDATE meetings SET segments=?,summary=? WHERE id=?", segments, summary, id)
	}
	if err == nil {
		_, err = tx.Exec("DELETE FROM transcript_undo WHERE meeting_id=?", id)
	}
	if err == nil {
		// Revert the source job as well so model and timing details match the restored transcript.
		_, err = tx.Exec("UPDATE jobs SET state='reverted' WHERE meeting_id=? AND id>=? AND state='completed'", id, job)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.notify()
	w.WriteHeader(http.StatusNoContent)
}
