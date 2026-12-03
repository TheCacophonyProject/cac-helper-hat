package releases

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// writeZip builds an archive with the given paths, like the one spool-py
// publishes where everything sits under a single directory.
func writeZip(t *testing.T, path string, names ...string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for _, name := range names {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestContentDirStepsIntoAWrappingDirectory(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root, "")

	tagDir := filepath.Join(root, "spool-py", "v0.0.7")
	if err := os.MkdirAll(tagDir, 0755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(tagDir, "spool.zip")
	writeZip(t, archive, "mpy/main.py", "mpy/util.mpy")
	if err := extract(archive, filepath.Join(tagDir, contentSubdir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "spool-py", "current"), []byte("v0.0.7"), 0644); err != nil {
		t.Fatal(err)
	}

	got := store.ContentDir("spool-py")
	want := filepath.Join(tagDir, contentSubdir, "mpy")
	if got != want {
		t.Fatalf("ContentDir = %s, want %s", got, want)
	}

	// The archive must not be somewhere it would be copied onto the board.
	entries, err := os.ReadDir(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".zip" {
			t.Fatalf("the archive is inside the content directory: %s", e.Name())
		}
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 files, got %d", len(entries))
	}
}

func TestContentDirWithNoWrappingDirectory(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root, "")
	tagDir := filepath.Join(root, "thing", "v1.0.0")
	if err := os.MkdirAll(tagDir, 0755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(tagDir, "thing.zip")
	writeZip(t, archive, "main.py", "lib/util.py")
	if err := extract(archive, filepath.Join(tagDir, contentSubdir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "thing", "current"), []byte("v1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}

	if got, want := store.ContentDir("thing"), filepath.Join(tagDir, contentSubdir); got != want {
		t.Fatalf("ContentDir = %s, want %s", got, want)
	}
}

func TestFindFileLocatesTheHex(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root, "")
	tagDir := filepath.Join(root, "solar-battery-firmware", "v0.3.0")
	if err := os.MkdirAll(tagDir, 0755); err != nil {
		t.Fatal(err)
	}
	hex := filepath.Join(tagDir, "firmware-v0.3.0.hex")
	if err := os.WriteFile(hex, []byte(":00000001FF"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "solar-battery-firmware", "current"), []byte("v0.3.0"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := store.FindFile("solar-battery-firmware", ".hex"); got != hex {
		t.Fatalf("FindFile = %s, want %s", got, hex)
	}
}

func TestExtractKeepsEntriesInsideTheTargetDirectory(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "bad.zip")
	writeZip(t, archive, "../escaped.py", "sub/ok.py")
	out := filepath.Join(root, "out")
	if err := extract(archive, out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "escaped.py")); err == nil {
		t.Fatal("an archive entry was written outside the target directory")
	}
	for _, want := range []string{"escaped.py", filepath.Join("sub", "ok.py")} {
		if _, err := os.Stat(filepath.Join(out, want)); err != nil {
			t.Fatalf("expected %s inside the target directory: %v", want, err)
		}
	}
}
