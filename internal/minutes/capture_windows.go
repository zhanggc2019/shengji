package minutes

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/moutend/go-wca/pkg/wca"
)

const blockFrames = sampleRate / 50

var performanceCounter = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
var performanceFrequency = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")

type audioEndpoint struct {
	client  *wca.IAudioClient
	reader  *wca.IAudioCaptureClient
	packets []pcmPacket
}

type pcmPacket struct {
	start   int64
	samples []int16
}

// queryPerformance reads Windows' clock used by both capture endpoints.
func queryPerformance(proc *syscall.LazyProc) int64 {
	var value int64
	proc.Call(uintptr(unsafe.Pointer(&value)))
	return value
}

// toReferenceTime converts QPC ticks to the 100 ns units returned in WASAPI packets.
func toReferenceTime(ticks, frequency int64) int64 {
	return ticks/frequency*10_000_000 + ticks%frequency*10_000_000/frequency
}

// openEndpoint lets Windows convert the device format to our common 16 kHz PCM format.
func openEndpoint(en *wca.IMMDeviceEnumerator, flow uint32, id string) (*audioEndpoint, error) {
	device, err := selectedEndpoint(en, flow, id)
	if err != nil {
		return nil, err
	}
	defer device.Release()
	var client *wca.IAudioClient
	if err := device.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &client); err != nil {
		return nil, err
	}
	flags := uint32(wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY)
	if flow == wca.ERender {
		flags |= wca.AUDCLNT_STREAMFLAGS_LOOPBACK
	}
	format := wca.WAVEFORMATEX{
		WFormatTag: 1, NChannels: 1, NSamplesPerSec: sampleRate, NAvgBytesPerSec: sampleRate * 2, NBlockAlign: 2, WBitsPerSample: 16,
	}
	if err := client.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, flags, 2_000_000, 0, &format, nil); err != nil {
		client.Release()
		return nil, err
	}
	var reader *wca.IAudioCaptureClient
	if err := client.GetService(wca.IID_IAudioCaptureClient, &reader); err != nil {
		client.Release()
		return nil, err
	}
	if err := client.Start(); err != nil {
		reader.Release()
		client.Release()
		return nil, err
	}
	return &audioEndpoint{client: client, reader: reader}, nil
}

// close stops the endpoint on the COM thread that created it.
func (e *audioEndpoint) close() {
	e.client.Stop()
	e.reader.Release()
	e.client.Release()
}

// drain copies only pending packets and releases WASAPI buffers immediately.
func (e *audioEndpoint) drain(origin, now int64) error {
	for {
		var pending uint32
		if err := e.reader.GetNextPacketSize(&pending); err != nil || pending == 0 {
			return err
		}
		var data *byte
		var frames, flags uint32
		var timestamp uint64
		if err := e.reader.GetBuffer(&data, &frames, &flags, nil, &timestamp); err != nil {
			return err
		}
		start := (int64(timestamp) - origin) * sampleRate / 10_000_000
		if timestamp == 0 || flags&wca.AUDCLNT_BUFFERFLAGS_TIMESTAMP_ERROR != 0 {
			start = (now-origin)*sampleRate/10_000_000 - int64(frames)
			if n := len(e.packets); n > 0 {
				previous := e.packets[n-1]
				start = max(start, previous.start+int64(len(previous.samples)))
			}
		}
		if data != nil && frames > 0 && flags&wca.AUDCLNT_BUFFERFLAGS_SILENT == 0 {
			source := unsafe.Slice((*int16)(unsafe.Pointer(data)), int(frames))
			pcm := append([]int16(nil), source...)
			e.packets = append(e.packets, pcmPacket{start: start, samples: pcm})
		}
		if err := e.reader.ReleaseBuffer(frames); err != nil {
			return err
		}
	}
}

// block extracts one time-aligned block and fills gaps with silence.
func (e *audioEndpoint) block(start int64, dest []int16) {
	clear(dest)
	end := start + int64(len(dest))
	keep := e.packets[:0]
	for _, packet := range e.packets {
		packetEnd := packet.start + int64(len(packet.samples))
		left, right := max(start, packet.start), min(end, packetEnd)
		if left < right {
			copy(dest[left-start:right-start], packet.samples[left-packet.start:right-packet.start])
		}
		if packetEnd > end {
			keep = append(keep, packet)
		}
	}
	clear(e.packets[len(keep):])
	e.packets = keep
}

// captureStream is a single WASAPI endpoint on the Windows capture thread.
type captureStream interface {
	close()
	drain(origin, now int64) error
	block(start int64, dest []int16)
}

// captureLane keeps its output clock independent of an unplugged device.
type captureLane struct {
	stream    captureStream
	samples   []int16
	deviceID  string
	selected  string
	defaultID func() (string, error)
	open      func(string) (captureStream, error)
	nextCheck time.Time
}

// newCaptureLane configures a fixed selection or a dynamic default for one input.
func newCaptureLane(en *wca.IMMDeviceEnumerator, flow uint32, selected string) *captureLane {
	return &captureLane{
		samples:   make([]int16, blockFrames),
		selected:  selected,
		defaultID: func() (string, error) { return defaultEndpointID(en, flow) },
		open:      func(id string) (captureStream, error) { return openEndpoint(en, flow, id) },
	}
}

// close releases the active endpoint when recording ends or a device is replaced.
func (l *captureLane) close() {
	if l.stream != nil {
		l.stream.close()
		l.stream = nil
	}
}

// connect retries the selected device or follows the system default when it changes.
func (l *captureLane) connect(now time.Time) error {
	l.nextCheck = now.Add(time.Second)
	id := l.selected
	if id == "" {
		var err error
		if id, err = l.defaultID(); err != nil {
			l.close()
			return err
		}
	}
	if l.stream != nil && id == l.deviceID {
		return nil
	}
	l.close()
	stream, err := l.open(id)
	if err != nil {
		return err
	}
	l.deviceID, l.stream = id, stream
	return nil
}

// drain turns endpoint loss into a temporary gap and keeps the other input running.
func (l *captureLane) drain(origin, now int64, wall time.Time, stopping, suspended bool) bool {
	if l == nil {
		return true
	}
	if suspended {
		// Release the device and its buffered packets, including the jitter window.
		l.close()
		l.nextCheck = time.Time{}
		return true
	}
	if !stopping && !wall.Before(l.nextCheck) {
		_ = l.connect(wall)
	}
	if l.stream != nil && l.stream.drain(origin, now) != nil {
		l.close()
		l.nextCheck = wall.Add(time.Second)
	}
	return l.stream != nil
}

// block distinguishes an inactive source from an enabled source temporarily supplying silence.
func (l *captureLane) block(cursor int64) []int16 {
	if l == nil {
		return nil
	}
	if l.stream == nil {
		clear(l.samples)
	} else {
		l.stream.block(cursor, l.samples)
	}
	return l.samples
}

// reconnectWarning reports which of the enabled devices is temporarily silent.
func reconnectWarning(micOK, systemOK bool) string {
	switch {
	case !micOK && !systemOK:
		return "麦克风和播放设备已断开，正在重连"
	case !micOK:
		return "麦克风已断开，正在重连"
	case !systemOK:
		return "播放设备已断开，正在重连"
	default:
		return ""
	}
}

// WindowsCapture opens only the requested microphone and/or render loopback on one COM thread.
func WindowsCapture(ctx context.Context, options CaptureOptions, ready chan<- error, write func([]int16, []int16) error) error {
	return withAudioEnumerator(func(en *wca.IMMDeviceEnumerator) error {
		var mic, system *captureLane
		if !options.SystemOnly {
			mic = newCaptureLane(en, wca.ECapture, options.MicDevice)
			if err := mic.connect(time.Now()); err != nil {
				return fmt.Errorf("打开麦克风: %w", err)
			}
			defer mic.close()
		}
		if options.SystemAudio || options.SystemOnly {
			system = newCaptureLane(en, wca.ERender, options.SystemDevice)
			if err := system.connect(time.Now()); err != nil {
				return fmt.Errorf("打开系统回环: %w", err)
			}
			defer system.close()
		}
		frequency := queryPerformance(performanceFrequency)
		if frequency <= 0 {
			return errors.New("无法读取 Windows 音频时钟")
		}
		origin := toReferenceTime(queryPerformance(performanceCounter), frequency)
		ready <- nil
		return captureBlocks(ctx, mic, system, frequency, origin, write, options)
	})
}

// captureBlocks holds a short jitter buffer so the microphone and loopback share a timeline.
func captureBlocks(ctx context.Context, mic, system *captureLane, frequency, origin int64, write func([]int16, []int16) error, options CaptureOptions) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var cursor int64
	var lastWarning string
	emit := func(stopping bool) error {
		now := toReferenceTime(queryPerformance(performanceCounter), frequency)
		wall := time.Now()
		var micOff, systemOff bool
		if options.suspended != nil {
			micOff, systemOff = options.suspended()
		}
		micOK := mic.drain(origin, now, wall, stopping, micOff)
		systemOK := system.drain(origin, now, wall, stopping, systemOff)
		if message := reconnectWarning(micOK, systemOK); options.warning != nil && message != lastWarning {
			options.warning(message)
			lastWarning = message
		}
		target := (now - origin) * sampleRate / 10_000_000
		if !stopping {
			target -= sampleRate * 60 / 1000
		}
		for cursor+blockFrames <= target {
			if err := write(mic.block(cursor), system.block(cursor)); err != nil {
				return err
			}
			cursor += blockFrames
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return emit(true)
		case <-tick.C:
			if err := emit(false); err != nil {
				return err
			}
		}
	}
}
