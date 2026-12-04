package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ExpandHome expands a leading ~ to the home directory and environment variables such as %USERPROFILE%.
func ExpandHome(p string) string {
	p = os.Expand(p, os.Getenv)
	p = expandPercent(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[min(len(p), 2):])
		}
	}
	return filepath.Clean(p)
}

// expandPercent expands %NAME% (Windows style).
func expandPercent(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '%')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			b.WriteString(s)
			return b.String()
		}
		name := s[i+1 : i+1+j]
		if v, ok := os.LookupEnv(name); ok && name != "" {
			b.WriteString(s[:i])
			b.WriteString(v)
		} else {
			b.WriteString(s[:i+2+j])
		}
		s = s[i+2+j:]
	}
}

// CreatePrivateDir creates a directory readable only by the user (on Windows the user profile ACLs apply).
func CreatePrivateDir(dir string) error { return os.MkdirAll(dir, 0o700) }

// WriteFileAtomic writes data to a temporary file and renames it over path.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	// Windows の rename は対象が開かれていると失敗することがあるため数回試す
	var rerr error
	for i := 0; i < 5; i++ {
		if rerr = os.Rename(tmp, path); rerr == nil {
			return nil
		}
		time.Sleep(time.Duration(50*(i+1)) * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return rerr
}

// Exists reports whether the path exists.
func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// SHA256Hex returns the hex SHA-256 of data.
func SHA256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Backup copies the existing files to names with their modification time
// (transcript.md → transcript-20261116-103000.md) and returns the copies.
func Backup(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return out, err
		}
		ext := filepath.Ext(p)
		base := strings.TrimSuffix(p, ext) + "-" + st.ModTime().Format("20060102-150405")
		candidate := base + ext
		for n := 2; Exists(candidate); n++ {
			candidate = fmt.Sprintf("%s-%d%s", base, n, ext)
		}
		if err := WriteFileAtomic(candidate, data); err != nil {
			return out, err
		}
		out = append(out, candidate)
	}
	return out, nil
}
