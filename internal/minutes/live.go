package minutes

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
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
	Source string `json:"source"`
	Text   string `json:"text"`
	Draft  bool   `json:"draft,omitempty"`
}

type captionFrame struct{ mic, system []int16 }
type liveSession struct {
	frames  chan captionFrame
	skipped atomic.Bool
	ctx     context.Context
}

// feed takes ownership of a short copy only when the preview can keep up with capture.
func (s *liveSession) feed(mic, system []int16) {
	if s.ctx.Err() != nil {
		return
	}
	if len(s.frames) == cap(s.frames) {
		s.skipped.Store(true)
		return
	}
	select {
	case s.frames <- captionFrame{slices.Clone(mic), slices.Clone(system)}:
	default:
		s.skipped.Store(true)
	}
}

// startCaptions binds a non-blocking local preview to a recorder under a.mu.
func (a *App) startCaptions(id string) {
	initial := &liveView{MeetingID: id, State: "loading", Message: "正在加载本机 SenseVoice…"}
	cfg, err := a.settings()
	dir := a.resolveLocalModelDir("sensevoice", cfg)
	if err != nil || dir == "" {
		a.live.Store(&liveView{MeetingID: id, State: "error", Message: "未安装 SenseVoice，录音会继续保存。"})
		a.recording.bindLive(nil, func() { a.live.Store(nil) })
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	session := &liveSession{frames: make(chan captionFrame, 180), ctx: ctx}
	a.live.Store(initial)
	a.recording.bindLive(session.feed, func() { cancel(); a.live.Store(nil) })
	a.modelMu.Lock()
	a.modelUsers["sensevoice"]++
	a.modelWorkers.Add(1)
	a.modelMu.Unlock()
	go func() {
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
		decoder, closeWorker, err := a.liveDecoder(ctx, dir)
		if err == nil {
			defer closeWorker()
			publish(&liveView{MeetingID: id, State: "ready"})
			err = session.run(decoder, func(line captionLine) {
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
					view.Message = "字幕有延迟，完整原文请在会后转录。"
				}
				publish(view)
			})
		}
		if err != nil && ctx.Err() == nil {
			publish(&liveView{MeetingID: id, State: "error", Message: "实时字幕已中断，录音继续。请检查离线组件，结束后可重新转录。", Lines: current.Lines})
		}
	}()
}

type captionDecoder func([]int16) (string, error)

// liveDecoder uses a private pipe to a single local worker. It never sends microphone data to the network.
func (a *App) liveDecoder(ctx context.Context, dir string) (captionDecoder, func(), error) {
	var exe string
	if p, ok := a.ai.(*HTTPAI); ok {
		exe = p.NativeASR
	}
	exe, err := nativeWorker(exe)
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
		case frames := <-s.frames:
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
		if l.voice >= sampleRate/6 {
			text, err := decode(l.samples)
			if err != nil {
				return err
			}
			publish(captionLine{Source: l.source, Text: text, Draft: !final})
			l.last = len(l.samples)
		}
		if final {
			*l = captionLane{source: l.source}
		}
	}
	return nil
}
