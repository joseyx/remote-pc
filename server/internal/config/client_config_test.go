package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadClientConfig_TrustsOnlyTheSavedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "server.config.json"), []byte(`{"port":"2222","authToken":"saved-token"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// The daemon may have been started with -port, which beats these variables, and it saved the
	// value it used: the caller's environment must not be applied again.
	t.Setenv("ORBIT_PORT", "1111")
	t.Setenv("ORBIT_TOKEN", "env-token")

	port, token := ReadClientConfig(dir)
	if port != "2222" || token != "saved-token" {
		t.Fatalf("got port=%q token=%q, want the saved 2222/saved-token", port, token)
	}
}

func TestReadClientConfig_DefaultsWithoutFileOrFolder(t *testing.T) {
	// A server.config.json in the caller's current folder (an agent's project) must never be read.
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "server.config.json"), []byte(`{"port":"9999","authToken":"wrong"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	chdirForTest(t, cwd)

	for _, dir := range []string{"", t.TempDir()} {
		if port, token := ReadClientConfig(dir); port != "8080" || token != "" {
			t.Fatalf("ReadClientConfig(%q) = %q/%q, want the default port and no token", dir, port, token)
		}
	}
}

func TestFindDataDir_OnlyLooks(t *testing.T) {
	existing := t.TempDir()
	t.Setenv("ORBIT_DATA_DIR", existing)
	if dir, ok := FindDataDir(); !ok || dir != filepath.Clean(existing) {
		t.Fatalf("FindDataDir() = %q, %v; want %q", dir, ok, existing)
	}

	missing := filepath.Join(t.TempDir(), "not-created")
	t.Setenv("ORBIT_DATA_DIR", missing)
	if dir, ok := FindDataDir(); ok || dir != "" {
		t.Fatalf("FindDataDir() = %q, %v for a missing folder; want not found", dir, ok)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("FindDataDir must not create %s", missing)
	}
}

func TestFindDataDir_RelativePathIsReadFromTheExecutableFolder(t *testing.T) {
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "data-rel-test"), 0o755); err != nil {
		t.Fatal(err)
	}
	chdirForTest(t, cwd)
	t.Setenv("ORBIT_DATA_DIR", "data-rel-test")

	// The folder exists below the current folder, not below the test binary: it must not be found.
	if dir, ok := FindDataDir(); ok {
		t.Fatalf("a relative ORBIT_DATA_DIR was read from the current folder: %q", dir)
	}
}

// chdirForTest changes the current folder for one test (t.Chdir needs Go 1.24; CI runs 1.23).
func chdirForTest(t *testing.T, dir string) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
}
