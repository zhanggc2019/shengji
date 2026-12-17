package minutes

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// liveView is immutable after publication. Drafts never replace a saved transcript.
type liveView struct {
	MeetingID string        `json:"meeting_id"`
	State     string        `json:"state"`
	Message   string        `json:"message,omitempty"`
	Lines     []captionLine `json:"lines,omitempty"`
}

type captionLine struct {
	start, end int64
	Source     string `json:"source"`
	Text       string `json:"text"`
	Draft      bool   `json:"draft,omitempty"`
}

type captionFrame struct {
	mic, system []int16
	offset      int64
}
type liveSession struct {
	offset  int64
	frames  chan captionFrame
	skipped atomic.Bool
	ctx     context.Context
}

// feed takes ownership of a short copy only when the preview can keep up with capture.
func (s *liveSession) feed(mic, system []int16) {
	if s.ctx.Err() != nil {
		return
	}
	offset := s.offset
	s.offset += int64(max(len(mic), len(system)))
	if len(s.frames) == cap(s.frames) {
		s.skipped.Store(true)
		return
	}
	select {
	case s.frames <- captionFrame{slices.Clone(mic), slices.Clone(system), offset}:
	default:
		s.skipped.Store(true)
	}
}

// quickLive serializes shortcut presses across windows and creates a record only after preflight.
func (a *App) quickLive(w http.ResponseWriter, r *http.Request) {
	var options CaptureOptions
	if !readJSON(w, r, &options) {
		return
	}
	if final := a.stopping.Load(); final != nil {
		respond(w, http.StatusOK, map[string]string{"meeting_id": final.MeetingID})
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.recording != nil {
		respond(w, http.StatusOK, map[string]string{"meeting_id": a.recording.view.MeetingID})
		return
	}
	if a.capture == nil {
		fail(w, http.StatusNotImplemented, errNoCapture.Error())
		return
	}
	if _, err := a.captionWorker(); err != nil {
		fail(w, http.StatusNotImplemented, "实时转录需要本机识别组件，请先安装声记离线版。")
		return
	}
	cfg, err := a.settings()
	if err != nil {
		serverFailure(w, err)
		return
	}
	if a.resolveLocalModelDir("sensevoice", cfg) == "" {
		respond(w, http.StatusConflict, map[string]string{"code": "sensevoice_required", "error": "请先下载 SenseVoice 模型"})
		return
	}
	if r.Context().Err() != nil {
		return
	}
	a.stopPreview()
	title := "实时转录 · " + time.Now().Format("01月02日 15:04:05")
	m, err := a.createMeeting(newID(), title, "", modeMeeting, 0)
	if err != nil {
		serverFailure(w, err)
		return
	}
	options.live = true
	if err = a.startRecording(m, options); err != nil {
		// Only this request's unrecorded draft can be discarded on device failure.
		if _, cleanupErr := a.db.Exec("DELETE FROM meetings WHERE id=? AND audio='' AND notes=''", m.ID); cleanupErr != nil {
			serverFailure(w, errors.Join(err, cleanupErr))
			return
		}
		a.notify()
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	respond(w, http.StatusCreated, map[string]string{"meeting_id": m.ID})
}

// startCaptions attaches a local decoder before the first PCM block and drains it after capture exits.
func (a *App) startCaptions(rec *recording, id string) {
	initial := &liveView{MeetingID: id, State: "loading", Message: "正在加载本机 SenseVoice…"}
	cfg, err := a.settings()
	dir := a.resolveLocalModelDir("sensevoice", cfg)
	if err != nil || dir == "" {
		a.live.Store(&liveView{MeetingID: id, State: "error", Message: "未安装 SenseVoice，录音会继续保存。"})
		rec.bindLive(nil, func() { a.markLiveIncomplete(id); a.live.Store(nil) })
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	session := &liveSession{frames: make(chan captionFrame, 180), ctx: ctx}
	a.live.Store(initial)
	done := make(chan struct{})
	rec.bindLive(session.feed, func() {
		close(session.frames)
		// A failed microphone preflight has no tail to decode.
		if session.offset == 0 {
			cancel()
		}
		select {
		case <-done:
		case <-time.After(6 * time.Second):
			session.skipped.Store(true)
			cancel()
			<-done
		}
		if session.skipped.Load() {
			a.markLiveIncomplete(id)
		}
		a.live.Store(nil)
	})
	a.modelMu.Lock()
	a.modelUsers["sensevoice"]++
	a.modelWorkers.Add(1)
	a.modelMu.Unlock()
	go func() {
		defer close(done)
		defer a.modelWorkers.Done()
		defer cancel()
		defer func() {
			a.modelMu.Lock()
			a.modelUsers["sensevoice"]--
			a.modelMu.Unlock()
		}()
		current := initial
		publish := func(next *liveView) {
			if a.live.CompareAndSwap(current, next) {
				current = next
			}
		}
		decoder, closeWorker, err := a.openDecoder(ctx, dir)
		if err == nil {
			defer closeWorker()
			publish(&liveView{MeetingID: id, State: "ready"})
			err = session.run(decoder, func(line captionLine) {
				if saveErr := a.saveCaption(id, line); saveErr != nil {
					if !session.skipped.Swap(true) {
						log.Printf("实时初稿写入失败: %v", saveErr)
					}
				}
				lines := make([]captionLine, 0, 9)
				for _, prev := range current.Lines {
					if prev.Source != line.Source || !prev.Draft {
						lines = append(lines, prev)
					}
				}
				if line.Text != "" {
					lines = append(lines, line)
				}
				view := &liveView{MeetingID: id, State: "ready", Lines: lines[max(0, len(lines)-8):]}
				if session.skipped.Load() {
					view.Message = "部分字幕未能保存，结束后可从录音生成正式原文。"
				}
				publish(view)
			})
		}
		if err != nil && ctx.Err() == nil {
			session.skipped.Store(true)
			publish(&liveView{MeetingID: id, State: "error", Message: "实时字幕已中断，录音继续。请检查离线组件，结束后可重新转录。", Lines: current.Lines})
		}
	}()
}

type captionDecoder func([]int16) (string, error)

// captionWorker resolves the same local executable for preflight and the live decoder.
func (a *App) captionWorker() (string, error) {
	var exe string
	if p, ok := a.ai.(*HTTPAI); ok {
		exe = p.NativeASR
	}
	return nativeWorker(exe)
}

// liveDecoder uses a private pipe to a single local worker. It never sends microphone data to the network.
func (a *App) liveDecoder(ctx context.Context, dir string) (captionDecoder, func(), error) {
	exe, err := a.captionWorker()
	if err != nil {
		return nil, nil, err
	}
	child, kill := context.WithCancel(ctx)
	cmd := exec.CommandContext(child, exe, "--live", "--family", "sensevoice", "--model-dir", dir)
	hideNativeConsole(cmd)
	cmd.Env = append(cmd.Environ(), "SHENGJI_ASR_THREADS=2")
	in, err := cmd.StdinPipe()
	if err != nil {
		kill()
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		kill()
		in.Close()
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		kill()
		in.Close()
		out.Close()
		return nil, nil, err
	}
	closeWorker := func() { kill(); _ = in.Close(); _ = cmd.Wait() }
	decoder := json.NewDecoder(out)
	var status string
	timer := time.AfterFunc(45*time.Second, kill)
	err = decoder.Decode(&status)
	timer.Stop()
	if err != nil || status != "ready" {
		closeWorker()
		return nil, nil, errors.New("字幕组件未就绪")
	}
	decode := func(samples []int16) (string, error) {
		timer := time.AfterFunc(15*time.Second, kill)
		defer timer.Stop()
		return requestCaption(in, decoder, samples)
	}
	return decode, closeWorker, nil
}

// requestCaption sends one length-delimited PCM window and reads a single JSON-escaped line.
func requestCaption(w io.Writer, d *json.Decoder, samples []int16) (string, error) {
	if err := binary.Write(w, binary.LittleEndian, uint32(len(samples))); err != nil {
		return "", err
	}
	if err := binary.Write(w, binary.LittleEndian, samples); err != nil {
		return "", err
	}
	var line string
	err := d.Decode(&line)
	return strings.TrimSpace(line), err
}

type captionLane struct {
	offset            int64
	source            string
	samples           []int16
	tail, voice, last int
}

// run separates the two inputs, reducing draft frequency when inference lags behind the recording.
func (s *liveSession) run(decode captionDecoder, publish func(captionLine)) error {
	mic, system := captionLane{source: "mic"}, captionLane{source: "system"}
	for {
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case frames, ok := <-s.frames:
			if !ok {
				return errors.Join(mic.flush(decode, publish), system.flush(decode, publish))
			}
			// Dropped frames still exist in the WAV. Never splice speech across the missing interval.
			if len(frames.mic) > 0 && frames.offset != mic.offset {
				if err := mic.flush(decode, publish); err != nil {
					return err
				}
				mic.offset = frames.offset
			}
			if len(frames.system) > 0 && frames.offset != system.offset {
				if err := system.flush(decode, publish); err != nil {
					return err
				}
				system.offset = frames.offset
			}
			draft := len(s.frames) < cap(s.frames)/4
			if err := mic.add(frames.mic, draft, decode, publish); err != nil {
				return err
			}
			if err := system.add(frames.system, draft, decode, publish); err != nil {
				return err
			}
		}
	}
}

// emit uses sample positions rather than wall time so pauses and inference latency cannot shift playback.
func (l *captionLane) emit(draft bool, decode captionDecoder, publish func(captionLine)) error {
	if l.voice < sampleRate/6 {
		return nil
	}
	text, err := decode(l.samples)
	if err != nil {
		return err
	}
	publish(captionLine{Source: l.source, Text: text, Draft: draft, start: l.offset - int64(len(l.samples)), end: l.offset - int64(l.tail)})
	l.last = len(l.samples)
	return nil
}

// flush commits even a short last phrase without requiring trailing silence.
func (l *captionLane) flush(decode captionDecoder, publish func(captionLine)) error {
	err := l.emit(false, decode, publish)
	*l = captionLane{source: l.source, offset: l.offset}
	return err
}

// add keeps a short pre-roll, revises a draft during speech, and commits at a pause or window limit.
func (l *captionLane) add(samples []int16, draft bool, decode captionDecoder, publish func(captionLine)) error {
	const frame = sampleRate / 50
	for len(samples) > 0 {
		n := min(len(samples), frame)
		part := samples[:n]
		samples = samples[n:]
		var energy int64
		for _, v := range part {
			energy += int64(v) * int64(v)
		}
		l.samples = append(l.samples, part...)
		l.offset += int64(n)
		if energy > int64(n)*110*110 {
			l.voice += n
			l.tail = 0
		} else if l.voice == 0 {
			if len(l.samples) > sampleRate/5 {
				l.samples = l.samples[n:]
			}
			continue
		} else {
			l.tail += n
		}
		final := l.tail >= sampleRate/2 || len(l.samples) >= sampleRate*8
		if !final && (!draft || len(l.samples)-l.last < sampleRate*3/2) {
			continue
		}
		if final {
			if err := l.flush(decode, publish); err != nil {
				return err
			}
		} else if err := l.emit(true, decode, publish); err != nil {
			return err
		}
	}
	return nil
}
