package local

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"slices"
	"sync"

	"github.com/networkteam/sdd/internal/model"
	"github.com/networkteam/sdd/internal/relevance"
	"github.com/networkteam/sdd/internal/segment"
)

// FilesystemRelevanceStore keeps the relevance verdict ledger in a directory
// of immutable segment files <time>-<random>.seg, one per append, merged by
// tiered compaction.
type FilesystemRelevanceStore struct {
	dir string
}

// NewFilesystemRelevanceStore returns the store over dir. Nothing is created
// until the first append.
func NewFilesystemRelevanceStore(dir string) (*FilesystemRelevanceStore, error) {
	if dir == "" {
		return nil, fmt.Errorf("sdd: relevance store directory is required")
	}
	return &FilesystemRelevanceStore{dir: dir}, nil
}

// Dir is the directory holding the segments.
func (s *FilesystemRelevanceStore) Dir() string { return s.dir }

// Append writes data as a new segment, then merges the smallest tier once
// it overflows.
func (s *FilesystemRelevanceStore) Append(ctx context.Context, data []byte) error {
	err := ctx.Err()
	if err != nil {
		return err
	}
	err = os.MkdirAll(s.dir, 0o755)
	if err != nil {
		return err
	}
	err = writeSegmentFile(s.dir, segment.Ext, data)
	if err != nil {
		return err
	}
	return compactDir(ctx, s.dir, segment.Ext, false, mergeRelevanceSegments)
}

func (s *FilesystemRelevanceStore) Segments(ctx context.Context) ([][]byte, error) {
	files, err := readSegmentFiles(ctx, s.dir, segment.Ext)
	if err != nil {
		return nil, err
	}
	segments := make([][]byte, len(files))
	for i, file := range files {
		segments[i] = file.data
	}
	return segments, nil
}

// Compact merges every segment into one canonical segment holding each
// record once; a directory already in that state stays untouched.
func (s *FilesystemRelevanceStore) Compact(ctx context.Context) error {
	return compactDir(ctx, s.dir, segment.Ext, true, mergeRelevanceSegments)
}

func mergeRelevanceSegments(segments [][]byte) ([]byte, error) {
	ledger, err := relevance.Fold(segments)
	if err != nil {
		return nil, err
	}
	batch := ledger.Batch()
	if batch.Empty() {
		return nil, nil
	}
	return relevance.Encode(batch), nil
}

// MemoryRelevanceStore is a process-local relevance ledger for tests and
// embedded compositions.
type MemoryRelevanceStore struct {
	mu       sync.Mutex
	segments [][]byte
}

// NewMemoryRelevanceStore returns an empty in-memory ledger.
func NewMemoryRelevanceStore() *MemoryRelevanceStore { return &MemoryRelevanceStore{} }

func (s *MemoryRelevanceStore) Append(_ context.Context, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.segments = append(s.segments, bytes.Clone(data))
	return nil
}

func (s *MemoryRelevanceStore) Segments(_ context.Context) ([][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]byte, len(s.segments))
	for i, data := range s.segments {
		out[i] = bytes.Clone(data)
	}
	return out, nil
}

// ReplaceScores rewrites the ledger as one segment with data's scores in
// place of those their judges held for the same pairs.
func (s *FilesystemRelevanceStore) ReplaceScores(ctx context.Context, data []byte) error {
	replacement, err := relevance.Decode(data)
	if err != nil {
		return err
	}
	held, err := s.Segments(ctx)
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return s.Append(ctx, data)
	}
	return compactDir(ctx, s.dir, segment.Ext, true, func(segments [][]byte) ([]byte, error) {
		return replaceScores(segments, replacement)
	})
}

// ReplaceScores rewrites the ledger as one segment with data's scores in
// place of those their judges held for the same pairs.
func (s *MemoryRelevanceStore) ReplaceScores(_ context.Context, data []byte) error {
	replacement, err := relevance.Decode(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	merged, err := replaceScores(s.segments, replacement)
	if err != nil {
		return err
	}
	s.segments = nil
	if merged != nil {
		s.segments = [][]byte{merged}
	}
	return nil
}

// replaceScores folds segments and encodes them with replacement's scores in
// place of those their judges held (model.RelevanceLedger.ReplaceScores).
func replaceScores(segments [][]byte, replacement model.RelevanceBatch) ([]byte, error) {
	ledger, err := relevance.Fold(segments)
	if err != nil {
		return nil, err
	}
	ledger.ReplaceScores(replacement)
	batch := ledger.Batch()
	if batch.Empty() {
		return nil, nil
	}
	return relevance.Encode(batch), nil
}

// DropReplay rewrites the ledger as one segment without the reader records
// of source replay: the way a seed is taken back. A pair a live record also
// labels is live and stays.
func (s *FilesystemRelevanceStore) DropReplay(ctx context.Context) error {
	return compactDir(ctx, s.dir, segment.Ext, true, func(segments [][]byte) ([]byte, error) {
		ledger, err := relevance.Fold(segments)
		if err != nil {
			return nil, err
		}
		batch := ledger.Batch()
		batch.Readers = slices.DeleteFunc(batch.Readers, func(record model.ReaderRecord) bool { return record.Verdict.Source == model.SourceReplay })
		if batch.Empty() {
			return nil, nil
		}
		return relevance.Encode(batch), nil
	})
}
