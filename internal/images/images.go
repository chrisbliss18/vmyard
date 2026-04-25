package images

import (
	"bufio"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chrisbliss18/vmyard/internal/catalog"
)

// Local describes an image file found on disk.
type Local struct {
	Path    string
	Size    int64
	ModTime time.Time
}

// ListLocal returns image-like files in dir (ignores .meta.json sidecars).
func ListLocal(dir string) ([]Local, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Local
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !isImageFile(name) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Local{
			Path:    filepath.Join(dir, name),
			Size:    fi.Size(),
			ModTime: fi.ModTime(),
		})
	}
	return out, nil
}

func isImageFile(name string) bool {
	switch filepath.Ext(name) {
	case ".img", ".qcow2", ".qcow", ".raw":
		return true
	}
	if strings.HasSuffix(name, ".img.xz") || strings.HasSuffix(name, ".qcow2.xz") {
		return true
	}
	return false
}

// PullCatalog downloads a catalog entry into dir, verifying its checksum.
// Returns the path of the downloaded image.
func PullCatalog(entry *catalog.Entry, dir string, progress io.Writer) (string, error) {
	if entry == nil {
		return "", errors.New("nil catalog entry")
	}
	dst := filepath.Join(dir, entry.LocalName)

	// Fetch expected checksum first so we fail fast on bad URL.
	expected, err := fetchExpectedChecksum(entry)
	if err != nil {
		return "", fmt.Errorf("fetch checksum: %w", err)
	}

	if err := downloadTo(entry.ImageURL, dst, progress); err != nil {
		return "", err
	}

	actual, err := hashFile(dst, entry.Algorithm)
	if err != nil {
		return "", fmt.Errorf("hash file: %w", err)
	}
	if !strings.EqualFold(actual, expected) {
		_ = os.Remove(dst)
		return "", fmt.Errorf("checksum mismatch: expected %s, got %s", expected, actual)
	}

	return dst, nil
}

// PullURL downloads an arbitrary URL into dir with no checksum verification.
// The filename is taken from the URL's last path segment.
func PullURL(url, dir string, progress io.Writer) (string, error) {
	name := path(url)
	if name == "" {
		return "", errors.New("cannot infer filename from URL")
	}
	dst := filepath.Join(dir, name)
	if err := downloadTo(url, dst, progress); err != nil {
		return "", err
	}
	return dst, nil
}

func path(url string) string {
	// naive: last path component
	i := strings.LastIndex(url, "/")
	if i < 0 || i == len(url)-1 {
		return ""
	}
	return url[i+1:]
}

func downloadTo(url, dst string, progress io.Writer) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %s", url, resp.Status)
	}

	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()

	var src io.Reader = resp.Body
	if progress != nil && resp.ContentLength > 0 {
		src = &progressReader{
			r:     resp.Body,
			total: resp.ContentLength,
			w:     progress,
			name:  filepath.Base(dst),
		}
	}

	if _, err := io.Copy(f, src); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if progress != nil {
		fmt.Fprintln(progress)
	}
	return os.Rename(tmp, dst)
}

func hashFile(path, algo string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var h hash.Hash
	switch algo {
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	default:
		return "", fmt.Errorf("unsupported algorithm: %s", algo)
	}
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var bsdRe = regexp.MustCompile(`^(?:SHA256|SHA512)\s*\(\s*([^)]+)\s*\)\s*=\s*([0-9A-Fa-f]+)\s*$`)

func fetchExpectedChecksum(entry *catalog.Entry) (string, error) {
	resp, err := http.Get(entry.ChecksumURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: status %s", entry.ChecksumURL, resp.Status)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 1024*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}

		switch entry.Format {
		case "hashline":
			// "<hash>  [*]<filename>" — whitespace-separated.
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			hashVal := fields[0]
			fname := strings.TrimPrefix(fields[1], "*")
			fname = strings.TrimPrefix(fname, "./")
			if fname == entry.ChecksumFile {
				return hashVal, nil
			}
		case "bsd":
			m := bsdRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			if m[1] == entry.ChecksumFile {
				return m[2], nil
			}
		default:
			return "", fmt.Errorf("unknown checksum format: %s", entry.Format)
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("checksum for %s not found at %s", entry.ChecksumFile, entry.ChecksumURL)
}

// Remove deletes an image file by full path.
func Remove(path string) error {
	return os.Remove(path)
}

type progressReader struct {
	r         io.Reader
	total     int64
	read      int64
	w         io.Writer
	name      string
	lastPrint time.Time
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.read += int64(n)
	if time.Since(p.lastPrint) > 250*time.Millisecond || err == io.EOF {
		p.lastPrint = time.Now()
		pct := float64(p.read) / float64(p.total) * 100
		fmt.Fprintf(p.w, "\r%s  %6.1f%%  %s / %s",
			p.name, pct, humanBytes(p.read), humanBytes(p.total))
	}
	return n, err
}

func humanBytes(b int64) string {
	const (
		kb = 1 << 10
		mb = 1 << 20
		gb = 1 << 30
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GiB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MiB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KiB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
