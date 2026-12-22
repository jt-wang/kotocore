package kotocore

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// StorageSchemaVersion is the current WAL record schema version.
const StorageSchemaVersion = 1

// StorageRecord is one durable mutation persisted by a Storage implementation.
type StorageRecord struct {
	Version int             `json:"v,omitempty"`
	Op      string          `json:"op"`
	Payload json.RawMessage `json:"payload"`
}

// RecoveryStats reports how many records were replayed and how many corrupt
// or unsupported-future-version records were safely skipped on startup.
type RecoveryStats struct {
	RecoveredRecords          int `json:"recovered_records"`
	CorruptLinesSkipped       int `json:"corrupt_lines_skipped"`
	UnsupportedVersionSkipped int `json:"unsupported_version_skipped"`
}

// Storage is KotoCore's open persistence protocol.
// Host apps can plug SQLite (e.g. Voxt Desktop), encrypted mobile files,
// cloud sync logs, or KotoCore's zero-dependency FileStorage JSONL WAL.
type Storage interface {
	Append(rec StorageRecord) error
	LoadAll() ([]StorageRecord, RecoveryStats, error)
	Close() error
}

// FileStorage is a zero-dependency, crash-safe append-only JSONL WAL.
// Sequential O_APPEND writes keep SSD write amplification O(1).
type FileStorage struct {
	mu   sync.Mutex
	path string
	file *os.File
}

// NewFileStorage opens (or creates) `kotocore.wal.jsonl` inside [dir].
func NewFileStorage(dir string) (*FileStorage, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}
	path := filepath.Join(dir, "kotocore.wal.jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open wal: %w", err)
	}
	return &FileStorage{path: path, file: f}, nil
}

func (fs *FileStorage) Append(rec StorageRecord) error {
	if rec.Version <= 0 {
		rec.Version = StorageSchemaVersion
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.file == nil {
		return fmt.Errorf("file storage closed")
	}
	if _, err = fs.file.Write(b); err != nil {
		return err
	}
	return fs.file.Sync()
}

func (fs *FileStorage) LoadAll() ([]StorageRecord, RecoveryStats, error) {
	fs.mu.Lock()
	path := fs.path
	fs.mu.Unlock()

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, RecoveryStats{}, nil
		}
		return nil, RecoveryStats{}, err
	}
	defer f.Close()

	var records []StorageRecord
	var stats RecoveryStats
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 8192), 4<<20) // up to 4 MiB per record
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec StorageRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil || rec.Op == "" {
			stats.CorruptLinesSkipped++
			continue
		}
		if rec.Version > StorageSchemaVersion {
			stats.UnsupportedVersionSkipped++
			continue
		}
		if rec.Version <= 0 {
			rec.Version = StorageSchemaVersion
		}
		records = append(records, rec)
		stats.RecoveredRecords++
	}
	if err := scanner.Err(); err != nil {
		return records, stats, err
	}
	return records, stats, nil
}

func (fs *FileStorage) Close() error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.file == nil {
		return nil
	}
	err := fs.file.Close()
	fs.file = nil
	return err
}

// NewStoreWithStorage creates a Store backed by [storage] and replays all
// previously committed records deterministically.
func NewStoreWithStorage(storage Storage) (*Store, RecoveryStats, error) {
	st := NewStore()
	if storage == nil {
		return st, RecoveryStats{}, nil
	}
	records, stats, err := storage.LoadAll()
	if err != nil {
		return nil, stats, err
	}
	// Replay without writing back to storage.
	for _, rec := range records {
		st.replayRecord(rec)
	}
	st.mu.Lock()
	st.storage = storage
	st.mu.Unlock()
	return st, stats, nil
}

func (st *Store) persistOp(op string, payload any) {
	st.mu.RLock()
	storage := st.storage
	st.mu.RUnlock()
	if storage == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = storage.Append(StorageRecord{Version: StorageSchemaVersion, Op: op, Payload: raw})
}

func (st *Store) replayRecord(rec StorageRecord) {
	switch rec.Op {
	case "session.create":
		var req SessionCreateReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.CreateSession(req)
		}
	case "session.state":
		var req SessionStateUpdateReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.UpdateSessionState(req)
		}
	case "segment.upsert":
		var req SegmentUpsertReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _, _ = st.UpsertSegment(req)
		}
	case "artifact.put":
		var req ArtifactPutReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.PutArtifact(req)
		}
	case "policy.set_control_mode":
		var req SetControlModeReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.SetControlMode(req)
		}
	case "policy.steer":
		var req SteerReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.Steer(req)
		}
	case "policy.propose_action":
		var req ProposeActionReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.ProposeAction(req)
		}
	case "policy.decide_action":
		var req DecideActionReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.DecideAction(req)
		}
	case "policy.interrupt":
		var req InterruptReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.Interrupt(req)
		}
	case "thread.open":
		var req ThreadOpenReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.OpenThread(req)
		}
	case "thread.append":
		var req ThreadAppendReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.AppendThreadTurn(req)
		}
	case "thread.set_draft":
		var req ThreadDraftReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.SetThreadDraft(req)
		}
	case "thread.set_status":
		var req ThreadStatusReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.SetThreadStatus(req)
		}
	case "thread.clear":
		var req struct {
			ThreadID string `json:"thread_id"`
		}
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.ClearThread(req.ThreadID)
		}
	case "speaker.suggest":
		var req SpeakerSuggestReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.SuggestSpeaker(req)
		}
	case "speaker.bind":
		var req SpeakerBindReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.BindSpeaker(req)
		}
	case "session.audio_status":
		var req AudioStatusReq
		if json.Unmarshal(rec.Payload, &req) == nil {
			_, _ = st.SetAudioStatus(req)
		}
	}
}
