package minutes

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// recordingPaths uses the original playable WAV as the commit point for both optional tracks.
func (a *App) recordingPaths(id string) []string {
	base := filepath.Join(a.dir, "audio", id)
	return []string{base + ".wav", base + ".mic.wav", base + ".system.wav"}
}

// recordingTracks returns only complete pairs matching the duration of the saved mix.
func (a *App) recordingTracks(id string) (mic, system string) {
	if !validID(id) {
		return "", ""
	}
	paths := a.recordingPaths(id)
	var size int64
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 44 || info.Size()%2 != 0 {
			return "", ""
		}
		if size != 0 && info.Size() != size {
			return "", ""
		}
		size = info.Size()
	}
	return paths[1], paths[2]
}

// repairWAV repairs metadata and handles a crash between renaming one file and the next.
func repairWAV(target string, expected int64) (int64, error) {
	staged := target + ".part"
	f, err := os.OpenFile(staged, os.O_RDWR, 0600)
	hasStage := err == nil
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.OpenFile(target, os.O_RDWR, 0600)
	}
	if errors.Is(err, os.ErrNotExist) {
		return 0, errNoAudio
	}
	if err != nil {
		return 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return 0, err
	}
	size := max(0, info.Size()-44) &^ 1
	if size == 0 {
		f.Close()
		if hasStage {
			_ = os.Remove(staged)
		}
		return 0, errNoAudio
	}
	if expected != 0 {
		// A short track cannot safely be used to transcribe the full meeting.
		if size < expected {
			f.Close()
			return 0, errors.New("独立音轨不完整，转录将使用混合音频")
		}
		size = expected
	}
	if uint64(size) > maxPCMBytes {
		f.Close()
		return 0, errors.New("录音超出 WAV 大小上限")
	}
	if err = f.Truncate(size + 44); err == nil {
		_, err = f.WriteAt(wavHeader(uint32(size)), 0)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return 0, err
	}
	if hasStage {
		if err = os.Rename(staged, target); err != nil {
			return 0, err
		}
	}
	return size, nil
}

// publishWAV makes the meeting playable even when an optional source file was interrupted.
func (a *App) publishWAV(id, state string) error {
	paths := a.recordingPaths(id)
	size, err := repairWAV(paths[0], 0)
	if errors.Is(err, errNoAudio) {
		for _, path := range paths[1:] {
			if removeErr := os.Remove(path + ".part"); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, removeErr)
			}
		}
		_, updateErr := a.db.Exec("UPDATE meetings SET recording='error' WHERE id=?", id)
		return errors.Join(err, updateErr)
	}
	if err != nil {
		return err
	}
	for _, path := range paths[1:] {
		if _, err = repairWAV(path, size); err != nil && !errors.Is(err, errNoAudio) {
			log.Printf("保存独立音轨失败: %v", err)
			state = "recovered"
		}
	}
	_, err = a.db.Exec("UPDATE meetings SET recording=?,audio=?,duration=? WHERE id=?", state, filepath.Base(paths[0]), float64(size)/(sampleRate*2), id)
	return err
}

// deleteRecording stages all source files and restores them together if the SQL delete fails.
func (a *App) deleteRecording(m Meeting) (err error) {
	if !validID(m.ID) || (m.HasAudio && (!filepath.IsLocal(m.audio) || filepath.Base(m.audio) != m.audio)) {
		return fmt.Errorf("无效的录音路径: %q", m.audio)
	}
	paths := a.recordingPaths(m.ID)
	if m.HasAudio && filepath.Base(paths[0]) != m.audio {
		paths = append(paths, filepath.Join(a.dir, "audio", m.audio))
	}
	var moved []string
	defer func() {
		for _, path := range moved {
			if err != nil {
				err = errors.Join(err, os.Rename(path+".delete", path))
			} else if removeErr := os.Remove(path + ".delete"); removeErr != nil {
				log.Printf("删除暂存音频失败: %v", removeErr)
			}
		}
	}()
	for _, path := range paths {
		for _, candidate := range []string{path, path + ".part"} {
			if moveErr := os.Rename(candidate, candidate+".delete"); moveErr == nil {
				moved = append(moved, candidate)
			} else if !errors.Is(moveErr, os.ErrNotExist) {
				return moveErr
			}
		}
	}
	_, err = a.db.Exec("DELETE FROM meetings WHERE id=?", m.ID)
	return err
}

// recoverDeletedAudio uses SQLite's committed state to finish or roll back a crashed deletion.
func (a *App) recoverDeletedAudio() error {
	dir := filepath.Join(a.dir, "audio")
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		name, staged := strings.CutSuffix(file.Name(), ".delete")
		if !staged || !file.Type().IsRegular() {
			continue
		}
		id, suffix, _ := strings.Cut(strings.TrimSuffix(name, ".part"), ".")
		if !validID(id) {
			continue
		}
		// Only touch the app's generated audio names, even in a user-selected library.
		switch suffix {
		case "wav", "mic.wav", "system.wav", "mp3", "m4a", "ogg", "opus", "flac", "webm":
		default:
			continue
		}
		var keep bool
		if err = a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM meetings WHERE id=?)", id).Scan(&keep); err != nil {
			return err
		}
		path := filepath.Join(dir, name)
		if !keep {
			if err = os.Remove(path + ".delete"); err != nil {
				log.Printf("清理已删除录音失败: %v", err)
			}
		} else if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			if err = os.Rename(path+".delete", path); err != nil {
				return err
			}
		}
	}
	return nil
}
