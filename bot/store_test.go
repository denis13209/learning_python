package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalStoreAndFullLessonOnDisk(t *testing.T) {
	dir := t.TempDir()
	ls := LocalStore{Root: dir}
	ctx := context.Background()
	if _, _, err := ls.Get(ctx, "nope.md"); !errors.Is(err, errNotFound) {
		t.Fatal("нет файла — errNotFound")
	}
	if err := ls.Put(ctx, "../evil.md", "x", ""); err == nil {
		t.Fatal("путь вне папки запрещён")
	}
	// Полное занятие с записью на диск вместо GitHub.
	r := newRig(t)
	r.b.gh = ls
	os.MkdirAll(filepath.Join(dir, "mentor", "briefs"), 0o755)
	os.MkdirAll(filepath.Join(dir, "ai"), 0o755)
	for _, f := range []string{"ai/STATE.md", "PROGRESS.md"} { // по ним бот предлагает тему занятия
		raw, _ := os.ReadFile(filepath.Join("..", f))
		os.WriteFile(filepath.Join(dir, f), raw, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "mentor", "briefs", "2027-02-01.md"), []byte("# Сводка\n\n**Коротко:** тест"), 0o644)
	r.at(1, "10:00")
	r.click(mentor, "att:2027-02-01:yes")
	contains(t, last(r, mentor).Text, "Коротко")
	r.click(denis, "att:2027-02-01:yes")
	r.at(1, "18:55")
	submitForm(r, "2027-02-01")
	r.later(60 * 1e9)
	raw, err := os.ReadFile(filepath.Join(dir, "mentor", "lessons", "2027-02-01.md"))
	if err != nil || !strings.HasPrefix(string(raw), "# Занятие ") {
		t.Fatalf("файл занятия на диске: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mentor", "attendance.md")); err != nil {
		t.Fatal("журнал посещений на диске")
	}
	r.click(mentor, "res:2027-02-01:revoke_yes")
	r.later(60 * 1e9)
	if _, err := os.Stat(filepath.Join(dir, "mentor", "lessons", "2027-02-01.md")); !os.IsNotExist(err) {
		t.Fatal("отзыв удаляет файл с диска")
	}
}
