// Package releases keeps local copies of the firmware released on GitHub, so
// the programmer always has something to flash even when it is offline.
package releases

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const apiBase = "https://api.github.com/repos/TheCacophonyProject/"

// Release is the bit of a GitHub release we care about.
type Release struct {
	TagName string  `json:"tag_name"`
	Assets  []Asset `json:"assets"`
}

type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

// Store holds the downloaded firmware under a directory, one sub directory per
// repo containing one directory per tag plus a "current" marker file.
type Store struct {
	dir    string
	token  string
	client *http.Client
}

func NewStore(dir, token string) *Store {
	return &Store{
		dir:    dir,
		token:  token,
		client: &http.Client{Timeout: 2 * time.Minute},
	}
}

// Current is the tag currently downloaded for a repo, "" if there isn't one.
func (s *Store) Current(repo string) string {
	data, err := os.ReadFile(filepath.Join(s.dir, repo, "current"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// contentSubdir holds the extracted contents of a release archive.
const contentSubdir = "files"

// ContentDir is the directory to copy onto a board. Release archives normally
// wrap everything in one directory (spool-py ships an "mpy" directory), and
// what is inside it belongs at the root of the board, so a single wrapping
// directory is stepped into.
func (s *Store) ContentDir(repo string) string {
	dir := s.Dir(repo)
	if dir == "" {
		return ""
	}
	files := filepath.Join(dir, contentSubdir)
	entries, err := os.ReadDir(files)
	if err != nil {
		return dir // Not an archive, the release is the files themselves.
	}
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(files, entries[0].Name())
	}
	return files
}

// Dir is where the files for the current tag of a repo live.
func (s *Store) Dir(repo string) string {
	tag := s.Current(repo)
	if tag == "" {
		return ""
	}
	return filepath.Join(s.dir, repo, tag)
}

// Latest asks GitHub for the newest release of a repo.
func (s *Store) Latest(ctx context.Context, repo string) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github returned %s for %s", resp.Status, repo)
	}
	r := &Release{}
	if err := json.NewDecoder(resp.Body).Decode(r); err != nil {
		return nil, err
	}
	return r, nil
}

// Update downloads the newest release of a repo if it isn't already here.
// match picks which asset to download. It returns the tag now current.
func (s *Store) Update(ctx context.Context, repo string, match func(name string) bool, status func(string, ...interface{})) (string, error) {
	rel, err := s.Latest(ctx, repo)
	if err != nil {
		return s.Current(repo), err
	}
	if rel.TagName == s.Current(repo) {
		status("%s is up to date (%s)", repo, rel.TagName)
		return rel.TagName, nil
	}

	var asset *Asset
	for i := range rel.Assets {
		if match(rel.Assets[i].Name) {
			asset = &rel.Assets[i]
			break
		}
	}
	if asset == nil {
		return s.Current(repo), fmt.Errorf("%s %s has no matching asset", repo, rel.TagName)
	}

	dir := filepath.Join(s.dir, repo, rel.TagName)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return s.Current(repo), err
	}
	status("Downloading %s", asset.Name)
	path := filepath.Join(dir, asset.Name)
	if err := s.download(ctx, asset.URL, path); err != nil {
		return s.Current(repo), err
	}
	// Extract beside the archive rather than over it, so the archive itself
	// never ends up being copied onto a board.
	if err := extract(path, filepath.Join(dir, contentSubdir)); err != nil {
		return s.Current(repo), err
	}
	marker := filepath.Join(s.dir, repo, "current")
	if err := os.WriteFile(marker, []byte(rel.TagName), 0644); err != nil {
		return s.Current(repo), err
	}
	status("%s updated to %s", repo, rel.TagName)
	return rel.TagName, nil
}

// Download fetches url to path.
func (s *Store) Download(ctx context.Context, url, path string) error {
	return s.download(ctx, url, path)
}

func (s *Store) download(ctx context.Context, url, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	// Write to a temporary file first so an interrupted download can't be
	// mistaken for a complete one.
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// FindFile looks for the first file with one of the given extensions in the
// current directory for a repo.
func (s *Store) FindFile(repo string, exts ...string) string {
	dir := s.Dir(repo)
	if dir == "" {
		return ""
	}
	var found string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || found != "" {
			return nil
		}
		for _, ext := range exts {
			if strings.HasSuffix(strings.ToLower(path), ext) {
				found = path
				return filepath.SkipAll
			}
		}
		return nil
	})
	return found
}
