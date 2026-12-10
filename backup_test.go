package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupDataCopiesJSONOnly(t *testing.T) {
	src, dst := t.TempDir(), filepath.Join(t.TempDir(), "bk")
	if err := os.WriteFile(filepath.Join(src, "jurnal.json"), []byte(`[1]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "catatan.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	path, err := backupData(src, dst, 3, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(path, "jurnal.json"))
	if err != nil || string(got) != `[1]` {
		t.Fatalf("isi cadangan salah: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(path, "catatan.txt")); !os.IsNotExist(err) {
		t.Fatalf("berkas non-json tidak boleh dicadangkan: %v", err)
	}
}

func TestBackupDataPrunesOldest(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		if _, err := backupData(src, dst, 2, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("diharapkan 2 cadangan, dapat %d", len(entries))
	}
	if want := "backup-20260101-020000.000"; entries[0].Name() != want {
		t.Fatalf("cadangan tertua salah: %s, want %s", entries[0].Name(), want)
	}
}

func TestRunBackupsStopsOnCancel(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runBackups(ctx, src, dst, 10*time.Millisecond, 5)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		entries, _ := os.ReadDir(dst)
		if len(entries) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tidak ada cadangan berkala")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("runBackups tidak berhenti")
	}
}
