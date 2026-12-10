package main

import (
	"context"
	"errors"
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

func writeJSON(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "jurnal.json"), []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBackupDataSkipsEmptySourceAndKeepsOldBackups(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := backupData(src, dst, 1, base); err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "tidak-ada")} {
		if _, err := backupData(dir, dst, 1, base.Add(time.Hour)); !errors.Is(err, errNoData) {
			t.Fatalf("diharapkan errNoData, dapat %v", err)
		}
	}
	entries, err := os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "backup-20260101-000000.000" {
		t.Fatalf("cadangan lama harus tetap ada: %v", entries)
	}
}

func TestBackupDataRemovesStaleTmp(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
	stale := filepath.Join(dst, ".backup-20250101-000000.000.tmp")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := backupData(src, dst, 3, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("sisa .tmp harus dihapus: %v", err)
	}
}

func TestResolveDataDir(t *testing.T) {
	t.Setenv("DATA_DIR", "")
	if got := resolveDataDir(); got != "/tmp/pembukuan-data" {
		t.Fatalf("fallback salah: %s", got)
	}
	t.Setenv("DATA_DIR", "/var/data")
	if got := resolveDataDir(); got != "/var/data" {
		t.Fatalf("env diabaikan: %s", got)
	}
}

func TestBackupDataPrunesOldest(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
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

func TestPruneAndCleanupOnlyTouchValidNames(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
	foreign := []string{"backup-milik-orang-lain", "backup-", ".backup-x.tmp", "laporan"}
	for _, n := range foreign {
		if err := os.MkdirAll(filepath.Join(dst, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		if _, err := backupData(src, dst, 1, base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range foreign {
		if _, err := os.Stat(filepath.Join(dst, n)); err != nil {
			t.Fatalf("folder %q tidak boleh dihapus: %v", n, err)
		}
	}
	names, err := listBackups(dst)
	if err != nil || len(names) != 1 {
		t.Fatalf("diharapkan 1 cadangan valid, dapat %v, %v", names, err)
	}
}

func TestInitialDelay(t *testing.T) {
	dst := t.TempDir()
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	if d := initialDelay(dst, time.Hour, now); d != 0 {
		t.Fatalf("tanpa cadangan harus langsung, dapat %s", d)
	}
	if err := os.MkdirAll(filepath.Join(dst, "backup-20260102-114000.000"), 0o755); err != nil {
		t.Fatal(err)
	}
	if d := initialDelay(dst, time.Hour, now); d != 40*time.Minute {
		t.Fatalf("sisa interval salah: %s", d)
	}
	if d := initialDelay(dst, 10*time.Minute, now); d != 0 {
		t.Fatalf("cadangan kedaluwarsa harus langsung, dapat %s", d)
	}
}

func TestRunBackupsSkipsStartupWhenRecentBackupExists(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
	recent := "backup-" + time.Now().UTC().Format(backupTimeLayout)
	if err := os.MkdirAll(filepath.Join(dst, recent), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		runBackups(ctx, src, dst, time.Hour, 1)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done

	names, err := listBackups(dst)
	if err != nil || len(names) != 1 || names[0] != recent {
		t.Fatalf("cadangan terbaru tidak boleh tergeser saat startup: %v, %v", names, err)
	}
}

func TestParseInterval(t *testing.T) {
	cases := map[string]time.Duration{
		"":    defaultBackupInterval,
		"abc": defaultBackupInterval,
		"-5m": defaultBackupInterval,
		"0":   0,
		"1ms": minBackupInterval,
		"30s": minBackupInterval,
		"1m":  time.Minute,
		"6h":  6 * time.Hour,
	}
	for in, want := range cases {
		if got := parseInterval(in); got != want {
			t.Errorf("parseInterval(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestParseKeep(t *testing.T) {
	cases := map[string]int{
		"":     defaultBackupKeep,
		"x":    defaultBackupKeep,
		"0":    defaultBackupKeep,
		"3":    3,
		"1000": maxBackupKeep,
	}
	for in, want := range cases {
		if got := parseKeep(in); got != want {
			t.Errorf("parseKeep(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestRunBackupsStopsOnCancel(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeJSON(t, src)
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
