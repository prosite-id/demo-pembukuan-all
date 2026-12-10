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
	backupPrefix     = "backup-"
	backupTimeLayout = "20060102-150405.000"
	defaultDataDir   = "/tmp/pembukuan-data"

	minBackupInterval     = time.Minute
	defaultBackupInterval = 24 * time.Hour
	defaultBackupKeep     = 7
	maxBackupKeep         = 365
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

	name := backupPrefix + now.UTC().Format(backupTimeLayout)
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

// backupTime mengurai waktu dari nama folder cadangan. Hanya nama berformat persis
// "backup-<waktu>" yang dikenali, agar folder milik pihak lain tidak ikut dihapus.
func backupTime(name string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(name, backupPrefix)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(backupTimeLayout, rest)
	return t, err == nil
}

// isStaleTmp mengenali folder sementara berformat "." + nama cadangan + ".tmp".
func isStaleTmp(name string) bool {
	rest, ok := strings.CutPrefix(name, ".")
	if !ok {
		return false
	}
	rest, ok = strings.CutSuffix(rest, ".tmp")
	if !ok {
		return false
	}
	_, ok = backupTime(rest)
	return ok
}

// removeStaleTmp menghapus folder sementara sisa pencadangan yang terputus.
func removeStaleTmp(backupDir string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && isStaleTmp(e.Name()) {
			_ = os.RemoveAll(filepath.Join(backupDir, e.Name()))
		}
	}
}

// listBackups mengembalikan nama folder cadangan yang valid, terurut dari yang terlama.
func listBackups(backupDir string) ([]string, error) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if _, ok := backupTime(e.Name()); ok && e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // nama berurutan menurut waktu
	return names, nil
}

func pruneBackups(backupDir string, keep int) error {
	if keep <= 0 {
		return nil
	}
	names, err := listBackups(backupDir)
	if err != nil {
		return err
	}
	for len(names) > keep {
		if err := os.RemoveAll(filepath.Join(backupDir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}

// parseInterval mengurai BACKUP_INTERVAL. Kosong/tidak valid/negatif -> default;
// "0" -> 0 (nonaktif); di bawah minimum -> dibulatkan ke minimum.
func parseInterval(v string) time.Duration {
	if v == "" {
		return defaultBackupInterval
	}
	d, err := time.ParseDuration(v)
	switch {
	case err != nil || d < 0:
		log.Printf("BACKUP_INTERVAL tidak valid (%q), pakai %s", v, defaultBackupInterval)
		return defaultBackupInterval
	case d > 0 && d < minBackupInterval:
		log.Printf("BACKUP_INTERVAL %s di bawah minimum, pakai %s", d, minBackupInterval)
		return minBackupInterval
	}
	return d
}

// parseKeep mengurai BACKUP_KEEP. Tidak valid -> default; di atas maksimum -> dibulatkan.
func parseKeep(v string) int {
	if v == "" {
		return defaultBackupKeep
	}
	n, err := strconv.Atoi(v)
	switch {
	case err != nil || n < 1:
		log.Printf("BACKUP_KEEP tidak valid (%q), pakai %d", v, defaultBackupKeep)
		return defaultBackupKeep
	case n > maxBackupKeep:
		log.Printf("BACKUP_KEEP %d di atas maksimum, pakai %d", n, maxBackupKeep)
		return maxBackupKeep
	}
	return n
}

// startBackupsFromEnv memulai pencadangan berkala di goroutine latar belakang
// berdasarkan env DATA_DIR, BACKUP_DIR, BACKUP_INTERVAL ("0" = nonaktif), dan BACKUP_KEEP.
func startBackupsFromEnv() {
	dataDir := resolveDataDir()
	backupDir := os.Getenv("BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(dataDir, "backups")
	}
	interval := parseInterval(os.Getenv("BACKUP_INTERVAL"))
	if interval == 0 {
		log.Print("backup otomatis dinonaktifkan")
		return
	}
	go runBackups(context.Background(), dataDir, backupDir, interval, parseKeep(os.Getenv("BACKUP_KEEP")))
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

// initialDelay menghitung jeda sampai cadangan pertama: 0 bila belum ada cadangan,
// selain itu sisa interval sejak cadangan terbaru. Dengan begitu restart/deploy berulang
// tidak membuat cadangan baru yang menggeser riwayat lewat rotasi.
func initialDelay(backupDir string, interval time.Duration, now time.Time) time.Duration {
	names, err := listBackups(backupDir)
	if err != nil || len(names) == 0 {
		return 0
	}
	last, _ := backupTime(names[len(names)-1])
	if d := interval - now.Sub(last); d > 0 {
		return d
	}
	return 0
}

// runBackups mencadangkan saat jatuh tempo (langsung bila belum ada cadangan atau yang
// terbaru sudah lebih tua dari interval), lalu setiap interval sampai ctx dibatalkan.
func runBackups(ctx context.Context, srcDir, backupDir string, interval time.Duration, keep int) {
	first := time.NewTimer(initialDelay(backupDir, interval, time.Now()))
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case now := <-first.C:
		runBackupOnce(srcDir, backupDir, keep, now)
	}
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
