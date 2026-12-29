package harmony

import (
	"archive/zip"
	"context"
	"crypto/md5"
	"debug/elf"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// castingCandidate is one Huawei-signed screen-casting library that can be
// loaded with uitest --extension-name. The same bytes may exist on the host
// (SDK jar or cache) and already on the phone.
type castingCandidate struct {
	hostPath   string
	remoteName string
	source     string
	sum        string
	rank       int
	// badProtobuf is set when the library imports
	// UntypedMapBase::ClearTableImpl, which this HarmonyOS 7 phone's
	// libprotobuf does not export. Such a library fails dlopen, so it is
	// tried after libraries that do not import that symbol.
	badProtobuf bool
}

func (c castingCandidate) label() string {
	if c.remoteName != "" {
		return c.remoteName
	}
	return filepath.Base(c.hostPath)
}

func listHostCastingCandidates() []castingCandidate {
	var out []castingCandidate
	seenPath := map[string]bool{}
	addFile := func(path, source string) {
		path = filepath.Clean(path)
		if seenPath[path] {
			return
		}
		if !isCastingSOName(filepath.Base(path)) {
			return
		}
		st, err := os.Stat(path)
		if err != nil || st.IsDir() || st.Size() == 0 {
			return
		}
		seenPath[path] = true
		sum, err := fileMD5(path)
		if err != nil {
			return
		}
		out = append(out, castingCandidate{
			hostPath:    path,
			remoteName:  remoteNameForHost(filepath.Base(path), sum),
			source:      source,
			sum:         sum,
			rank:        castingNameRank(filepath.Base(path)),
			badProtobuf: elfImportsClearTableImpl(path),
		})
	}
	addJar := func(jar string) {
		for _, c := range extractAllCastingFromJAR(jar) {
			key := c.hostPath
			if seenPath[key] {
				continue
			}
			seenPath[key] = true
			out = append(out, c)
		}
	}

	if p := strings.TrimSpace(os.Getenv("PINKY_HARMONY_CASTING_SO")); p != "" {
		addFile(p, "PINKY_HARMONY_CASTING_SO")
	}
	if jar := strings.TrimSpace(os.Getenv("PINKY_HOSCRCPY_JAR")); jar != "" {
		addJar(jar)
	}
	if home := strings.TrimSpace(os.Getenv("PINKY_HOSCRCPY_HOME")); home != "" {
		sos, jars := scanCastingDir(home)
		for _, p := range sos {
			addFile(p, p)
		}
		for _, j := range jars {
			addJar(j)
		}
	}
	for _, dir := range castingSearchDirs() {
		sos, jars := scanCastingDir(dir)
		for _, p := range sos {
			addFile(p, p)
		}
		for _, j := range jars {
			addJar(j)
		}
	}
	return dedupCandidates(out)
}

func remoteNameForHost(base, sum string) string {
	low := strings.ToLower(base)
	if low == castingRemoteName {
		return base
	}
	// Keep the vendor filename so two builds of 6.6 do not overwrite each other.
	if strings.Contains(low, "libscrcpy_server") || strings.HasPrefix(low, "server_unix_") || strings.Contains(low, "screen_casting") {
		return base
	}
	if len(sum) >= 8 {
		return "pinky_casting_" + sum[:8] + ".z.so"
	}
	return castingRemoteName
}

func scanCastingDir(root string) (sos, jars []string) {
	if root == "" {
		return nil, nil
	}
	st, err := os.Stat(root)
	if err != nil {
		return nil, nil
	}
	if !st.IsDir() {
		low := strings.ToLower(root)
		if isCastingSOName(filepath.Base(root)) {
			return []string{root}, nil
		}
		if strings.HasSuffix(low, ".jar") {
			return nil, []string{root}
		}
		return nil, nil
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == "node_modules" || base == ".git" || base == "Caches" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		low := strings.ToLower(name)
		if isCastingSOName(name) {
			sos = append(sos, path)
		}
		if strings.Contains(low, "hosscrcpy") && strings.HasSuffix(low, ".jar") {
			jars = append(jars, path)
		}
		return nil
	})
	return sos, jars
}

func extractAllCastingFromJAR(jar string) []castingCandidate {
	r, err := zip.OpenReader(jar)
	if err != nil {
		return nil
	}
	defer r.Close()
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "pinky", "harmony-casting")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	var out []castingCandidate
	for _, f := range r.File {
		base := filepath.Base(f.Name)
		if !isCastingSOName(base) {
			continue
		}
		outPath := filepath.Join(dir, base)
		if st, err := os.Stat(outPath); err != nil || st.Size() != int64(f.UncompressedSize64) {
			if err := extractZipFile(f, outPath); err != nil {
				continue
			}
		}
		sum, err := fileMD5(outPath)
		if err != nil {
			continue
		}
		out = append(out, castingCandidate{
			hostPath:    outPath,
			remoteName:  base,
			source:      "jar:" + jar,
			sum:         sum,
			rank:        castingNameRank(base),
			badProtobuf: elfImportsClearTableImpl(outPath),
		})
	}
	return out
}

func extractZipFile(f *zip.File, outPath string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	tmp := outPath + ".tmp"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(w, rc)
	closeErr := w.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, outPath)
}

func fileMD5(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func elfImportsClearTableImpl(path string) bool {
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	syms, err := f.DynamicSymbols()
	if err != nil {
		return false
	}
	for _, s := range syms {
		if s.Section == elf.SHN_UNDEF && strings.Contains(s.Name, "ClearTableImpl") {
			return true
		}
	}
	return false
}

func dedupCandidates(in []castingCandidate) []castingCandidate {
	seen := map[string]int{}
	var out []castingCandidate
	for _, c := range in {
		key := c.sum
		if key == "" {
			key = "name:" + c.remoteName
		}
		if key == "name:" {
			continue
		}
		if i, ok := seen[key]; ok {
			// Prefer a remote name that carries the vendor version/date.
			if castingNameRank(c.remoteName) > castingNameRank(out[i].remoteName) {
				out[i].remoteName = c.remoteName
				out[i].rank = c.rank
			}
			if out[i].hostPath == "" && c.hostPath != "" {
				out[i].hostPath = c.hostPath
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].badProtobuf != out[j].badProtobuf {
			return !out[i].badProtobuf
		}
		return out[i].rank > out[j].rank
	})
	return out
}

// castingNameBadProtobuf reports libraries known to import
// UntypedMapBase::ClearTableImpl, which HarmonyOS 7 phones reject at
// dlopen. Used when the bytes are only on the phone and we cannot ELF-scan.
func castingNameBadProtobuf(name string) bool {
	low := strings.ToLower(filepath.Base(name))
	return strings.Contains(low, "20260629") || strings.Contains(low, "6.6-202606")
}

func (d *Device) listDeviceCastingCandidates(ctx context.Context) []castingCandidate {
	out, err := d.c.ShellText(ctx, d.info.ID, "ls", "/data/local/tmp")
	if err != nil {
		return nil
	}
	var cands []castingCandidate
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[len(fields)-1]
		name = strings.TrimPrefix(name, "/data/local/tmp/")
		if strings.Contains(name, "/") || !isCastingSOName(name) {
			continue
		}
		sumLine, _ := d.c.ShellText(ctx, d.info.ID, "md5sum", "/data/local/tmp/"+name)
		sum := ""
		if fields := strings.Fields(sumLine); len(fields) > 0 {
			sum = strings.ToLower(fields[0])
		}
		cands = append(cands, castingCandidate{
			remoteName:  name,
			source:      "device:/data/local/tmp/" + name,
			sum:         sum,
			rank:        castingNameRank(name),
			badProtobuf: castingNameBadProtobuf(name),
		})
	}
	return cands
}

func (d *Device) listCastingCandidates(ctx context.Context) []castingCandidate {
	all := listHostCastingCandidates()
	all = append(all, d.listDeviceCastingCandidates(ctx)...)
	return dedupCandidates(all)
}
