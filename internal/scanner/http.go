package scanner

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

// hrefRe captures the target of an <a href="..."> tag. We allow any chars except
// quote, hash, and question mark (which indicate query/fragment links that
// Apache-style listings use for column sorting).
var hrefRe = regexp.MustCompile(`<a\s+[^>]*href="([^"#?]+)"`)

func fetchText(url string) (string, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func fetchJSON(url string, into any) error {
	resp, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(into)
}

// fetchDirListing fetches an Apache/nginx HTML directory listing and returns
// the immediate child entries (directories without trailing slash; files kept
// as-is). Parent-directory links and query-only anchors are filtered out.
func fetchDirListing(url string) ([]string, error) {
	body, err := fetchText(url)
	if err != nil {
		return nil, err
	}
	matches := hrefRe.FindAllStringSubmatch(body, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		raw := strings.TrimSpace(m[1])
		raw = strings.TrimPrefix(raw, "./")
		if raw == "" || raw == ".." || raw == "../" || raw == "/" {
			continue
		}
		// Skip absolute-URL links and parent-relative links.
		if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
			continue
		}
		if strings.Contains(raw, "/") && !strings.HasSuffix(raw, "/") {
			// Subpath reference, not a direct child — skip.
			continue
		}
		name := strings.TrimSuffix(raw, "/")
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}
