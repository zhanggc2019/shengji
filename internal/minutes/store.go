package minutes

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zhanggc2019/shengji/internal/transcript"

	"modernc.org/sqlite"
	sqliteLib "modernc.org/sqlite/lib"
)

// Word is a timed token from any supported transcription provider.
type Word = transcript.Word

// Segment is the result shape shared by remote and local providers.
type Segment = transcript.Segment

// Meeting holds the user-visible metadata, transcript, and summary.
type Meeting struct {
	Mode                 string                `json:"mode"`
	ID                   string                `json:"id"`
	GroupID              string                `json:"group_id,omitempty"`
	Title                string                `json:"title"`
	Notes                string                `json:"notes"`
	CreatedAt            string                `json:"created_at"`
	HasAudio             bool                  `json:"has_audio"`
	Duration             float64               `json:"duration"`
	Recording            string                `json:"recording"`
	DualTrack            bool                  `json:"dual_track,omitempty"`
	LiveCount            int                   `json:"live_count,omitempty"`
	LiveIncomplete       bool                  `json:"live_incomplete,omitempty"`
	AfterRecording       string                `json:"after_recording,omitempty"`
	Marks                []recordingMark       `json:"marks,omitempty"`
	CanUndoEdit          bool                  `json:"can_undo_edit,omitempty"`
	RestoreJob           int64                 `json:"restore_job,omitempty"`
	Segments             []Segment             `json:"segments"`
	TranscriptionSource  *TranscriptionSource  `json:"transcription_source,omitempty"`
	TranscriptionMetrics *TranscriptionMetrics `json:"transcription_metrics,omitempty"`
	Summary              string                `json:"summary"`
	Jobs                 []Job                 `json:"jobs"`
	audio                string
}

const (
	modeMeeting    = "meeting"
	modeTranscript = "transcript"
)

// recordMode defaults older clients to meeting mode and rejects unknown modes.
func recordMode(mode string) (string, bool) {
	if mode == "" {
		mode = modeMeeting
	}
	return mode, mode == modeMeeting || mode == modeTranscript
}

// TranscriptionSource identifies the model configured for the successful transcription.
type TranscriptionSource struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Label    string `json:"label"`
}

// TranscriptionMetrics records the audio length and wall-clock processing time for one result.
type TranscriptionMetrics struct {
	AudioSeconds float64 `json:"audio_seconds,omitempty"`
	ElapsedMS    int64   `json:"elapsed_ms"`
}

// Job is a durable transcription or summary request.
type Job struct {
	ID                   int64                 `json:"id"`
	MeetingID            string                `json:"meeting_id"`
	Kind                 string                `json:"kind"`
	State                string                `json:"state"`
	Language             string                `json:"language"`
	Error                string                `json:"error,omitempty"`
	TranscriptionSource  *TranscriptionSource  `json:"transcription_source,omitempty"`
	TranscriptionMetrics *TranscriptionMetrics `json:"transcription_metrics,omitempty"`
	config               string
}

// Settings stores model connection details that can be shown in the browser.
type Settings struct {
	ASRProvider    string `json:"asr_provider"`
	ASRModelDir    string `json:"asr_model_dir"`
	ASRURL         string `json:"asr_url"`
	ASRModel       string `json:"asr_model"`
	LLMURL         string `json:"llm_url"`
	LLMModel       string `json:"llm_model"`
	Provider       string `json:"provider"`
	Diarize        bool   `json:"diarize,omitempty"`
	MeetingWatch   bool   `json:"meeting_watch,omitempty"`
	AfterRecording string `json:"after_recording"`
	SummaryPrompt  string `json:"summary_prompt,omitempty"`
	speakerModel   string
	vadModel       string
	asrTrack       string
	asrKey         string
	asrThreads     int
	asrProgress    func(transcript.Progress)
	summaryKey     string
}

// App owns a database, one recorder, and the workers for the persistent job queue.
type App struct {
	db             *sql.DB
	lock           *sql.DB
	dir            string
	capture        Capture
	ai             AI
	asrSlot        chan struct{}
	asrThreads     int
	transcriptions transcriptionRuns
	jobCancels     sync.Map // jobRef -> context.CancelFunc for active provider calls
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	asrWake        chan struct{}
	summaryWake    chan struct{}
	revision       atomic.Uint64
	mu             sync.Mutex
	recording      *recording
	stopping       atomic.Pointer[RecorderStatus]
	preview        *audioPreview
	live           atomic.Pointer[liveView]
	openDecoder    func(context.Context, string) (captionDecoder, func(), error)
	closeOnce      sync.Once
	modelMu        sync.Mutex
	modelDownloads map[string]localModelStatus
	modelUsers     map[string]int
	modelWorkers   sync.WaitGroup
}

const schema = `
CREATE TABLE IF NOT EXISTS meetings (
	id TEXT PRIMARY KEY, title TEXT NOT NULL, notes TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT 'meeting',
	created_at TEXT NOT NULL, audio TEXT NOT NULL DEFAULT '', duration REAL NOT NULL DEFAULT 0,
	recording TEXT NOT NULL DEFAULT 'idle', segments TEXT NOT NULL DEFAULT '[]', summary TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS meeting_groups (
	id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE
);
CREATE TABLE IF NOT EXISTS meeting_memberships (
	meeting_id TEXT PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
	group_id TEXT NOT NULL REFERENCES meeting_groups(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS memberships_by_group ON meeting_memberships(group_id);
CREATE TABLE IF NOT EXISTS jobs (
	id INTEGER PRIMARY KEY, meeting_id TEXT NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
	kind TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued', language TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '', config TEXT NOT NULL DEFAULT '',
	audio_seconds REAL, elapsed_ms INTEGER
);
CREATE INDEX IF NOT EXISTS jobs_meeting ON jobs(meeting_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS jobs_one_active ON jobs(meeting_id) WHERE state IN ('queued','running');
CREATE TABLE IF NOT EXISTS settings (id INTEGER PRIMARY KEY CHECK(id=1), value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS model_credentials (scope TEXT PRIMARY KEY, secret BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS recording_marks (
	id TEXT PRIMARY KEY, meeting_id TEXT NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
	seconds REAL NOT NULL, note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS marks_by_meeting ON recording_marks(meeting_id, seconds);
CREATE TABLE IF NOT EXISTS recording_plans (
	meeting_id TEXT PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
	action TEXT NOT NULL, config TEXT NOT NULL, incomplete INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS live_lines (
	meeting_id TEXT NOT NULL REFERENCES meetings(id) ON DELETE CASCADE,
	start_sample INTEGER NOT NULL, source TEXT NOT NULL, end_sample INTEGER NOT NULL,
	text TEXT NOT NULL, partial INTEGER NOT NULL, PRIMARY KEY(meeting_id,start_sample,source)
);
CREATE TABLE IF NOT EXISTS transcript_undo (
	meeting_id TEXT PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE, segments TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS transcript_backup (
	meeting_id TEXT PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
	job_id INTEGER NOT NULL, segments TEXT NOT NULL, summary TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS summary_templates (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, prompt TEXT NOT NULL);

`

var defaultSettings = Settings{
	ASRProvider: "sherpa", ASRModel: "sensevoice",
	LLMURL: "http://127.0.0.1:11434", LLMModel: "qwen3:8b", Provider: "ollama",
}

// Open initializes the local library and resumes interrupted work.
func Open(root string, capture Capture, ai AI) (*App, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, "audio"), 0700); err != nil {
		return nil, err
	}
	lock, err := libraryLock(root)
	if err != nil {
		return nil, err
	}
	databasePath, err := prepareLibraryDatabase(root)
	if err != nil {
		lock.Close()
		return nil, err
	}
	db, err := sql.Open("sqlite", databasePath)
	if err != nil {
		lock.Close()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithCancel(context.Background())
	processors := runtime.GOMAXPROCS(0)
	parallel := max(1, min(2, processors/2))
	a := &App{
		db: db, lock: lock, dir: root, capture: capture, ai: ai, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		asrSlot: make(chan struct{}, parallel), asrThreads: min(4, processors/parallel),
		asrWake: make(chan struct{}, parallel), summaryWake: make(chan struct{}, 1),
		transcriptions: transcriptionRuns{active: make(map[int64]transcriptionRun)},
	}
	a.modelDownloads = make(map[string]localModelStatus)
	a.openDecoder = a.liveDecoder
	a.modelUsers = make(map[string]int)
	if a.ai == nil {
		a.ai = &HTTPAI{}
	}
	if err = a.initialize(); err != nil {
		cancel()
		db.Close()
		lock.Close()
		return nil, err
	}
	go a.work()
	a.notify()
	return a, nil
}

// libraryLock takes a SQLite write reservation in a separate file for the lifetime of the process.
func libraryLock(root string) (*sql.DB, error) {
	lock, err := sql.Open("sqlite", filepath.Join(root, "session.lock"))
	if err != nil {
		return nil, err
	}
	lock.SetMaxOpenConns(1)
	if _, err = lock.Exec("BEGIN IMMEDIATE"); err != nil {
		lock.Close()
		var sqliteError *sqlite.Error
		if errors.As(err, &sqliteError) && sqliteError.Code()&0xff == sqliteLib.SQLITE_BUSY {
			return nil, errors.New("此会议库正在被另一个声记实例使用。请从系统托盘打开已有窗口，或退出旧版后再打开新版。")
		}
		return nil, fmt.Errorf("数据目录正在使用或不可写: %w", err)
	}
	return lock, nil
}

// initialize provisions the database and reconciles durable state before serving clients.
func (a *App) initialize() error {
	if _, err := a.db.Exec("PRAGMA busy_timeout=4000; PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON"); err != nil {
		return err
	}
	var version int
	if err := a.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 3 {
		return fmt.Errorf("数据库版本 %d 高于当前程序支持的版本", version)
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	if version == 1 {
		if _, err = tx.Exec("ALTER TABLE jobs ADD COLUMN config TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if version == 1 || version == 2 {
		if _, err = tx.Exec(`ALTER TABLE jobs ADD COLUMN audio_seconds REAL;
			ALTER TABLE jobs ADD COLUMN elapsed_ms INTEGER;
			ALTER TABLE meetings ADD COLUMN mode TEXT NOT NULL DEFAULT 'meeting'`); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("PRAGMA user_version=3"); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE jobs SET state='queued', error='' WHERE state='running'"); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return a.recoverRecordings()
}

// Close flushes recordings, stops model downloads and returns interrupted jobs to the queue.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		a.mu.Lock()
		a.stopPreview()
		if a.recording != nil {
			_ = a.finishRecording()
		}
		a.mu.Unlock()
		a.modelMu.Lock()
		a.cancel()
		a.modelMu.Unlock()
		a.modelWorkers.Wait()
		<-a.done
		a.db.Close()
		a.lock.Close()
	})
}

// newID creates an identifier safe for use as a filename.
func newID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// validID checks that IDs from URLs or persisted data are safe local names.
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// createMeeting inserts a fresh meeting with its optional uploaded audio.
func (a *App) createMeeting(id, title, audio, mode string, duration float64) (Meeting, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := a.db.Exec("INSERT INTO meetings(id,title,created_at,audio,mode,duration) VALUES (?,?,?,?,?,?)", id, title, now, audio, mode, duration)
	if err != nil {
		return Meeting{}, err
	}
	a.notify()
	return a.getMeeting(id)
}

// getMeeting reads one snapshot, never pairing an old transcript with a newly completed job.
func (a *App) getMeeting(id string) (Meeting, error) {
	var m Meeting
	tx, err := a.db.Begin()
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	var raw, sourceConfig string
	var audioSeconds sql.NullFloat64
	var elapsed sql.NullInt64
	err = tx.QueryRow(`SELECT m.id,m.title,m.mode,m.notes,m.created_at,m.audio,m.duration,m.recording,m.segments,m.summary,
		COALESCE(source.config,''),source.audio_seconds,source.elapsed_ms,COALESCE(g.group_id,''),
		(SELECT COUNT(*) FROM live_lines WHERE meeting_id=m.id),COALESCE(plan.incomplete,0),COALESCE(plan.action,''),
		COALESCE((SELECT job_id FROM transcript_backup WHERE meeting_id=m.id),0)
		FROM meetings m LEFT JOIN meeting_memberships g ON g.meeting_id=m.id
		LEFT JOIN recording_plans plan ON plan.meeting_id=m.id
		LEFT JOIN jobs source ON source.id=(SELECT id FROM jobs
			WHERE meeting_id=m.id AND kind='transcription' AND state='completed' ORDER BY id DESC LIMIT 1)
		WHERE m.id=?`, id).
		Scan(&m.ID, &m.Title, &m.Mode, &m.Notes, &m.CreatedAt, &m.audio, &m.Duration, &m.Recording, &raw, &m.Summary,
			&sourceConfig, &audioSeconds, &elapsed, &m.GroupID, &m.LiveCount, &m.LiveIncomplete, &m.AfterRecording, &m.RestoreJob)
	if err != nil {
		return m, err
	}
	m.HasAudio = m.audio != ""
	if m.HasAudio {
		mic, _ := a.recordingTracks(id)
		m.DualTrack = mic != ""
	}
	if err = readMarks(tx, &m); err != nil {
		return m, err
	}
	if err = json.Unmarshal([]byte(raw), &m.Segments); err != nil {
		return m, err
	}
	if len(m.Segments) != 0 {
		m.TranscriptionSource = transcriptionSource(sourceConfig)
		m.TranscriptionMetrics = readTranscriptionMetrics(audioSeconds, elapsed, m.Duration)
	}
	m.Jobs = []Job{}
	rows, err := tx.Query("SELECT id,meeting_id,kind,state,language,error,config,audio_seconds,elapsed_ms FROM jobs WHERE meeting_id=? ORDER BY id DESC LIMIT 12", id)
	if err != nil {
		return m, err
	}
	defer rows.Close()
	for rows.Next() {
		var job Job
		if err = rows.Scan(&job.ID, &job.MeetingID, &job.Kind, &job.State, &job.Language, &job.Error,
			&job.config, &audioSeconds, &elapsed); err != nil {
			return m, err
		}
		if job.Kind == "transcription" && job.State == "completed" {
			job.TranscriptionSource = transcriptionSource(job.config)
			job.TranscriptionMetrics = readTranscriptionMetrics(audioSeconds, elapsed, m.Duration)
		}
		m.Jobs = append(m.Jobs, job)
	}
	return m, rows.Err()
}

// readTranscriptionMetrics fills a late browser duration without inventing timing for old jobs.
func readTranscriptionMetrics(audio sql.NullFloat64, elapsed sql.NullInt64, duration float64) *TranscriptionMetrics {
	if !elapsed.Valid {
		return nil
	}
	if audio.Float64 > 0 {
		duration = audio.Float64
	}
	return &TranscriptionMetrics{AudioSeconds: duration, ElapsedMS: elapsed.Int64}
}

// listMeetings searches titles, notes and transcript text without loading recordings.
func (a *App) listMeetings(query, group string, limit, offset int) ([]Meeting, error) {
	rows, err := a.db.Query(`SELECT id,title,mode,created_at,audio,duration,recording,COALESCE(g.group_id,'') FROM meetings m
		LEFT JOIN meeting_memberships g ON g.meeting_id=m.id
		WHERE (?='' OR COALESCE(g.group_id,'ungrouped')=?) AND
		(?='' OR instr(lower(title), lower(?))>0 OR instr(lower(notes), lower(?))>0
		OR EXISTS(SELECT 1 FROM json_each(segments) AS s WHERE instr(lower(json_extract(s.value,'$.text')),lower(?))>0))
		ORDER BY created_at DESC,id LIMIT ? OFFSET ?`, group, group, query, query, query, query, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Meeting{}
	for rows.Next() {
		var m Meeting
		if err = rows.Scan(&m.ID, &m.Title, &m.Mode, &m.CreatedAt, &m.audio, &m.Duration, &m.Recording, &m.GroupID); err != nil {
			return nil, err
		}
		m.HasAudio = m.audio != ""
		list = append(list, m)
	}
	return list, rows.Err()
}

// settings reads the visible configuration and defaults a new library to local services.
func (a *App) settings() (Settings, error) {
	var raw string
	err := a.db.QueryRow("SELECT value FROM settings WHERE id=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSettings, nil
	}
	if err != nil {
		return Settings{}, err
	}
	settings := defaultSettings
	// A missing provider identifies the original settings format.
	settings.ASRProvider = ""
	if err = json.Unmarshal([]byte(raw), &settings); err != nil {
		return Settings{}, err
	}
	if isLegacyASR(settings.ASRProvider) {
		settings.ASRProvider, settings.ASRModel = defaultSettings.ASRProvider, defaultSettings.ASRModel
		settings.ASRURL, settings.ASRModelDir = defaultSettings.ASRURL, defaultSettings.ASRModelDir
	}
	return settings, nil
}

// saveSettings publishes the model configuration and any credential changes together.
func (a *App) saveSettings(config Settings, changes ...credentialChange) error {
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO settings(id,value) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value", string(raw)); err != nil {
		return err
	}
	for _, change := range changes {
		if err = a.saveCredential(tx, change); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// notify advances the browser revision and wakes the durable job workers.
func (a *App) notify() {
	a.revision.Add(1)
	for _, wake := range []chan struct{}{a.asrWake, a.summaryWake} {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}
