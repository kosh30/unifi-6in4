package logging

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitCreatesLogFileAndTailReadsEntries(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("Init() error: %v", err)
	}
	defer Close()
	slog.Info("first message", "key", "value")
	slog.Warn("second message")
	lines, err := Tail(10)
	if err != nil {
		t.Fatalf("Tail() error: %v", err)
	}
	if len(lines) < 2 {
		t.Fatalf("Tail() returned %d lines, want >= 2", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "first message") {
		t.Fatalf("Tail() did not contain first message: %s", joined)
	}
	if !strings.Contains(joined, "second message") {
		t.Fatalf("Tail() did not contain second message: %s", joined)
	}
}

func TestInitRotatesOversizedLogFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LogFileName)
	filler := make([]byte, MaxLogFileBytes+1)
	for i := range filler {
		filler[i] = 'x'
	}
	if err := os.WriteFile(path, filler, 0644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	if err := Init(dir); err != nil {
		t.Fatalf("Init() error: %v", err)
	}
	defer Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("backup file not found: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(new log) error: %v", err)
	}
	if info.Size() >= MaxLogFileBytes {
		t.Fatalf("new log size = %d, want < %d", info.Size(), MaxLogFileBytes)
	}
}

func TestTailRespectsLimit(t *testing.T) {
	dir := t.TempDir()
	if err := Init(dir); err != nil {
		t.Fatalf("Init() error: %v", err)
	}
	defer Close()
	for i := 0; i < 50; i++ {
		slog.Info("entry", "index", i)
	}
	lines, err := Tail(5)
	if err != nil {
		t.Fatalf("Tail() error: %v", err)
	}
	if len(lines) != 5 {
		t.Fatalf("Tail(5) returned %d lines, want 5", len(lines))
	}
	// The last entry must be index=49 (the most recent).
	if !strings.Contains(lines[len(lines)-1], `"index":49`) {
		t.Fatalf("last line = %q, want index=49", lines[len(lines)-1])
	}
}

func TestTailReturnsNilWhenNotInitialized(t *testing.T) {
	// Ensure global state is clean.
	_ = Close()
	lines, err := Tail(10)
	if err != nil {
		t.Fatalf("Tail() error: %v", err)
	}
	if lines != nil {
		t.Fatalf("Tail() = %v, want nil", lines)
	}
}

func TestLogRotatesWhileRunning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LogFileName)
	if err := Init(dir); err != nil {
		t.Fatalf("Init() error: %v", err)
	}
	defer Close()
	filler := strings.Repeat("x", MaxLogFileBytes)
	for round := 1; round <= 2; round++ {
		slog.Info("filler", "round", round, "data", filler)
		slog.Info("after rotation", "round", round)
	}
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(log) error: %v", err)
	}
	if strings.Contains(string(current), "filler") || !strings.Contains(string(current), `"msg":"after rotation","round":2`) {
		t.Fatalf("current log = %.200q, want only the lines after the last rotation", current)
	}
	backup, err := os.ReadFile(path + ".1")
	if err != nil {
		t.Fatalf("backup not found: %v", err)
	}
	if !strings.Contains(string(backup), `"msg":"filler","round":2`) || strings.Contains(string(backup), `"msg":"filler","round":1`) {
		t.Fatal("backup should hold the second filler only; the first one must be gone")
	}
	if matches, _ := filepath.Glob(path + ".*"); len(matches) != 1 {
		t.Fatalf("backup files = %v, want exactly one", matches)
	}
	lines, err := Tail(1)
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "after rotation") {
		t.Fatalf("Tail(1) = %v, %v, want the line written after the rotation", lines, err)
	}
}

func TestRotationAfterLogFileWasDeletedKeepsLoggingAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LogFileName)
	if err := os.WriteFile(path+".1", []byte("old backup\n"), 0644); err != nil {
		t.Fatalf("WriteFile(backup) error: %v", err)
	}
	if err := Init(dir); err != nil {
		t.Fatalf("Init() error: %v", err)
	}
	defer Close()
	slog.Info("filler", "data", strings.Repeat("x", MaxLogFileBytes))
	// Someone removes the live log, e.g. to free space; the next rotation has nothing to move.
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove(log) error: %v", err)
	}
	slog.Info("after delete")
	current, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(current), "after delete") {
		t.Fatalf("log after delete = %q, %v, want logging to continue in a fresh file", current, err)
	}
	if backup, _ := os.ReadFile(path + ".1"); string(backup) != "old backup\n" {
		t.Fatalf("backup = %q, want the old backup untouched", backup)
	}
}
