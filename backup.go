package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	backupPrefix      = "backup-"
	defaultDataDir    = "/tmp/pembukuan-data"
	minBackupInterval = time.Minute
)

// errNoData berarti tidak ada berkas *.json di sumber, sehingga pencadangan dan rotasi dilewati
// agar cadangan berisi data tidak tergeser oleh cadangan kosong.
var errNoData = errors.New("tidak ada berkas *.json di folder data")

// resolveDataDir mengembalikan DATA_DIR, atau fallback konvensi proyek bila kosong.
func resolveDataDir() string {
	if v := os.Getenv("DATA_DIR"); v != "" {
		return v
	}
	return defaultDataDir
}

// backupData menyalin semua berkas *.json di srcDir ke subfolder baru di backupDir,
// lalu menghapus cadangan terlama sehingga tersisa paling banyak keep cadangan.
// Mengembalikan path folder cadangan, atau errNoData bila sumber kosong/tidak ada.
//
// Berkas disalin satu per satu, jadi konsistensi antarberkas bergantung pada lapisan
// penyimpanan yang menulis secara atomik (tulis ke berkas sementara lalu rename).
func backupData(srcDir, backupDir string, keep int, now time.Time) (string, error) {
	files, err := filepath.Glob(filepath.Join(srcDir, "*.json"))
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", errNoData
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", err
	}
	removeStaleTmp(backupDir)

	name := backupPrefix + now.UTC().Format("20060102-150405.000")
	tmp := filepath.Join(backupDir, "."+name+".tmp")
	final := filepath.Join(backupDir, name)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", err
	}
	for _, f := range files {
		if err := copyFile(f, filepath.Join(tmp, filepath.Base(f))); err != nil {
			_ = os.RemoveAll(tmp)
			return "", err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}

	if err := pruneBackups(backupDir, keep); err != nil {
		return final, fmt.Errorf("cadangan dibuat, tetapi pembersihan gagal: %w", err)
	}
	return final, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// removeStaleTmp menghapus folder sementara sisa pencadangan yang terputus.
func removeStaleTmp(backupDir string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() && strings.HasPrefix(n, "."+backupPrefix) && strings.HasSuffix(n, ".tmp") {
			_ = os.RemoveAll(filepath.Join(backupDir, n))
		}
	}
}

func pruneBackups(backupDir string, keep int) error {
	if keep <= 0 {
		return nil
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), backupPrefix) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // nama berurutan menurut waktu
	for len(names) > keep {
		if err := os.RemoveAll(filepath.Join(backupDir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}

// startBackupsFromEnv memulai pencadangan berkala di goroutine latar belakang
// berdasarkan env DATA_DIR, BACKUP_DIR, BACKUP_INTERVAL ("0" = nonaktif), dan BACKUP_KEEP.
func startBackupsFromEnv() {
	dataDir := resolveDataDir()
	backupDir := os.Getenv("BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(dataDir, "backups")
	}
	interval := 24 * time.Hour
	if v := os.Getenv("BACKUP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			log.Printf("BACKUP_INTERVAL tidak valid (%q), pakai %s", v, interval)
		} else if d > 0 && d < minBackupInterval {
			log.Printf("BACKUP_INTERVAL %s di bawah minimum %s, pakai %s", d, minBackupInterval, interval)
		} else {
			interval = d
		}
	}
	if interval <= 0 {
		log.Print("backup otomatis dinonaktifkan")
		return
	}
	keep := 7
	if v := os.Getenv("BACKUP_KEEP"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			log.Printf("BACKUP_KEEP tidak valid (%q), pakai %d", v, keep)
		} else {
			keep = n
		}
	}
	go runBackups(context.Background(), dataDir, backupDir, interval, keep)
}

func runBackupOnce(srcDir, backupDir string, keep int, now time.Time) {
	path, err := backupData(srcDir, backupDir, keep, now)
	switch {
	case errors.Is(err, errNoData):
		log.Printf("backup dilewati: %v (%s)", err, srcDir)
	case err != nil:
		log.Printf("backup gagal: %v", err)
	default:
		log.Printf("backup dibuat: %s", path)
	}
}

// runBackups mencadangkan sekali saat dimulai, lalu setiap interval sampai ctx dibatalkan.
func runBackups(ctx context.Context, srcDir, backupDir string, interval time.Duration, keep int) {
	runBackupOnce(srcDir, backupDir, keep, time.Now())
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			runBackupOnce(srcDir, backupDir, keep, now)
		}
	}
}
