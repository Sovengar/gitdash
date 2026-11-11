package discovery

import (
	"os"
	"path/filepath"
	"testing"

	"gitdash/internal/config"
	"gitdash/internal/testutil"
)

func cfgEntries(entries map[string]config.RepoConfig) config.Config {
	cfg := config.Defaults()
	cfg.Roots = []string{}
	cfg.RepoEntries = entries
	return cfg
}

// The entry REPLACES the marker: both files declare metadata, and a merge would leave no single place to read it from.
func TestRepoEntryReplacesMarker(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "api")
	testutil.Init(t, proj)
	testutil.Marker(t, proj, "from-marker", "marker-group", "", false)

	cfg := cfgRoots(root)
	cfg.RepoEntries = map[string]config.RepoConfig{
		proj: {Name: "from-config", PrimaryGroup: "vsocial", SecondaryGroup: "backend", SyncBranch: "deploy/OCT26"},
	}
	projects, err := Scan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 {
		t.Fatalf("projects = %+v, want the one repo, once", projects)
	}
	p := projects[0]
	if !p.FromConfig {
		t.Error("FromConfig = false, want true: the config owned the metadata")
	}
	if p.Name != "from-config" || p.PrimaryGroup != "vsocial" || p.SecondaryGroup != "backend" || p.SyncBranch != "deploy/OCT26" {
		t.Errorf("p = %+v, want the config values to win", p)
	}
	if !p.HasRepo {
		t.Error("HasRepo = false, want the repo classification to survive the override")
	}
}

// The reason the table exists: no marker file at all, and the repo still shows up configured.
func TestRepoEntryCreatesProjectWithoutMarker(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "private-thing")
	testutil.Init(t, proj)

	projects, err := Scan(cfgEntries(map[string]config.RepoConfig{
		proj: {Name: "private-thing", PrimaryGroup: "g"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 {
		t.Fatalf("projects = %+v, want the config-declared repo", projects)
	}
	if !projects[0].FromConfig || projects[0].PrimaryGroup != "g" || projects[0].MarkerErr != "" {
		t.Errorf("p = %+v", projects[0])
	}
}

// No name in the entry means the folder name, exactly like a marker that omits it.
func TestRepoEntryWithoutNameUsesFolder(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "folder-name")
	testutil.Init(t, proj)

	projects, err := Scan(cfgEntries(map[string]config.RepoConfig{proj: {PrimaryGroup: "g"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].Name != "folder-name" {
		t.Fatalf("projects = %+v, want the folder name", projects)
	}
}

// A secondary group without a primary is ignored, the same rule the marker follows.
func TestRepoEntryIgnoresSecondaryWithoutPrimary(t *testing.T) {
	proj := filepath.Join(t.TempDir(), "api")
	testutil.Init(t, proj)

	projects, err := Scan(cfgEntries(map[string]config.RepoConfig{proj: {SecondaryGroup: "backend"}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].SecondaryGroup != "" {
		t.Fatalf("projects = %+v, want the orphan secondary dropped", projects)
	}
}

// A typo in the key must be a notice, never one repo fewer with no explanation.
func TestRepoEntryMissingDirWarns(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone")
	_, err := Scan(cfgEntries(map[string]config.RepoConfig{missing: {Name: "gone"}}))
	if err == nil {
		t.Fatal("err = nil, want an unreadable-repo warning")
	}
}

// The prompt follows the same ownership rule as the rest of the entry: a marker prompt must not leak through an entry that declares none.
func TestRepoEntryOwnsPrompt(t *testing.T) {
	proj := t.TempDir()
	testutil.Init(t, proj)
	if err := os.WriteFile(filepath.Join(proj, ".gitdash.toml"), []byte("[ai.pull]\nprompt = \"from-marker\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := cfgEntries(map[string]config.RepoConfig{
		proj: {AI: map[string]config.RepoAIAction{"pull": {Prompt: "from-config"}}},
	})
	got, err := MarkerPrompt(cfg, proj, "pull")
	if err != nil {
		t.Fatal(err)
	}
	if got != "from-config" {
		t.Errorf("prompt = %q, want the config one", got)
	}

	cfg.RepoEntries[proj] = config.RepoConfig{}
	got, err = MarkerPrompt(cfg, proj, "pull")
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("prompt = %q, want none: the entry owns the repo", got)
	}
}
