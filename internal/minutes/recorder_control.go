package minutes

// RecorderSnapshot reads the current capture without depending on a visible webview.
func (a *App) RecorderSnapshot() RecorderStatus {
	return a.liveRecording()
}

// saveMark persists an instant on the audio clock and refreshes all windows.
func (a *App) saveMark(id string, mark recordingMark) error {
	if _, err := a.db.Exec("INSERT INTO recording_marks VALUES(?,?,?,?)", mark.ID, id, mark.Seconds, mark.Note); err != nil {
		return err
	}
	a.notify()
	return nil
}

// ControlRecorder applies a native menu action only to the recording that created the menu.
func (a *App) ControlRecorder(id, action string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.recording
	if r == nil || r.view.MeetingID != id {
		return errRecordState
	}
	switch action {
	case "pause":
		return a.togglePause(id, "recording", "paused")
	case "resume":
		return a.togglePause(id, "paused", "recording")
	case "stop":
		return a.stopRecording(id)
	case "mark":
		r.mu.Lock()
		seconds := r.view.Seconds
		r.mu.Unlock()
		return a.saveMark(id, recordingMark{ID: newID(), Seconds: seconds})
	}
	return errRecordState
}
