package minutes

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"time"
)

const sampleRate = 16000
const maxPCMBytes = (1<<32 - 36 - 1) &^ 1

var errRecordingBusy = errors.New("已有录音或任务正在处理")
var errRecordState = errors.New("会议没有处于可执行该操作的录音状态")
var errNoAudio = errors.New("没有采集到可保存的音频")
var errNoCapture = errors.New("当前构建不支持本机音频采集")

// CaptureOptions controls mixing and the input sources used by the recorder.
type CaptureOptions struct {
	SystemAudio  bool   `json:"system_audio"`
	SystemOnly   bool   `json:"system_only"`
	MicDevice    string `json:"mic_device"`
	SystemDevice string `json:"system_device"`
	AutoGain     bool   `json:"auto_gain"`
	live         bool
	warning      func(string)
	suspended    func() (mic, system bool)
}

type captureDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type captureDeviceList struct {
	Microphones []captureDevice `json:"microphones"`
	Speakers    []captureDevice `json:"speakers"`
}

// Capture runs the native input until cancellation and reports startup readiness separately.
type Capture func(context.Context, CaptureOptions, chan<- error, func([]int16, []int16) error) error

// RecorderStatus describes the same capture clock to the native tray and web clients.
type RecorderStatus struct {
	MeetingID   string  `json:"meeting_id,omitempty"`
	State       string  `json:"state"`
	Seconds     float64 `json:"seconds"`
	MicPeak     float64 `json:"mic_peak"`
	SystemPeak  float64 `json:"system_peak"`
	SystemAudio bool    `json:"system_audio"`
	SystemOnly  bool    `json:"system_only"`
	MicMuted    bool    `json:"mic_muted"`
	Warning     string  `json:"warning,omitempty"`
	Error       string  `json:"error,omitempty"`
}

type recording struct {
	mu         sync.Mutex
	files      []*os.File // Playback mix, followed by optional microphone and loopback tracks.
	amount     uint32
	syncAt     time.Time
	options    CaptureOptions
	view       RecorderStatus
	cancel     context.CancelFunc
	done       chan struct{}
	runErr     error
	micGain    float64
	systemGain float64
	onFrames   func(mic, system []int16)
	onClose    func()
}

// bindLive attaches a non-blocking listener; the caller holds the application's recording lock.
func (r *recording) bindLive(onFrames func(mic, system []int16), onClose func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onFrames, r.onClose = onFrames, onClose
}

// setWarning reports an endpoint reconnect without terminating the other capture lane.
func (r *recording) setWarning(message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.view.Warning = message
}

// suspended tells the native capturer which devices to release until resumed.
func (r *recording) suspended() (mic, system bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	paused := r.view.State == "paused"
	return paused || r.view.MicMuted, paused
}

// wavHeader describes 16 kHz mono PCM, playable directly without a converter.
func wavHeader(size uint32) []byte {
	b := make([]byte, 44)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], 36+size)
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], sampleRate)
	binary.LittleEndian.PutUint32(b[28:], sampleRate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], size)
	return b
}

// gainFor smooths optional automatic gain without amplifying digital silence.
func gainFor(samples []int16, prior float64) float64 {
	if len(samples) == 0 {
		return prior
	}
	var sum float64
	for _, sample := range samples {
		v := float64(sample)
		sum += v * v
	}
	rms := math.Sqrt(sum / float64(len(samples)))
	if rms < 50 {
		return prior
	}
	return prior*0.9 + min(4, max(0.25, 2800/rms))*0.1
}

// peakLevel normalizes a block for the live peak display.
func peakLevel(samples []int16) float64 {
	var peak float64
	for _, sample := range samples {
		peak = max(peak, math.Abs(float64(sample)))
	}
	return peak / 32768
}

// padFrames preserves the shared clock when a device supplies a short block.
func padFrames(samples []int16, n int) []int16 {
	if len(samples) == n {
		return samples
	}
	padded := make([]int16, n)
	copy(padded, samples)
	return padded
}

// putSample clips amplified audio before converting it to little-endian PCM.
func putSample(pcm []byte, index int, sample float64) {
	binary.LittleEndian.PutUint16(pcm[index*2:], uint16(int16(min(32767, max(-32768, sample)))))
}

// appendFrames writes one aligned block without keeping the recording in RAM.
func (r *recording) appendFrames(mic, system []int16) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view.State == "paused" {
		return nil
	}
	if r.options.SystemOnly {
		mic = nil
	} else if !r.options.SystemAudio {
		system = nil
	}
	n := max(len(mic), len(system))
	if n == 0 {
		return nil
	}
	if uint64(r.amount)+uint64(n)*2 > maxPCMBytes {
		return errors.New("WAV 录音达到 4 GiB 上限")
	}
	if r.view.MicMuted {
		mic = nil
	}
	if !r.options.SystemOnly {
		mic = padFrames(mic, n)
	}
	if r.options.SystemAudio {
		system = padFrames(system, n)
	}
	r.view.MicPeak, r.view.SystemPeak = peakLevel(mic), peakLevel(system)
	if r.options.AutoGain {
		r.micGain = gainFor(mic, r.micGain)
		r.systemGain = gainFor(system, r.systemGain)
	}
	size := n * 2
	data := make([]byte, size*len(r.files))
	for i := range n {
		var local, remote float64
		if len(mic) != 0 {
			local = float64(mic[i]) * r.micGain
		}
		if len(system) != 0 {
			remote = float64(system[i]) * r.systemGain
		}
		mix := local + remote
		if len(r.files) == 3 {
			putSample(data[size:], i, local)
			putSample(data[2*size:], i, remote)
			mix /= 2
		}
		putSample(data, i, mix)
	}
	// Write the mix last so recovery can trim a partial block from the other tracks.
	for i := len(r.files) - 1; i >= 0; i-- {
		if _, err := r.files[i].Write(data[i*size : (i+1)*size]); err != nil {
			return err
		}
	}
	if r.onFrames != nil {
		r.onFrames(mic, system)
	}
	r.amount += uint32(size)
	r.view.Seconds = float64(r.amount) / (sampleRate * 2)
	if time.Since(r.syncAt) < time.Second {
		return nil
	}
	r.syncAt = time.Now()
	header := wavHeader(r.amount)
	for _, f := range r.files {
		if _, err := f.WriteAt(header, 0); err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			return err
		}
	}
	return nil
}

// startRecording reserves the audio device and creates the recovery file before accepting samples.
func (a *App) startRecording(m Meeting, options CaptureOptions) error {
	if a.capture == nil {
		return errNoCapture
	}
	if a.recording != nil || m.HasAudio {
		return errRecordingBusy
	}
	if m.LiveCount > 0 || len(m.Segments) > 0 {
		return errors.New("这条记录已有恢复的文字，请新建记录录音")
	}
	active, err := a.jobActive(m.ID)
	if err != nil {
		return err
	}
	if active {
		return errRecordingBusy
	}
	options.SystemAudio = options.SystemAudio || options.SystemOnly
	paths := a.recordingPaths(m.ID)
	if !options.SystemAudio || options.SystemOnly {
		paths = paths[:1]
	}
	r := &recording{
		options: options, done: make(chan struct{}), syncAt: time.Now(), micGain: 1, systemGain: 1,
		view: RecorderStatus{MeetingID: m.ID, State: "recording", SystemAudio: options.SystemAudio, SystemOnly: options.SystemOnly},
	}
	// Track the intent before creating files so startup crashes can be reconciled too.
	if err = a.prepareRecording(m); err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			if r.onClose != nil {
				r.onClose()
			}
			for _, f := range r.files {
				f.Close()
				os.Remove(f.Name())
			}
			_, _ = a.db.Exec("UPDATE meetings SET recording='error' WHERE id=?", m.ID)
			a.notify()
		}
	}()
	for _, path := range paths {
		f, openErr := os.OpenFile(path+".part", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if openErr != nil {
			return openErr
		}
		r.files = append(r.files, f)
		if _, err = f.Write(wavHeader(0)); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(a.ctx)
	r.cancel = cancel
	options.warning = r.setWarning
	options.suspended = r.suspended
	ready := make(chan error, 1)
	if options.live {
		a.startCaptions(r, m.ID)
	}
	go func() {
		defer close(r.done)
		r.runErr = a.capture(ctx, options, ready, r.appendFrames)
	}()
	select {
	case err = <-ready:
	case <-r.done:
		err = r.runErr
		if err == nil {
			err = errNoAudio
		}
	}
	if err != nil {
		cancel()
		<-r.done
		return err
	}
	keep = true
	a.recording = r
	a.notify()
	return nil
}

// togglePause serializes UI commands with frame writing and preserves a gapless timeline.
func (a *App) togglePause(id, from, to string) error {
	r := a.recording
	if r == nil || r.view.MeetingID != id {
		return errRecordState
	}
	select {
	case <-r.done:
		return errRecordState
	default:
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.view.State != from {
		return errRecordState
	}
	if _, err := a.db.Exec("UPDATE meetings SET recording=? WHERE id=?", to, id); err != nil {
		return err
	}
	r.view.State = to
	r.view.MicPeak, r.view.SystemPeak = 0, 0
	a.notify()
	return nil
}

// setMicMuted keeps loopback and the shared timeline running while suppressing local audio.
func (a *App) setMicMuted(id string, muted bool) error {
	r := a.recording
	if r == nil || r.view.MeetingID != id || r.options.SystemOnly {
		return errRecordState
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return errRecordState
	default:
	}
	r.view.MicMuted = muted
	r.view.MicPeak = 0
	return nil
}

// stopRecording ensures that a client can only stop the meeting it has open.
func (a *App) stopRecording(id string) error {
	if a.recording == nil || a.recording.view.MeetingID != id {
		return errRecordState
	}
	return a.finishRecording()
}

// finishRecording closes the capture before publishing a repaired WAV and database metadata.
func (a *App) finishRecording() error {
	r := a.recording
	r.mu.Lock()
	final := r.view
	r.mu.Unlock()
	final.State = "stopping"
	final.MicPeak, final.SystemPeak = 0, 0
	a.stopping.Store(&final)
	defer a.stopping.Store(nil)
	r.cancel()
	<-r.done
	if r.onClose != nil {
		r.onClose()
	}
	var closeErr error
	for _, f := range r.files {
		closeErr = errors.Join(closeErr, f.Close())
	}
	a.recording = nil
	defer a.notify()
	state := "stopped"
	if r.runErr != nil || closeErr != nil {
		state = "recovered"
	}
	return errors.Join(r.runErr, closeErr, a.publishWAV(r.view.MeetingID, state))
}

// recoverRecordings finishes partially written files left by an unclean exit.
func (a *App) recoverRecordings() error {
	if err := a.recoverDeletedAudio(); err != nil {
		return err
	}
	rows, err := a.db.Query("SELECT id FROM meetings WHERE recording IN ('recording','paused')")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		if !validID(id) {
			rows.Close()
			return fmt.Errorf("invalid meeting ID: %q", id)
		}
		ids = append(ids, id)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		if err = a.publishWAV(id, "recovered"); err != nil && !errors.Is(err, errNoAudio) {
			return err
		}
	}
	return nil
}

// liveRecording returns a small snapshot without querying SQLite.
func (a *App) liveRecording() RecorderStatus {
	if final := a.stopping.Load(); final != nil {
		return *final
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.recording
	if r == nil {
		return RecorderStatus{State: "idle"}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value := r.view
	select {
	case <-r.done:
		if r.runErr != nil {
			value.State = "error"
			value.Error = r.runErr.Error()
		}
	default:
	}
	return value
}
