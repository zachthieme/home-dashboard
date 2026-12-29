// Package keep loads history at startup and saves it while running.
package keep

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

// Copy is a place that holds one snapshot.
type Copy interface {
	// Load returns nothing when the copy is known to be empty, and an error
	// when that can't be told.
	Load(ctx context.Context) ([]byte, error)
	Save(ctx context.Context, data []byte) error
}

// Keeper keeps a store's history in one or more copies.
type Keeper struct {
	Store  *store.Store
	Copies []Copy // the first one that isn't empty is loaded; all are saved
	Every  time.Duration
	Retry  time.Duration
}

// Run loads the history, then saves it regularly and once more when ctx ends.
// It never saves before a load has worked: that would replace good history with
// the few minutes collected since the start.
func (k *Keeper) Run(ctx context.Context) {
	failing := false
	for {
		err := k.load(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		if !failing { // log the change, not every try
			slog.Warn("history not loaded: trying again, and saving nothing until it is", "err", err)
		}
		failing = true
		select {
		case <-ctx.Done():
			return
		case <-time.After(k.Retry):
		}
	}

	tick := time.NewTicker(k.Every)
	defer tick.Stop()
	k.save(ctx) // fills a new copy straight away
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			k.save(last)
			return
		case <-tick.C:
			k.save(ctx)
		}
	}
}

func (k *Keeper) load(ctx context.Context) error {
	for _, c := range k.Copies {
		data, err := c.Load(ctx)
		if err != nil {
			return err
		}
		if len(data) == 0 {
			continue
		}
		minutes, err := k.Store.Decode(data, time.Now())
		if err != nil {
			return err
		}
		slog.Info("history loaded", "from", fmt.Sprint(c), "minutes", minutes)
		return nil
	}
	slog.Info("no saved history yet")
	return nil
}

func (k *Keeper) save(ctx context.Context) {
	data, err := k.Store.Encode(time.Now())
	if err != nil {
		slog.Warn("history not saved", "err", err)
		return
	}
	for _, c := range k.Copies {
		if err := c.Save(ctx, data); err != nil {
			slog.Warn("history not saved", "to", fmt.Sprint(c), "err", err)
		}
	}
}

// File is a copy on disk.
type File string

// Load reads the file. A missing file is an empty copy.
func (f File) Load(context.Context) ([]byte, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read history file: %w", err)
	}
	return data, nil
}

// Save replaces the file atomically.
func (f File) Save(_ context.Context, data []byte) error {
	path := string(f)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("create history folder: %w", err)
	}
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return fmt.Errorf("write history file: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("replace history file: %w", err)
	}
	return nil
}
