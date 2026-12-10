package main

import (
	"context"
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

const backupPrefix = "backup-"

// backupData menyalin semua berkas *.json di srcDir ke subfolder baru di backupDir,
// lalu menghapus cadangan terlama sehingga tersisa paling banyak keep cadangan.
// Mengembalikan path folder cadangan.
func backupData(srcDir, backupDir string, keep int, now time.Time) (string, error) {
	files, err := filepath.Glob(filepath.Join(srcDir, "*.json"))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return "", err
	}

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
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "data"
	}
	backupDir := os.Getenv("BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(dataDir, "backups")
	}
	interval := 24 * time.Hour
	if v := os.Getenv("BACKUP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			log.Printf("BACKUP_INTERVAL tidak valid (%q), pakai %s", v, interval)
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

// runBackups menjalankan pencadangan berkala sampai ctx dibatalkan.
func runBackups(ctx context.Context, srcDir, backupDir string, interval time.Duration, keep int) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if path, err := backupData(srcDir, backupDir, keep, now); err != nil {
				log.Printf("backup gagal: %v", err)
			} else {
				log.Printf("backup dibuat: %s", path)
			}
		}
	}
}
