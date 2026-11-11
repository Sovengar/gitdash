// Package discovery finds projects by marker file; the repo is resolved in the marker's own folder, never by walking up to .git.
package discovery

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"gitdash/internal/config"
)

type Project struct {
	Path string
	// FromConfig marks a repo whose metadata comes from [repos."<dir>"] instead of a marker file: the TUI must refuse to rewrite a marker it no longer reads.
	FromConfig     bool
	Name           string
	PrimaryGroup   string
	SecondaryGroup string
	SyncBranch     string
	HasRepo        bool
	IsWorktree     bool
	MainRepo       string
	MarkerErr      string
}

// Unreadable roots are reported as one aggregated error instead of aborting the scan.
func Scan(cfg config.Config) ([]Project, error) {
	var projects []Project
	var errs []string
	seen := make(map[string]bool)

	for _, root := range cfg.Roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", root, err))
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			errs = append(errs, fmt.Sprintf("unreadable root: %s", root))
			continue
		}
		for _, p := range scanRoot(abs, cfg) {
			if !seen[p.Path] {
				seen[p.Path] = true
				projects = append(projects, p)
			}
		}
	}

	// Explicit repos are listed by the user, so a missing one is a notice and never a silent skip; a repo already found by the walk keeps its marker metadata and is not listed twice.
	for _, repo := range cfg.Repos {
		if strings.TrimSpace(repo) == "" {
			continue
		}
		// Abs only fails when the working directory is gone; an empty result lands in the unreadable notice below.
		abs, _ := filepath.Abs(repo)
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			errs = append(errs, fmt.Sprintf("unreadable repo: %s", repo))
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		projects = append(projects, inspect(abs, cfg))
	}

	// [repos."<dir>"] is the same listing with the whole marker in the config: an entry is a project even when no marker exists, and it REPLACES the marker of a repo the walk already found, so the metadata the user reads in one place is the metadata gitdash uses.
	for _, dir := range sortedRepoDirs(cfg.RepoEntries) {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Sprintf("unreadable repo: %s", dir))
			continue
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		projects = append(projects, inspect(dir, cfg))
	}

	// slices.SortFunc instead of sort.Slice: the three-way comparator is idiomatic and hides no path comparison inside a closure.
	slices.SortFunc(projects, func(a, b Project) int { return strings.Compare(a.Path, b.Path) })

	var err error
	if len(errs) > 0 {
		err = fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return projects, err
}

// No error return on purpose: WalkDir only propagates what its callback returns, and this one swallows everything, so an error would be an unkillable branch.
func scanRoot(root string, cfg config.Config) []Project {
	exclude := make(map[string]bool, len(cfg.Exclude))
	for _, name := range cfg.Exclude {
		exclude[name] = true
	}

	var projects []Project
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if path != root && (isHidden(d.Name()) || exclude[d.Name()]) {
			return fs.SkipDir
		}
		if hasMarker(path, cfg.Marker) || hasRepoEntry(cfg, path) {
			projects = append(projects, inspect(path, cfg))
		}
		return nil
	})
	return projects
}

func inspect(dir string, cfg config.Config) Project {
	p := Project{
		Path: dir,
		Name: filepath.Base(dir),
	}

	// The config entry wins over the marker entirely (no field-by-field merge): a half-merged metadata nobody can read off one place is worse than repeating a key.
	if entry, ok := repoEntry(cfg, dir); ok {
		p.FromConfig = true
		if entry.Name != "" {
			p.Name = entry.Name
		}
		p.PrimaryGroup = entry.PrimaryGroup
		if entry.PrimaryGroup != "" {
			p.SecondaryGroup = entry.SecondaryGroup
		}
		p.SyncBranch = entry.SyncBranch
		p.HasRepo, p.IsWorktree, p.MainRepo = classifyRepo(dir)
		return p
	}

	metadata, err := parseMarker(filepath.Join(dir, cfg.Marker))
	if err != nil {
		// A listed repo may carry no marker; a missing one is not malformed, an unreadable or broken one still warns.
		if !errors.Is(err, fs.ErrNotExist) {
			p.MarkerErr = err.Error()
		}
	} else {
		if metadata.Name != "" {
			p.Name = metadata.Name
		}
		p.PrimaryGroup = metadata.PrimaryGroup
		if metadata.PrimaryGroup != "" {
			p.SecondaryGroup = metadata.SecondaryGroup
		}
		p.SyncBranch = metadata.SyncBranch
	}

	p.HasRepo, p.IsWorktree, p.MainRepo = classifyRepo(dir)
	return p
}

func classifyRepo(dir string) (hasRepo, isWorktree bool, mainRepo string) {
	switch k, main := classifyGit(filepath.Join(dir, ".git")); k {
	case gitDir:
		return true, false, ""
	case gitFile:
		return true, true, main
	default:
		return false, false, ""
	}
}

// A no-op for every caller when the config declares no [repos] entries, which is the case for every config written before the table existed.
func repoEntry(cfg config.Config, dir string) (config.RepoConfig, bool) {
	if len(cfg.RepoEntries) == 0 {
		return config.RepoConfig{}, false
	}
	entry, ok := cfg.RepoEntries[filepath.Clean(dir)]
	return entry, ok
}

func hasRepoEntry(cfg config.Config, dir string) bool {
	_, ok := repoEntry(cfg, dir)
	return ok
}

// Sorted so the projects (and therefore the cache and the rendered order) do not depend on map iteration.
func sortedRepoDirs(entries map[string]config.RepoConfig) []string {
	if len(entries) == 0 {
		return nil
	}
	dirs := make([]string, 0, len(entries))
	for dir := range entries {
		dirs = append(dirs, dir)
	}
	slices.Sort(dirs)
	return dirs
}

// The old `group` key is gone with no fallback: hard rename on purpose.
type markerMeta struct {
	Name           string `toml:"name"`
	PrimaryGroup   string `toml:"primary_group"`
	SecondaryGroup string `toml:"secondary_group"`
	SyncBranch     string `toml:"sync_branch"`
	// [ai.<action>] carries the prompt only; the executable lives in the global config, never in the committed marker.
	AI map[string]markerAIAction `toml:"ai"`
}

type markerAIAction struct {
	Prompt string `toml:"prompt"`
}

// A missing marker is not an error (empty prompt) but an unreadable or malformed one is, so the TUI warns instead of launching blind. A [repos] entry owns the repo's prompt the same way it owns every other field: the marker is not read at all.
func MarkerPrompt(cfg config.Config, dir, action string) (string, error) {
	if entry, ok := repoEntry(cfg, dir); ok {
		return entry.AI[action].Prompt, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, cfg.Marker))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	var meta markerMeta
	if err := toml.Unmarshal(raw, &meta); err != nil {
		return "", fmt.Errorf("marker: %w", err)
	}
	return meta.AI[action].Prompt, nil
}

func parseMarker(path string) (markerMeta, error) {
	var meta markerMeta
	raw, err := os.ReadFile(path)
	if err != nil {
		return meta, err
	}
	if err := toml.Unmarshal(raw, &meta); err != nil {
		return meta, fmt.Errorf("marker: %w", err)
	}
	return meta, nil
}

func hasMarker(dir, marker string) bool {
	info, err := os.Stat(filepath.Join(dir, marker))
	return err == nil && !info.IsDir()
}

// SetMarkerSyncBranch rewrites only the top-level sync_branch and leaves the rest of the bytes alone:
// a TOML round-trip would drop the comments and the [ai] prompt the marker carries.
func SetMarkerSyncBranch(dir, marker, branch string) error {
	return setMarkerTopLevel(dir, marker, "sync_branch", branch)
}

// SetMarkerName writes the display-name override; an empty name removes the key, so the folder name wins again.
func SetMarkerName(dir, marker, name string) error {
	return setMarkerTopLevel(dir, marker, "name", name)
}

func setMarkerTopLevel(dir, marker, key, value string) error {
	path := filepath.Join(dir, marker)
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if value == "" {
		return os.WriteFile(path, []byte(removeTopLevel(string(raw), key)), 0o644)
	}
	return os.WriteFile(path, []byte(editTopLevel(string(raw), key, key+" = "+tomlQuote(value))), 0o644)
}

func editTopLevel(content, key, newLine string) string {
	body := strings.TrimSuffix(content, "\n")
	var lines []string
	if body != "" {
		lines = strings.Split(body, "\n")
	}
	insertAt := len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			insertAt = i
			break
		}
		if isTopLevelKey(t, key) {
			lines[i] = newLine
			return strings.Join(lines, "\n") + "\n"
		}
	}
	// Back over the blank separator so the key closes the top-level block instead of landing against the first table header.
	for insertAt > 0 && strings.TrimSpace(lines[insertAt-1]) == "" {
		insertAt--
	}
	lines = append(lines, "")
	copy(lines[insertAt+1:], lines[insertAt:])
	lines[insertAt] = newLine
	return strings.Join(lines, "\n") + "\n"
}

func removeTopLevel(content, key string) string {
	body := strings.TrimSuffix(content, "\n")
	if body == "" {
		return ""
	}
	var kept []string
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "[") || !isTopLevelKey(strings.TrimSpace(l), key) {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n") + "\n"
}

// A prefix check would also match a sync_branch_extra key, so the key must be followed by `=`.
func isTopLevelKey(line, key string) bool {
	rest, ok := strings.CutPrefix(line, key)
	if !ok {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(rest, " \t"), "=")
}

func tomlQuote(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return "\"" + s + "\""
}

type gitKind int

const (
	gitNone gitKind = iota
	gitDir
	gitFile
)

func classifyGit(gitPath string) (gitKind, string) {
	info, err := os.Lstat(gitPath)
	if err != nil {
		return gitNone, ""
	}
	if info.IsDir() {
		return gitDir, ""
	}
	raw, err := os.ReadFile(gitPath)
	if err != nil {
		return gitNone, ""
	}
	if rest, ok := strings.CutPrefix(string(raw), "gitdir:"); ok {
		main := strings.TrimSpace(rest)
		main = filepath.Dir(filepath.Dir(main))
		return gitFile, filepath.Dir(main)
	}
	return gitNone, ""
}

func isHidden(name string) bool {
	return strings.HasPrefix(name, ".")
}
