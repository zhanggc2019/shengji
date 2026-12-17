package minutes

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

type audioPreview struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// stop is safe to call from the HTTP stream and an incoming recording request concurrently.
func (p *audioPreview) stop() {
	p.cancel()
	<-p.done
}

// stopPreview is called with a.mu held, releasing endpoints before a real session starts.
func (a *App) stopPreview() {
	if p := a.preview; p != nil {
		p.stop()
		a.preview = nil
	}
}

// finishPreview releases a disconnected client without clearing a newer preview.
func (a *App) finishPreview(p *audioPreview) {
	p.stop()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.preview == p {
		a.preview = nil
	}
}

// audioDevices restricts local device names and identifiers to the desktop and loopback UI.
func (a *App) audioDevices(w http.ResponseWriter, r *http.Request) {
	if !canManageCredentials(r) {
		fail(w, 403, "请在本机查看音频设备")
		return
	}
	devices, err := captureDevices()
	if err != nil {
		fail(w, 503, "无法读取设备列表，请检查系统音频设置")
		return
	}
	respond(w, 200, devices)
}

// checkAudio streams peak levels only. The preview is bounded and never creates a recording.
func (a *App) checkAudio(w http.ResponseWriter, r *http.Request) {
	if !canManageCredentials(r) {
		fail(w, 403, "请在本机检查设备")
		return
	}
	var opts CaptureOptions
	if !readJSON(w, r, &opts) {
		return
	}
	if a.capture == nil {
		fail(w, 501, errNoCapture.Error())
		return
	}
	a.mu.Lock()
	if a.recording != nil || a.ctx.Err() != nil {
		a.mu.Unlock()
		fail(w, 409, "正在录音，无法试音")
		return
	}
	a.stopPreview()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	detach := context.AfterFunc(a.ctx, cancel)
	defer detach()
	p := &audioPreview{cancel: cancel, done: make(chan struct{})}
	defer a.finishPreview(p)
	a.preview = p
	var mu sync.Mutex
	var level struct {
		Mic     float64 `json:"mic"`
		System  float64 `json:"system"`
		Warning string  `json:"warning,omitempty"`
	}
	opts.warning = func(message string) { mu.Lock(); level.Warning = message; mu.Unlock() }
	opts.SystemAudio = opts.SystemAudio || opts.SystemOnly
	ready := make(chan error, 1)
	var captureErr error
	go func() {
		defer close(p.done)
		captureErr = a.capture(ctx, opts, ready, func(mic, system []int16) error {
			mu.Lock()
			level.Mic = max(level.Mic, peakLevel(mic))
			level.System = max(level.System, peakLevel(system))
			mu.Unlock()
			return ctx.Err()
		})
	}()
	a.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	encoder := json.NewEncoder(w)
	started := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.done:
			// A failing driver may report startup through ready just before returning.
			if captureErr == nil && !started {
				select {
				case captureErr = <-ready:
				default:
				}
			}
			if ctx.Err() == nil && captureErr != nil {
				_ = encoder.Encode(map[string]string{"error": captureErr.Error()})
			}
			return
		case err := <-ready:
			if err != nil {
				_ = encoder.Encode(map[string]string{"error": err.Error()})
				return
			}
			started = true
		case <-ticker.C:
			if !started {
				continue
			}
			mu.Lock()
			snapshot := level
			level.Mic, level.System = 0, 0
			mu.Unlock()
			if encoder.Encode(snapshot) != nil || http.NewResponseController(w).Flush() != nil {
				return
			}
		}
	}
}
