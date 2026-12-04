package updater

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// blockBackup leaves at path something that can be neither removed nor replaced, like a backup
// that a process started two versions ago is still running from (Windows does not delete or
// replace a mapped executable). A non-empty directory behaves the same on every platform.
func blockBackup(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(path, "keep"), "x")
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func TestMoveAside(t *testing.T) {
	t.Run("without a previous backup", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "orbit.exe")
		writeFile(t, exe, "current")
		backup, err := moveAside(exe)
		if err != nil {
			t.Fatal(err)
		}
		if backup != exe+".old" || readFile(t, backup) != "current" {
			t.Errorf("backup = %s", backup)
		}
		if _, err := os.Stat(exe); !os.IsNotExist(err) {
			t.Errorf("the executable must be moved away (stat err %v)", err)
		}
	})

	t.Run("a free previous backup is replaced", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "orbit.exe")
		writeFile(t, exe, "current")
		writeFile(t, exe+".old", "previous")
		backup, err := moveAside(exe)
		if err != nil {
			t.Fatal(err)
		}
		if backup != exe+".old" || readFile(t, backup) != "current" {
			t.Errorf("backup = %s with %q", backup, readFile(t, backup))
		}
	})

	t.Run("a backup still in use gets a unique name", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "orbit.exe")
		writeFile(t, exe, "current")
		blockBackup(t, exe+".old")
		backup, err := moveAside(exe)
		if err != nil {
			t.Fatalf("moveAside: %v", err)
		}
		base := filepath.Base(backup)
		if backup == exe+".old" || !strings.HasPrefix(base, "orbit.exe.") || !strings.HasSuffix(base, ".old") {
			t.Errorf("backup = %s, want a unique orbit.exe.*.old", base)
		}
		if readFile(t, backup) != "current" {
			t.Errorf("backup content = %q", readFile(t, backup))
		}
		if readFile(t, filepath.Join(exe+".old", "keep")) != "x" {
			t.Error("the blocked backup must be left alone")
		}
	})
}

// On Windows a file open without FILE_SHARE_DELETE cannot be removed or replaced: the same
// failure as a backup that an old terminal or MCP process is still running from.
func TestMoveAsideWithAnOpenBackupOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "orbit.exe")
	writeFile(t, exe, "current")
	writeFile(t, exe+".old", "two versions ago")
	f, err := os.Open(exe + ".old")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	backup, err := moveAside(exe)
	if err != nil {
		t.Fatalf("moveAside: %v", err)
	}
	if backup == exe+".old" || readFile(t, backup) != "current" {
		t.Errorf("backup = %s", backup)
	}
}

func zipWith(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The reported failure: the previous update left orbit.exe.old, and terminals opened before it
// still run from that file, so the next update could not move orbit.exe aside.
func TestApplyWindowsUpdateWithABackupInUse(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "orbit.exe")
	writeFile(t, exe, "1.11")
	blockBackup(t, exe+".old")

	if err := applyWindowsUpdate(exe, dir, zipWith(t, map[string]string{"orbit.exe": "1.12"})); err != nil {
		t.Fatalf("applyWindowsUpdate: %v", err)
	}
	if got := readFile(t, exe); got != "1.12" {
		t.Errorf("orbit.exe = %q, want the new version", got)
	}
}

func TestCleanOldBinaries(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "orbit.exe")
	writeFile(t, exe, "running")
	for _, n := range []string{
		"orbit.exe.old", "orbit.exe.123456.old", "orbit.exe.20261109155045.old",
		"remotepc-server.exe", "remotepc-server.exe.old", "remotepc-server.exe.987.old",
		"orbitw.exe", "orbitw.exe.old", "orbitw.exe.55.old",
		"orbit.old5.exe", "orbit.log", "notes.old",
	} {
		writeFile(t, filepath.Join(dir, n), n)
	}
	blockBackup(t, filepath.Join(dir, "orbit.exe.777.old")) // still in use: skipped silently

	CleanOldBinaries(exe)

	want := []string{"notes.old", "orbit.exe", "orbit.exe.777.old", "orbit.log", "orbit.old5.exe", "orbitw.exe", "remotepc-server.exe"}
	if got := names(t, dir); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("left after cleanup:\n got %v\nwant %v", got, want)
	}
}

// An install from before orbitw.exe existed gets it with the first update that ships it, and later
// updates replace it. A release without it leaves the installed launcher alone.
func TestApplyWindowsUpdateInstallsTheLauncher(t *testing.T) {
	cases := []struct {
		name      string
		installed string // current orbitw.exe; "" if there is none
		shipped   string // orbitw.exe in the release zip; "" if it has none
		want      string // orbitw.exe after the update; "" if there must be none
	}{
		{"first release that ships it", "", "1.15", "1.15"},
		{"later release", "1.15", "1.16", "1.16"},
		{"release without it", "1.15", "", "1.15"},
		{"neither", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "orbit.exe")
			launcher := filepath.Join(dir, "orbitw.exe")
			writeFile(t, exe, "old")
			if c.installed != "" {
				writeFile(t, launcher, c.installed)
			}
			files := map[string]string{"orbit.exe": "new"}
			if c.shipped != "" {
				files["orbitw.exe"] = c.shipped
			}

			if err := applyWindowsUpdate(exe, dir, zipWith(t, files)); err != nil {
				t.Fatalf("applyWindowsUpdate: %v", err)
			}

			_, err := os.Stat(launcher)
			switch {
			case c.want == "" && err == nil:
				t.Errorf("orbitw.exe exists, want none")
			case c.want != "" && err != nil:
				t.Errorf("orbitw.exe missing: %v", err)
			case c.want != "":
				if got := readFile(t, launcher); got != c.want {
					t.Errorf("orbitw.exe = %q, want %q", got, c.want)
				}
			}
			assertNoLauncherTempFiles(t, dir)
		})
	}
}

// assertNoLauncherTempFiles checks that installLauncher removed or renamed its temporary file.
func assertNoLauncherTempFiles(t *testing.T, dir string) {
	t.Helper()
	for _, n := range names(t, dir) {
		if strings.HasPrefix(n, ".orbitw-update-") {
			t.Errorf("temporary launcher left behind: %s", n)
		}
	}
}

// zipWithBadChecksum builds a release zip whose entry `bad` has a CRC-32 that does not match its
// content, so reading it yields the data together with zip.ErrChecksum.
func zipWithBadChecksum(t *testing.T, good map[string]string, bad, badContent string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range good {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	w, err := zw.CreateRaw(&zip.FileHeader{
		Name:               bad,
		Method:             zip.Store,
		CRC32:              crc32.ChecksumIEEE([]byte(badContent)) ^ 0xFFFFFFFF,
		CompressedSize64:   uint64(len(badContent)),
		UncompressedSize64: uint64(len(badContent)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(badContent)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A corrupt entry in the release zip fails the update before any executable is touched, whether
// it is orbit.exe itself or the launcher.
func TestApplyWindowsUpdateRejectsACorruptEntry(t *testing.T) {
	for _, bad := range []string{"orbit.exe", "orbitw.exe"} {
		t.Run(bad, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "orbit.exe")
			launcher := filepath.Join(dir, "orbitw.exe")
			writeFile(t, exe, "old")
			writeFile(t, launcher, "1.15")
			good := map[string]string{"orbit.exe": "new", "orbitw.exe": "1.16"}
			delete(good, bad)

			err := applyWindowsUpdate(exe, dir, zipWithBadChecksum(t, good, bad, "corrupt"))
			if !errors.Is(err, zip.ErrChecksum) {
				t.Fatalf("applyWindowsUpdate error = %v, want zip.ErrChecksum", err)
			}
			if got := readFile(t, exe); got != "old" {
				t.Errorf("orbit.exe = %q, want it untouched", got)
			}
			if got := readFile(t, launcher); got != "1.15" {
				t.Errorf("orbitw.exe = %q, want it untouched", got)
			}
			if got := names(t, dir); strings.Join(got, ",") != "orbit.exe,orbitw.exe" {
				t.Errorf("files after a rejected update: %v", got)
			}
		})
	}
}

// A launcher that cannot be moved aside (on Windows, a file open without FILE_SHARE_DELETE cannot
// be renamed) is kept as it is, and orbit.exe is still updated.
func TestApplyWindowsUpdateKeepsALauncherItCannotReplace(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "orbit.exe")
	launcher := filepath.Join(dir, "orbitw.exe")
	writeFile(t, exe, "old")
	writeFile(t, launcher, "1.15")
	f, err := os.Open(launcher)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if err := applyWindowsUpdate(exe, dir, zipWith(t, map[string]string{"orbit.exe": "new", "orbitw.exe": "1.16"})); err != nil {
		t.Fatalf("applyWindowsUpdate: %v", err)
	}
	if got := readFile(t, exe); got != "new" {
		t.Errorf("orbit.exe = %q, want the new version", got)
	}
	if got := readFile(t, launcher); got != "1.15" {
		t.Errorf("orbitw.exe = %q, want the launcher that could not be replaced", got)
	}
	assertNoLauncherTempFiles(t, dir)
}
