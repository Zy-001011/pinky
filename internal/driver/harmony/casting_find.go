package harmony

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Device-side filename we push. Different from HOScrcpy's libscreen_casting.z.so
// so the two tools do not overwrite each other. Huawei's signature covers the
// file bytes, not the name.
const castingRemoteName = "pinky_casting.z.so"

// ErrNoCastingExtension means no Huawei-signed screen-casting .so was found
// on this computer (and none is already on the phone).
var ErrNoCastingExtension = fmt.Errorf("HarmonyOS live mirror needs a Huawei-signed screen-casting extension (.so). Install HOScrcpy or set PINKY_HARMONY_CASTING_SO to the .so (or PINKY_HOSCRCPY_JAR to hosScrcpy-*-beta.jar). Pinky does not ship that proprietary binary")

// castingSO is a host-side path to a casting extension ready to push.
type castingSO struct {
	Path   string
	Source string // how it was found, for logs/errors
}

// findCastingExtension looks for a Huawei-signed casting .so without bundling
// one in the Pinky install. Order: env path → env jar → common install dirs →
// extract from a found hosScrcpy jar into the user cache.
func findCastingExtension() (castingSO, error) {
	if p := strings.TrimSpace(os.Getenv("PINKY_HARMONY_CASTING_SO")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Size() > 0 {
			return castingSO{Path: p, Source: "PINKY_HARMONY_CASTING_SO"}, nil
		}
		return castingSO{}, fmt.Errorf("%w: PINKY_HARMONY_CASTING_SO=%q is missing or empty", ErrNoCastingExtension, p)
	}
	if jar := strings.TrimSpace(os.Getenv("PINKY_HOSCRCPY_JAR")); jar != "" {
		so, err := extractCastingFromJAR(jar)
		if err != nil {
			return castingSO{}, fmt.Errorf("%w: PINKY_HOSCRCPY_JAR: %v", ErrNoCastingExtension, err)
		}
		return so, nil
	}
	if home := strings.TrimSpace(os.Getenv("PINKY_HOSCRCPY_HOME")); home != "" {
		if so, ok := findCastingUnder(home); ok {
			return so, nil
		}
	}
	for _, dir := range castingSearchDirs() {
		if so, ok := findCastingUnder(dir); ok {
			return so, nil
		}
	}
	return castingSO{}, ErrNoCastingExtension
}

func castingSearchDirs() []string {
	var out []string
	home, _ := os.UserHomeDir()
	cache, _ := os.UserCacheDir()
	local := os.Getenv("LOCALAPPDATA")
	if local == "" && home != "" && runtime.GOOS == "windows" {
		local = filepath.Join(home, "AppData", "Local")
	}
	add := func(p string) {
		if p != "" {
			out = append(out, p)
		}
	}
	add(filepath.Join(cache, "pinky", "harmony-casting"))
	add(filepath.Join(cache, "HOScrcpy"))
	add(filepath.Join(local, "HOScrcpy"))
	add(filepath.Join(home, "HOScrcpy"))
	add(filepath.Join(home, "Downloads"))
	add(filepath.Join(home, "Desktop"))
	// DevEco / Hypium plugin locations (best-effort; layout varies by version).
	if local != "" {
		add(filepath.Join(local, "Huawei", "DevEcoStudio"))
		add(filepath.Join(local, "Huawei"))
	}
	if runtime.GOOS == "darwin" {
		add("/Applications/DevEco-Studio.app")
		add(filepath.Join(home, "Library", "Application Support", "Huawei"))
	}
	if runtime.GOOS == "linux" {
		add(filepath.Join(home, ".local", "share", "Huawei"))
		add("/opt/DevEco-Studio")
	}
	return out
}

func findCastingUnder(root string) (castingSO, bool) {
	if root == "" {
		return castingSO{}, false
	}
	st, err := os.Stat(root)
	if err != nil {
		return castingSO{}, false
	}
	if !st.IsDir() {
		if isCastingSOName(filepath.Base(root)) {
			return castingSO{Path: root, Source: root}, true
		}
		if strings.HasSuffix(strings.ToLower(root), ".jar") {
			if so, err := extractCastingFromJAR(root); err == nil {
				return so, true
			}
		}
		return castingSO{}, false
	}
	var foundSO, foundJAR string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			// Cap walk depth roughly by skipping huge trees.
			if d != nil && d.IsDir() {
				base := d.Name()
				if base == "node_modules" || base == ".git" || base == "Caches" {
					return filepath.SkipDir
				}
			}
			return nil
		}
		name := d.Name()
		low := strings.ToLower(name)
		if foundSO == "" && isCastingSOName(name) {
			foundSO = path
			return filepath.SkipAll
		}
		if foundJAR == "" && strings.HasPrefix(low, "hosscrcpy") && strings.HasSuffix(low, ".jar") {
			foundJAR = path
		}
		if foundJAR == "" && strings.Contains(low, "hosscrcpy") && strings.HasSuffix(low, ".jar") {
			foundJAR = path
		}
		return nil
	})
	if foundSO != "" {
		return castingSO{Path: foundSO, Source: foundSO}, true
	}
	if foundJAR != "" {
		if so, err := extractCastingFromJAR(foundJAR); err == nil {
			return so, true
		}
	}
	return castingSO{}, false
}

func isCastingSOName(name string) bool {
	low := strings.ToLower(name)
	if !strings.HasSuffix(low, ".so") && !strings.HasSuffix(low, ".z.so") {
		// libscreen_casting.z.so ends with .so; also accept .z.so explicitly.
	}
	if !strings.HasSuffix(low, ".so") {
		return false
	}
	return strings.Contains(low, "libscreen_casting") ||
		strings.Contains(low, "screen_casting") ||
		strings.HasPrefix(low, "server_unix_") ||
		low == "pinky_casting.z.so" ||
		low == "hoscpy_server.z.so"
}

// extractCastingFromJAR pulls the first matching casting .so from a HOScrcpy
// SDK jar into the user cache and returns that path.
func extractCastingFromJAR(jar string) (castingSO, error) {
	r, err := zip.OpenReader(jar)
	if err != nil {
		return castingSO{}, err
	}
	defer r.Close()
	var best *zip.File
	bestScore := -1
	for _, f := range r.File {
		base := filepath.Base(f.Name)
		if !isCastingSOName(base) {
			continue
		}
		score := 0
		low := strings.ToLower(base)
		if strings.Contains(low, "libscreen_casting") {
			score += 10
		}
		if strings.Contains(low, "6.5") || strings.Contains(low, "unix") {
			score += 2
		}
		if score > bestScore {
			bestScore = score
			best = f
		}
	}
	if best == nil {
		return castingSO{}, fmt.Errorf("no libscreen_casting*.z.so (or server_unix_*.z.so) inside %s", jar)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "pinky", "harmony-casting")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return castingSO{}, err
	}
	outPath := filepath.Join(dir, filepath.Base(best.Name))
	if st, err := os.Stat(outPath); err == nil && st.Size() == int64(best.UncompressedSize64) {
		return castingSO{Path: outPath, Source: "jar:" + jar}, nil
	}
	rc, err := best.Open()
	if err != nil {
		return castingSO{}, err
	}
	defer rc.Close()
	tmp := outPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return castingSO{}, err
	}
	_, copyErr := io.Copy(f, rc)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return castingSO{}, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return castingSO{}, closeErr
	}
	if err := os.Rename(tmp, outPath); err != nil {
		_ = os.Remove(tmp)
		return castingSO{}, err
	}
	return castingSO{Path: outPath, Source: "jar:" + jar}, nil
}
