package minutes

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var errMediaUnavailable = errors.New("提取视频音轨需要 FFmpeg。请按「FFmpeg 安装指引」检查配置，再点击「重新检测」。")
var errDecodedTooLarge = errors.New("提取出的音频超过 2 GiB。请把视频分段后重新导入。")

const maxAudioImportBytes int64 = 2 << 30
const maxVideoImportBytes int64 = 4 << 30
const maxImportRequestBytes = maxVideoImportBytes + (1 << 20)
const importRequestSizeError = "上传请求过大。单个视频最大 4 GiB，单个音频最大 2 GiB，请拆分文件后分别导入。"
const importReadError = "上传过程中未能读完文件。请确认原文件可正常打开，重新选择后再试。"
const importWriteError = "无法将音频或视频写入会议库。请检查会议库所在磁盘的可用空间和写入权限。"

// audioType validates audio and video containers by both name and signature.
func audioType(name string, head []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	has := func(prefix string) bool { return bytes.HasPrefix(head, []byte(prefix)) }
	switch ext {
	case ".wav":
		if len(head) >= 12 && has("RIFF") && string(head[8:12]) == "WAVE" {
			return ext
		}
	case ".mp3":
		if has("ID3") || (len(head) >= 2 && head[0] == 0xff && head[1]&0xe0 == 0xe0) {
			return ext
		}
	case ".m4a", ".mp4":
		if len(head) >= 8 && string(head[4:8]) == "ftyp" {
			return ext
		}
	case ".mov", ".m4v":
		if len(head) >= 8 {
			switch string(head[4:8]) {
			case "ftyp", "moov", "mdat", "wide", "free":
				return ext
			}
		}
	case ".ogg", ".opus":
		if has("OggS") {
			return ext
		}
	case ".flac":
		if has("fLaC") {
			return ext
		}
	case ".webm", ".mkv":
		if has("\x1a\x45\xdf\xa3") {
			return ext
		}
	case ".avi":
		if len(head) >= 12 && has("RIFF") && string(head[8:12]) == "AVI " {
			return ext
		}
	}
	return ""
}

// waveDuration estimates standard PCM WAV duration for the meeting list.
func waveDuration(head []byte, size int64) float64 {
	if len(head) < 44 || string(head[12:16]) != "fmt " || string(head[36:40]) != "data" {
		return 0
	}
	rate := binary.LittleEndian.Uint32(head[28:])
	if rate == 0 {
		return 0
	}
	return float64(min(int64(binary.LittleEndian.Uint32(head[40:])), max(0, size-44))) / float64(rate)
}

// upload streams a bounded file to local storage and publishes the meeting only after the file is durable.
func (a *App) upload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > maxImportRequestBytes {
		fail(w, http.StatusRequestEntityTooLarge, importRequestSizeError)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImportRequestBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, "请选择一个音频或视频文件")
		return
	}
	id := newID()
	var title, filename, saved, mode string
	var duration float64
	var requestTooLarge *http.MaxBytesError
	var diskError *os.PathError
	keep := false
	defer func() {
		if !keep && saved != "" {
			os.Remove(saved)
		}
	}()
	for {
		part, readErr := reader.NextPart()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if errors.As(readErr, &requestTooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, importRequestSizeError)
			return
		}
		if readErr != nil {
			fail(w, 400, importReadError)
			return
		}
		switch part.FormName() {
		case "mode":
			value, err := io.ReadAll(io.LimitReader(part, 21))
			if err != nil || len(value) > 20 {
				fail(w, 400, "记录模式无效")
				return
			}
			mode = string(value)
		case "title":
			value, err := io.ReadAll(io.LimitReader(part, 2049))
			if err != nil || len(value) > 2048 {
				fail(w, 400, "会议标题无效")
				return
			}
			title = string(value)
		case "audio":
			if saved != "" || part.FileName() == "" {
				fail(w, 400, "每次上传请求仅支持一个音视频文件")
				return
			}
			filename = part.FileName()
			head, err := io.ReadAll(io.LimitReader(part, 512))
			if err != nil {
				fail(w, 400, importReadError)
				return
			}
			ext := audioType(filename, head)
			if ext == "" {
				fail(w, 415, "无法识别此文件的音视频格式。请确认文件能正常播放，或从录制软件重新导出后再导入。")
				return
			}
			limit, sizeError := maxAudioImportBytes, "音频文件超过 2 GiB。请拆分音频后重新导入。"
			if videoDemuxer(ext) != "" {
				limit, sizeError = maxVideoImportBytes, "视频文件超过 4 GiB。请剪短视频后重新导入。"
			}
			saved = filepath.Join(a.dir, "audio", id+ext)
			f, err := os.OpenFile(saved, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				saved = ""
				importSaveFailure(w, importWriteError, err)
				return
			}
			n, copyErr := io.Copy(f, io.LimitReader(io.MultiReader(bytes.NewReader(head), part), limit+1))
			if copyErr == nil && n <= limit {
				copyErr = f.Sync()
			}
			err = errors.Join(copyErr, f.Close())
			if errors.As(err, &requestTooLarge) {
				fail(w, http.StatusRequestEntityTooLarge, importRequestSizeError)
				return
			}
			if err != nil {
				if errors.As(err, &diskError) {
					importSaveFailure(w, importWriteError, err)
				} else {
					fail(w, 400, importReadError)
				}
				return
			}
			if n > limit {
				fail(w, http.StatusRequestEntityTooLarge, sizeError)
				return
			}
			if ext == ".wav" {
				duration = waveDuration(head, n)
			}
		}
		part.Close()
	}
	if saved == "" {
		fail(w, 400, "请选择一个音频或视频文件")
		return
	}
	if strings.TrimSpace(title) == "" {
		title = strings.TrimSuffix(filename, filepath.Ext(filename))
	}
	title, ok := titleOf(title)
	if !ok {
		fail(w, 400, "记录名称须为 1–255 个字符。请修改记录名称或文件名后重试。")
		return
	}
	mode, ok = recordMode(mode)
	if !ok {
		fail(w, 400, "记录模式无效")
		return
	}
	if format := videoDemuxer(filepath.Ext(saved)); format != "" {
		source := saved
		destination := filepath.Join(a.dir, "audio", id+".wav")
		wav, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			importSaveFailure(w, importWriteError, err)
			return
		}
		defer os.Remove(source)
		saved = destination
		duration, err = extractVideoAudio(r.Context(), source, format, wav)
		if err != nil {
			wav.Close()
			if r.Context().Err() != nil {
				return
			}
			switch {
			case errors.Is(err, errMediaUnavailable):
				log.Printf("FFmpeg 不可用: %v", err)
				fail(w, 415, errMediaUnavailable.Error())
			case errors.As(err, &diskError):
				importSaveFailure(w, importWriteError, err)
			case errors.Is(err, errDecodedTooLarge):
				fail(w, 413, err.Error())
			case errors.Is(err, errNoAudio):
				fail(w, 422, "视频中没有可提取的音轨。请选择录有声音的视频后再导入。")
			default:
				log.Printf("提取视频音轨失败: %v", err)
				fail(w, 422, "提取视频音轨失败。请确认视频能正常播放，再从录制软件重新导出视频或音频。")
			}
			return
		}
		if err = errors.Join(wav.Sync(), wav.Close()); err != nil {
			importSaveFailure(w, importWriteError, err)
			return
		}
	}
	if r.Context().Err() != nil {
		return
	}
	m, err := a.createMeeting(id, title, filepath.Base(saved), mode, duration)
	if err != nil {
		importSaveFailure(w, "音频已处理，保存会议记录时出错。请检查会议库所在磁盘的可用空间和写入权限。", err)
		return
	}
	keep = true
	respond(w, 201, m)
}

// importSaveFailure reports the failed save operation while keeping system details in the log.
func importSaveFailure(w http.ResponseWriter, message string, err error) {
	log.Printf("保存导入文件失败: %v", err)
	fail(w, http.StatusInternalServerError, message)
}
