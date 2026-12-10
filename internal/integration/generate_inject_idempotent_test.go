package integration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const golangciBefore = "linters:\n  rules:\n    # tag:context-boundaries\n"

const golangciAfterOneInject = golangciBefore +
	"    context-content-content:\n      deny: x\n    context-content-content-root:\n      deny: y\n"

func setupWireGenerator(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".tagconfig.json"), []byte(
		`{"env":{"TAG_PATH":".tag","TAG_SHARED_PATH":"_shared","TAG_BUNDLE_PATH":"_bundles"}}`,
	), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".tag", "_shared"), 0o750))
	genDir := filepath.Join(dir, ".tag", "wire")
	require.NoError(t, os.MkdirAll(genDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(genDir, "wire.go"), []byte(
		"---\nto: internal/{{ name }}/wire.go\n---\npackage {{ name }}\n",
	), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(genDir, "rules.yml"), []byte(
		"---\nto: .golangci.yml\ninject: true\nafter: \"# tag:context-boundaries\"\n---\n"+
			"context-content-{{ name }}:\n  deny: x\ncontext-content-{{ name }}-root:\n  deny: y\n",
	), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".golangci.yml"), []byte(golangciBefore), 0o600))
	return dir
}

func runTag(t *testing.T, dir string, args ...string) (stdout, stderr []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stdout, stderr, err := runTagSubprocess(t, ctx, dir, args...)
	require.NoError(t, err, "stderr: %s", stderr)
	return stdout, stderr
}

type generateJSON struct {
	Files []struct {
		Path   string `json:"path"`
		Action string `json:"action"`
	} `json:"files"`
	Skipped  int `json:"skipped"`
	Modified int `json:"modified"`
}

func TestIT_GenerateInject_SecondRunSkipsBlockAlreadyPresent(t *testing.T) {
	dir := setupWireGenerator(t)
	golangci := filepath.Join(dir, ".golangci.yml")

	runTag(t, dir, "generate", "wire", "content", "--no-hooks")
	got, err := os.ReadFile(golangci)
	require.NoError(t, err)
	require.Equal(t, golangciAfterOneInject, string(got))

	dryOut, dryErr := runTag(t, dir, "generate", "wire", "content", "--no-hooks", "--on-existing", "skip", "--dry-run")
	assert.NotContains(t, string(dryOut)+string(dryErr), "deny: x", "dry run must show no diff for a skipped inject")

	stdout, _ := runTag(t, dir, "generate", "wire", "content", "--no-hooks", "--on-existing", "skip", "--format", "json")
	var doc generateJSON
	require.NoError(t, json.Unmarshal(stdout, &doc))
	assert.Equal(t, 2, doc.Skipped)
	assert.Equal(t, 0, doc.Modified)
	actions := map[string]string{}
	for _, f := range doc.Files {
		actions[f.Path] = f.Action
	}
	assert.Equal(t, "skip", actions[".golangci.yml"])

	got, err = os.ReadFile(golangci)
	require.NoError(t, err)
	assert.Equal(t, golangciAfterOneInject, string(got))
	assert.Equal(t, 1, strings.Count(string(got), "context-content-content:"))
	assert.Equal(t, 1, strings.Count(string(got), "context-content-content-root:"))

	textOut, _ := runTag(t, dir, "generate", "wire", "content", "--no-hooks", "--on-existing", "skip", "--verbose")
	assert.Contains(t, string(textOut), "skipped      .golangci.yml")
}

func TestIT_GenerateInject_UndoOfSkippedRunKeepsFirstBlock(t *testing.T) {
	dir := setupWireGenerator(t)
	golangci := filepath.Join(dir, ".golangci.yml")

	runTag(t, dir, "generate", "wire", "content", "--no-hooks")
	runTag(t, dir, "generate", "wire", "content", "--no-hooks", "--on-existing", "skip")

	listOut, _ := runTag(t, dir, "undo", "--list", "--format", "json")
	var list struct {
		Generations []struct {
			FileCount int `json:"file_count"`
		} `json:"generations"`
	}
	require.NoError(t, json.Unmarshal(listOut, &list))
	require.Len(t, list.Generations, 2)
	assert.Equal(t, 0, list.Generations[0].FileCount, "a skipped inject must not be recorded")

	runTag(t, dir, "undo", "--yes")

	got, err := os.ReadFile(golangci)
	require.NoError(t, err)
	assert.Equal(t, golangciAfterOneInject, string(got))
	assert.FileExists(t, filepath.Join(dir, "internal", "content", "wire.go"))
}
