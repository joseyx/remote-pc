package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	GitHubOwner = "joseyx"
	GitHubRepo  = "remote-pc"
	ApiURL      = "https://api.github.com/repos/" + GitHubOwner + "/" + GitHubRepo + "/releases/latest"
	UserAgent   = "Orbit-Updater"

	// launcherFileName is orbitw.exe, the windowless launcher the Windows autostart entry runs.
	launcherFileName = "orbitw.exe"
)

// ReleaseInfo holds details about the latest available release and whether an update is needed.
type ReleaseInfo struct {
	CurrentVersion   string `json:"currentVersion"`
	LatestVersion    string `json:"latestVersion"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	ReleaseName      string `json:"releaseName"`
	Changelog        string `json:"changelog"`
	ReleaseURL       string `json:"releaseUrl"`
	PublishedAt      string `json:"publishedAt"`
	AssetDownloadURL string `json:"assetDownloadUrl"`
	AssetName        string `json:"assetName"`
	AssetSize        int64  `json:"assetSize"`
	InstallerURL     string `json:"installerUrl,omitempty"`
}

type ghReleaseResponse struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckUpdate queries GitHub for the latest release and compares versions.
func CheckUpdate(currentVersion string) (*ReleaseInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", ApiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating update request: %w", err)
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/vnd.github.v3+json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error connecting to update server: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status checking updates: %s", resp.Status)
	}

	var ghRel ghReleaseResponse
	if err := json.NewDecoder(resp.Body).Decode(&ghRel); err != nil {
		return nil, fmt.Errorf("error decoding release metadata: %w", err)
	}

	latestVer := strings.TrimPrefix(ghRel.TagName, "v")
	currentClean := strings.TrimPrefix(currentVersion, "v")
	cmp := CompareVersions(currentClean, latestVer)
	updateAvailable := cmp < 0

	// Select matching asset based on OS and ARCH
	targetAssetName := getExpectedAssetName(runtime.GOOS, runtime.GOARCH)
	var matchedAsset *ghAsset
	var installerAsset *ghAsset

	for i := range ghRel.Assets {
		asset := &ghRel.Assets[i]
		if asset.Name == targetAssetName {
			matchedAsset = asset
		}
		if asset.Name == "Orbit-Setup.exe" {
			installerAsset = asset
		}
	}

	info := &ReleaseInfo{
		CurrentVersion:  currentVersion,
		LatestVersion:   latestVer,
		UpdateAvailable: updateAvailable,
		ReleaseName:     ghRel.Name,
		Changelog:       ghRel.Body,
		ReleaseURL:      ghRel.HTMLURL,
		PublishedAt:     ghRel.PublishedAt.Format(time.RFC3339),
	}

	if matchedAsset != nil {
		info.AssetDownloadURL = matchedAsset.BrowserDownloadURL
		info.AssetName = matchedAsset.Name
		info.AssetSize = matchedAsset.Size
	}
	if installerAsset != nil {
		info.InstallerURL = installerAsset.BrowserDownloadURL
	}

	return info, nil
}

// ApplyUpdate downloads the release asset and updates the running binary in-place.
func ApplyUpdate(info *ReleaseInfo) error {
	if info.AssetDownloadURL == "" {
		return fmt.Errorf("no matching release binary asset found for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	exePath, err := os.Executable()
	if err != nil {
		exePath = os.Args[0]
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return fmt.Errorf("failed to resolve executable path: %w", err)
	}

	// 1. Download asset into memory/temp buffer
	data, err := downloadAsset(info.AssetDownloadURL)
	if err != nil {
		return fmt.Errorf("error downloading update asset: %w", err)
	}

	// 2. Extract and update binary
	exeDir := filepath.Dir(exePath)
	if runtime.GOOS == "windows" {
		return applyWindowsUpdate(exePath, exeDir, data)
	}
	return applyUnixUpdate(exePath, exeDir, data)
}

func downloadAsset(url string) ([]byte, error) {
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed with HTTP %s", resp.Status)
	}

	return io.ReadAll(resp.Body)
}

func applyWindowsUpdate(exePath, exeDir string, zipData []byte) error {
	reader, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return fmt.Errorf("invalid zip archive: %w", err)
	}

	var orbitBinary []byte
	var remotepcBinary []byte
	var launcherBinary []byte

	for _, f := range reader.File {
		name := filepath.Base(f.Name)
		var dst *[]byte
		switch {
		case strings.EqualFold(name, "orbit.exe"):
			dst = &orbitBinary
		case strings.EqualFold(name, "remotepc-server.exe"):
			dst = &remotepcBinary
		case strings.EqualFold(name, launcherFileName):
			dst = &launcherBinary
		default:
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			// A corrupt entry (zip.ErrChecksum comes with the data read so far) must not replace a
			// working binary; nothing has been touched yet.
			return fmt.Errorf("failed to read %s from the archive: %w", name, err)
		}
		*dst = data
	}

	if len(orbitBinary) == 0 {
		return fmt.Errorf("archive does not contain orbit.exe")
	}

	// On Windows a running executable can be renamed but not overwritten: move it aside first.
	oldExe, err := moveAside(exePath)
	if err != nil {
		return fmt.Errorf("failed to move current executable (permission denied?): %w", err)
	}

	// Write new binary
	if err := os.WriteFile(exePath, orbitBinary, 0755); err != nil {
		// Rollback on failure
		_ = os.Rename(oldExe, exePath)
		return fmt.Errorf("failed to write new executable: %w", err)
	}

	// Also update remotepc-server.exe if present
	remotepcPath := filepath.Join(exeDir, "remotepc-server.exe")
	if _, err := os.Stat(remotepcPath); err == nil {
		if _, err := moveAside(remotepcPath); err == nil {
			if len(remotepcBinary) > 0 {
				_ = os.WriteFile(remotepcPath, remotepcBinary, 0755)
			} else {
				_ = os.WriteFile(remotepcPath, orbitBinary, 0755)
			}
		}
	}

	// Install or update orbitw.exe, the windowless autostart launcher. Releases before it existed
	// do not ship it, and an install that predates it does not have it yet. orbit.exe is already
	// updated at this point and the launcher is optional (it starts orbit.exe by name), so a
	// failure is logged rather than reported as a failed update.
	if len(launcherBinary) > 0 {
		if err := installLauncher(filepath.Join(exeDir, launcherFileName), launcherBinary); err != nil {
			log.Printf("[Updater] orbit.exe was updated, but %s was not: %v", launcherFileName, err)
		}
	}

	// Cleanup old binary if possible, ignore error if locked until process exit
	_ = os.Remove(oldExe)

	return nil
}

// installLauncher puts a new orbitw.exe at path. It writes the file under a temporary name in the
// same folder and renames it into place only once it is complete, so a failed write (a full disk,
// say) never leaves a truncated launcher for the Run key or MigrateLegacyLauncher to pick up. The
// current launcher is moved aside first in case it is running, and restored if the new one cannot
// take its place.
func installLauncher(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".orbitw-update-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to write new launcher: %w", err)
	}

	backup := ""
	if _, err := os.Stat(path); err == nil {
		if backup, err = moveAside(path); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("failed to move current launcher aside: %w", err)
		}
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		if backup != "" {
			if restoreErr := os.Rename(backup, path); restoreErr != nil {
				return fmt.Errorf("failed to replace launcher (%w) and to restore the previous one: %v", err, restoreErr)
			}
		}
		return fmt.Errorf("failed to replace launcher: %w", err)
	}
	return nil
}

func applyUnixUpdate(exePath, exeDir string, tarGzData []byte) error {
	gzr, err := gzip.NewReader(bytes.NewReader(tarGzData))
	if err != nil {
		return fmt.Errorf("invalid gzip archive: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var newBinary []byte

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("error reading tar archive: %w", err)
		}

		baseName := filepath.Base(header.Name)
		if baseName == "orbit" && (header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA) {
			newBinary, err = io.ReadAll(tr)
			if err != nil {
				return fmt.Errorf("error reading binary from archive: %w", err)
			}
			break
		}
	}

	if len(newBinary) == 0 {
		return fmt.Errorf("archive does not contain orbit executable")
	}

	// Write to temporary file in the same directory (guarantees same filesystem for atomic rename)
	tempFile, err := os.CreateTemp(exeDir, ".orbit-update-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file for update: %w", err)
	}
	tempPath := tempFile.Name()

	if _, err := tempFile.Write(newBinary); err != nil {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to write updated binary: %w", err)
	}
	_ = tempFile.Close()

	if err := os.Chmod(tempPath, 0755); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to set executable permissions: %w", err)
	}

	// Atomic replacement
	if err := os.Rename(tempPath, exePath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("failed to replace executable: %w", err)
	}

	// If remotepc-server exists in exeDir, update it as well
	remotepcPath := filepath.Join(exeDir, "remotepc-server")
	if fi, err := os.Lstat(remotepcPath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			// Symlink: ensure it points to orbit
			_ = os.Remove(remotepcPath)
			_ = os.Symlink(filepath.Base(exePath), remotepcPath)
		} else {
			// Regular file: duplicate binary
			_ = os.WriteFile(remotepcPath, newBinary, 0755)
		}
	}

	return nil
}

// moveAside renames path to a backup so a new file can take its name, and returns the backup.
//
// The backup is normally path+".old". On Windows that name can stay taken: a backup left by the
// previous update is still mapped while any process started from it runs (the terminal hosts
// survive daemon restarts, and so do the MCP servers of open agent sessions), and a mapped
// executable cannot be deleted or replaced. Then the backup gets a unique path.*.old name.
func moveAside(path string) (string, error) {
	backup := path + ".old"
	if err := os.Remove(backup); err == nil || errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(path, backup); err != nil {
			return "", err
		}
		return backup, nil
	}

	// Reserve a unique name, then move the file over the empty placeholder.
	placeholder, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.old")
	if err != nil {
		return "", err
	}
	backup = placeholder.Name()
	_ = placeholder.Close()
	if err := os.Rename(path, backup); err != nil {
		_ = os.Remove(backup)
		return "", err
	}
	return backup, nil
}

// CleanOldBinaries removes the backups left by previous updates (name.old and name.*.old for the
// executable, remotepc-server.exe and orbitw.exe). Backups still in use are skipped: a later start
// removes them.
func CleanOldBinaries(exePath string) {
	exeDir := filepath.Dir(exePath)
	entries, err := os.ReadDir(exeDir)
	if err != nil {
		return
	}
	bases := []string{filepath.Base(exePath), "remotepc-server.exe", launcherFileName}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		for _, base := range bases {
			if isBackupOf(e.Name(), base) {
				_ = os.Remove(filepath.Join(exeDir, e.Name()))
				break
			}
		}
	}
}

// isBackupOf reports whether name is base.old or base.<anything>.old.
func isBackupOf(name, base string) bool {
	return strings.HasPrefix(name, base+".") && strings.HasSuffix(name, ".old")
}

func getExpectedAssetName(goos, goarch string) string {
	switch goos {
	case "windows":
		return fmt.Sprintf("orbit-windows-%s.zip", goarch)
	case "linux":
		return fmt.Sprintf("orbit-linux-%s.tar.gz", goarch)
	case "darwin":
		return fmt.Sprintf("orbit-darwin-%s.tar.gz", goarch)
	default:
		return fmt.Sprintf("orbit-%s-%s.tar.gz", goos, goarch)
	}
}

// CompareVersions compares two versions by semver precedence (e.g. "1.0.0" and "1.1.0", or
// "2.0.0-alpha.1"). Returns -1 if v1 < v2, 0 if v1 == v2, 1 if v1 > v2. A pre-release comes
// before its release (2.0.0-alpha.1 < 2.0.0-beta.1 < 2.0.0), so an Orbit on a pre-release is
// offered the next one and the final release; build metadata (+...) counts for nothing.
func CompareVersions(v1, v2 string) int {
	core1, pre1 := splitSemver(v1)
	core2, pre2 := splitSemver(v2)

	nums1 := versionNumbers(core1)
	nums2 := versionNumbers(core2)

	for i := 0; i < 3; i++ {
		if c := compareNumbers(nums1[i], nums2[i]); c != 0 {
			return c
		}
	}

	return comparePrerelease(pre1, pre2)
}

// splitSemver splits a version into its numbers and its pre-release: "v2.0.0-alpha.1+b5" gives
// "2.0.0" and "alpha.1".
func splitSemver(v string) (core, pre string) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if idx := strings.IndexByte(v, '+'); idx != -1 {
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '-'); idx != -1 {
		return v[:idx], v[idx+1:]
	}
	return v, ""
}

// comparePrerelease orders two pre-releases of the same version, as semver does. None (the
// release itself) comes last. Otherwise they compare identifier by identifier: numbers by value
// and before words, words alphabetically, and when one runs out first, it comes first.
func comparePrerelease(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	idsA, idsB := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(idsA) && i < len(idsB); i++ {
		if c := compareIdentifier(idsA[i], idsB[i]); c != 0 {
			return c
		}
	}
	switch {
	case len(idsA) < len(idsB):
		return -1
	case len(idsA) > len(idsB):
		return 1
	}
	return 0
}

func compareIdentifier(a, b string) int {
	numA, numB := isNumber(a), isNumber(b)
	switch {
	case numA && numB:
		return compareNumbers(a, b)
	case numA:
		return -1 // a number comes before a word
	case numB:
		return 1
	}
	return strings.Compare(a, b)
}

// isNumber reports whether s is a run of digits, the form of a numeric version part.
func isNumber(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// compareNumbers compares two runs of digits by value, however long they are: no number of
// digits overflows, unlike parsing them into an integer.
func compareNumbers(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return strings.Compare(a, b)
}

// versionNumbers returns the major, minor and patch numbers of a version's core, as digits. A
// part that is missing or not a number counts as 0, so a build such as "dev" is older than any
// release.
func versionNumbers(core string) [3]string {
	result := [3]string{"0", "0", "0"}
	parts := strings.Split(core, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		if isNumber(parts[i]) {
			result[i] = parts[i]
		}
	}
	return result
}
