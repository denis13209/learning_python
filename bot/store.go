package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Store — где бот читает и пишет файлы: репозиторий GitHub (работа) или папка на диске (локальная проверка).
type Store interface {
	Get(ctx context.Context, path string) (content, sha string, err error)
	List(ctx context.Context, path string) ([]ghEntry, error)
	Put(ctx context.Context, path, content, message string) error
	Delete(ctx context.Context, path, message string) error
	ExpiresAt() time.Time // срок токена; нулевое — неизвестен
}

func (g *GitHub) ExpiresAt() time.Time { return g.Expires }

// LocalStore — папка вместо репозитория: для проверки бота на своём компьютере без GitHub.
type LocalStore struct{ Root string }

func (l LocalStore) full(p string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(p))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", errors.New("путь вне папки: " + p)
	}
	return filepath.Join(l.Root, clean), nil
}

func (l LocalStore) Get(_ context.Context, p string) (string, string, error) {
	f, err := l.full(p)
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", errNotFound
	}
	return string(raw), "", err
}

func (l LocalStore) List(_ context.Context, p string) ([]ghEntry, error) {
	f, err := l.full(p)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(f)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNotFound
	}
	var out []ghEntry
	for _, it := range items {
		t := "file"
		if it.IsDir() {
			t = "dir"
		}
		out = append(out, ghEntry{Name: it.Name(), Type: t})
	}
	return out, err
}

func (l LocalStore) Put(_ context.Context, p, content, _ string) error {
	f, err := l.full(p)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(content), 0o644)
}

func (l LocalStore) Delete(_ context.Context, p, _ string) error {
	f, err := l.full(p)
	if err != nil {
		return err
	}
	if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (LocalStore) ExpiresAt() time.Time { return time.Time{} }
