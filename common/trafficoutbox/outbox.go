// Package trafficoutbox persists immutable batches before handing off a node's counters.
package trafficoutbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type batch[T any] struct {
	ID   string `json:"batch_id"`
	Data []T    `json:"data"`
}

type Queue[T any] struct {
	dir string
}

func New[T any](dir string) *Queue[T] {
	return &Queue[T]{dir: dir}
}

// Save returns ownership of the data to the queue only after the file is published.
func (q *Queue[T]) Save(data []T) error {
	if len(data) == 0 {
		return nil
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	payload := batch[T]{ID: hex.EncodeToString(id[:]), Data: data}
	if err := os.MkdirAll(q.dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(q.dir, ".incoming-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(payload)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	target := filepath.Join(q.dir, fmt.Sprintf("%020d-%s.json", time.Now().UnixNano(), payload.ID))
	if err := os.Rename(file.Name(), target); err != nil {
		return err
	}
	if err := syncDir(q.dir); err != nil {
		if removeErr := os.Remove(target); removeErr != nil {
			// The file is visible to Flush. Keep ownership with the queue.
			return nil
		}
		return err
	}
	return nil
}

// Flush sends queued batches in creation order. A missing acknowledgement leaves the batch in place.
func (q *Queue[T]) Flush(send func(string, []T) error) error {
	files, err := os.ReadDir(q.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	sent := 0
	for _, entry := range files {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(q.dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var next batch[T]
		if err := json.Unmarshal(raw, &next); err != nil {
			return fmt.Errorf("invalid queued traffic file: %w", err)
		}
		if next.ID == "" || len(next.Data) == 0 {
			return errors.New("invalid queued traffic batch")
		}
		if err := send(next.ID, next.Data); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		sent++
		if sent == 32 {
			break
		}
	}
	if sent == 0 {
		return nil
	}
	return syncDir(q.dir)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
