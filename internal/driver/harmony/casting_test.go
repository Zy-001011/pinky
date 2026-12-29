package harmony

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func TestPacketsFromAnnexBConfigAndIDR(t *testing.T) {
	au := joinAnnexB([][]byte{
		{0x67, 0x42, 0x00, 0x1e},
		{0x68, 0xce, 0x38, 0x80},
		{0x65, 0x88, 0x84, 0x01},
	})
	pkts := packetsFromAnnexB(au)
	if len(pkts) != 2 {
		t.Fatalf("got %d packets: %+v", len(pkts), pkts)
	}
	if !pkts[0].Config || pkts[0].KeyFrame {
		t.Fatalf("first should be config only: %+v", pkts[0])
	}
	if !pkts[1].KeyFrame || pkts[1].Config {
		t.Fatalf("second should be key frame: %+v", pkts[1])
	}
	if !bytes.Contains(pkts[0].Data, []byte{0, 0, 0, 1, 0x67}) {
		t.Fatalf("config missing SPS start code: %x", pkts[0].Data)
	}
	if !bytes.Contains(pkts[1].Data, []byte{0, 0, 0, 1, 0x65}) {
		t.Fatalf("key missing IDR: %x", pkts[1].Data)
	}
}

func TestPacketsFromAnnexBPSlice(t *testing.T) {
	au := joinAnnexB([][]byte{{0x41, 0x9a, 0x00}})
	pkts := packetsFromAnnexB(au)
	if len(pkts) != 1 || pkts[0].Config || pkts[0].KeyFrame {
		t.Fatalf("P-slice packet: %+v", pkts)
	}
}

func TestPacketsFromAnnexBEmpty(t *testing.T) {
	if pkts := packetsFromAnnexB(nil); len(pkts) != 0 {
		t.Fatalf("%v", pkts)
	}
}

func TestAnnexBHasHelpers(t *testing.T) {
	au := joinAnnexB([][]byte{{0x67, 1}, {0x65, 2}})
	if !annexBHasConfig(au) || !annexBHasIDR(au) {
		t.Fatal("expected config and IDR")
	}
	if annexBHasConfig(joinAnnexB([][]byte{{0x41}})) || annexBHasIDR(joinAnnexB([][]byte{{0x41}})) {
		t.Fatal("P-slice should not look like config/IDR")
	}
}

func TestIsCastingSOName(t *testing.T) {
	for _, name := range []string{
		"libscreen_casting.z.so",
		"libscreen_casting_6.5.z.so",
		"server_unix_6.5.z.so",
		"libscrcpy_server_unix_6.6-20260629.z.so",
		"pinky_casting.z.so",
		"hoscpy_server.z.so",
	} {
		if !isCastingSOName(name) {
			t.Fatalf("expected %s to match", name)
		}
	}
	for _, name := range []string{"agent.so", "readme.txt", "libfoo.so", "libscrcpy_server_emulator.z.so", "server_static.z.so"} {
		if isCastingSOName(name) {
			t.Fatalf("did not expect %s", name)
		}
	}
}

func TestExtractCastingFromJAR(t *testing.T) {
	dir := t.TempDir()
	jar := filepath.Join(dir, "hosScrcpy-1.0.18-beta.jar")
	soName := "libscreen_casting.z.so"
	soBody := []byte("fake-huawei-signed-bytes-for-test")
	writeTestJAR(t, jar, map[string][]byte{
		"native/" + soName: soBody,
		"other.txt":        []byte("x"),
	})
	so, err := extractCastingFromJAR(jar)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(so.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, soBody) {
		t.Fatalf("extracted %q", got)
	}
	if !strings.Contains(so.Source, "jar:") {
		t.Fatalf("source %s", so.Source)
	}
}

func TestFindCastingExtensionEnvSO(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "libscreen_casting.z.so")
	if err := os.WriteFile(p, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PINKY_HARMONY_CASTING_SO", p)
	t.Setenv("PINKY_HOSCRCPY_JAR", "")
	so, err := findCastingExtension()
	if err != nil {
		t.Fatal(err)
	}
	if so.Path != p {
		t.Fatalf("path %s", so.Path)
	}
}

func TestFindCastingExtensionMissing(t *testing.T) {
	t.Setenv("PINKY_HARMONY_CASTING_SO", filepath.Join(t.TempDir(), "nope.so"))
	t.Setenv("PINKY_HOSCRCPY_JAR", "")
	_, err := findCastingExtension()
	if !errors.Is(err, ErrNoCastingExtension) {
		t.Fatalf("got %v", err)
	}
}

func TestStreamFailsWithoutExtension(t *testing.T) {
	t.Setenv("PINKY_HARMONY_CASTING_SO", filepath.Join(t.TempDir(), "missing.so"))
	t.Setenv("PINKY_HOSCRCPY_JAR", "")
	d := newDevice(Config{Client: &Client{Run: func(context.Context, ...string) ([]byte, []byte, error) {
		return []byte("No such file"), nil, nil
	}}}, testInfo())
	_, err := d.Stream(context.Background(), driver.StreamOptions{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, ErrNoCastingExtension) && !strings.Contains(err.Error(), "casting") {
		t.Fatalf("got %v", err)
	}
}

func TestCastingScale(t *testing.T) {
	d := newDevice(Config{}, testInfo())
	d.rememberSize(1260, 2720)
	if g := castingScale(driver.StreamOptions{}, d); g != 1 {
		t.Fatalf("default scale %d", g)
	}
	if g := castingScale(driver.StreamOptions{MaxSize: 1280}, d); g < 2 {
		t.Fatalf("expected scale>=2 for MaxSize 1280 on 2720, got %d", g)
	}
	if g := castingScale(driver.StreamOptions{MaxSize: 5000}, d); g != 1 {
		t.Fatalf("large MaxSize should keep 1, got %d", g)
	}
}

func writeTestJAR(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCastingNameRankPrefersNewerUnix(t *testing.T) {
	older := castingNameRank("server_unix_6.5.z.so")
	newer := castingNameRank("libscrcpy_server_unix_6.6-20260629.z.so")
	sameVerOlderDate := castingNameRank("libscrcpy_server_unix_6.6-20260418.z.so")
	if !(newer > sameVerOlderDate && sameVerOlderDate > older) {
		t.Fatalf("rank older=%d mid=%d newer=%d", older, sameVerOlderDate, newer)
	}
}

func TestDedupPrefersApril66OverJuneProtobufBreak(t *testing.T) {
	dir := "/workspace/hos-libs/all"
	apr := filepath.Join(dir, "libscrcpy_server_unix_6.6-20260418.z.so")
	jun := filepath.Join(dir, "libscrcpy_server_unix_6.6-20260629.z.so")
	v65 := filepath.Join(dir, "libscrcpy_server_unix_6.5-20260313.z.so")
	for _, p := range []string{apr, jun, v65} {
		if _, err := os.Stat(p); err != nil {
			t.Skip("sdk libs not on this machine")
		}
	}
	aprSum, err := fileMD5(apr)
	if err != nil {
		t.Fatal(err)
	}
	junSum, err := fileMD5(jun)
	if err != nil {
		t.Fatal(err)
	}
	v65Sum, err := fileMD5(v65)
	if err != nil {
		t.Fatal(err)
	}
	if !elfImportsClearTableImpl(jun) {
		t.Fatal("june 6.6 should import ClearTableImpl")
	}
	if elfImportsClearTableImpl(apr) {
		t.Fatal("april 6.6 should not import ClearTableImpl")
	}
	got := dedupCandidates([]castingCandidate{
		{hostPath: jun, remoteName: filepath.Base(jun), sum: junSum, rank: castingNameRank(filepath.Base(jun)), badProtobuf: true},
		{hostPath: v65, remoteName: filepath.Base(v65), sum: v65Sum, rank: castingNameRank(filepath.Base(v65))},
		{hostPath: apr, remoteName: filepath.Base(apr), sum: aprSum, rank: castingNameRank(filepath.Base(apr))},
	})
	if len(got) != 3 {
		t.Fatalf("len %d", len(got))
	}
	if got[0].remoteName != filepath.Base(apr) {
		t.Fatalf("first = %s, want april 6.6", got[0].remoteName)
	}
	if got[len(got)-1].remoteName != filepath.Base(jun) {
		t.Fatalf("last = %s, want june 6.6", got[len(got)-1].remoteName)
	}
}

func TestCastingDaemonLineIgnoresDumpLayout(t *testing.T) {
	if isCastingDaemonLine("shell  12  1  0 uitest dumpLayout") {
		t.Fatal("dumpLayout should not be treated as a casting daemon")
	}
	if !isCastingDaemonLine("shell  99  1  0 uitest start-daemon singleness --extension-name server_unix_6.5.z.so") {
		t.Fatal("casting daemon not recognized")
	}
}

func TestShouldReuseCasting(t *testing.T) {
	ext := "libscrcpy_server_unix_6.6-20260418.z.so"
	if !shouldReuseCasting(ext, ext, true) {
		t.Fatal("same ext + socket should reuse")
	}
	if shouldReuseCasting(ext, ext, false) {
		t.Fatal("no socket: must not reuse")
	}
	if shouldReuseCasting(ext, "server_unix_6.5.z.so", true) {
		t.Fatal("different ext: must not reuse (avoid keeping wrong lib)")
	}
	if shouldReuseCasting(ext, "", true) {
		t.Fatal("no running daemon")
	}
	// June protobuf-incompatible lib must not win reuse just because it is running
	// when we want April; preference stays in candidate list, reuse is exact name.
	june := "libscrcpy_server_unix_6.6-20260629.z.so"
	if shouldReuseCasting(ext, june, true) {
		t.Fatal("must not reuse june when wanting april")
	}
}

func TestExtensionNameFromPS(t *testing.T) {
	line := "shell  58244  1  0 uitest start-daemon singleness --extension-name libscrcpy_server_unix_6.6-20260418.z.so -scale 1 -frameRate 60"
	if got := extensionNameFromPS(line); got != "libscrcpy_server_unix_6.6-20260418.z.so" {
		t.Fatalf("got %q", got)
	}
	if extensionNameFromPS("uitest dumpLayout") != "" {
		t.Fatal("dumpLayout has no extension-name")
	}
}


func TestPreferCastingCandidates(t *testing.T) {
	apr := castingCandidate{remoteName: "libscrcpy_server_unix_6.6-20260418.z.so", rank: 1}
	jun := castingCandidate{remoteName: "libscrcpy_server_unix_6.6-20260629.z.so", rank: 2, badProtobuf: true}
	v65 := castingCandidate{remoteName: "server_unix_6.5.z.so", rank: 0}
	got := preferCastingCandidates([]castingCandidate{jun, v65, apr}, apr.remoteName)
	if len(got) != 3 || got[0].remoteName != apr.remoteName {
		t.Fatalf("prefer april first: %+v", got)
	}
	// Unknown preference leaves order alone.
	same := preferCastingCandidates([]castingCandidate{jun, apr}, "missing.so")
	if same[0].remoteName != jun.remoteName || same[1].remoteName != apr.remoteName {
		t.Fatalf("unknown prefer changed order: %+v", same)
	}
}

func TestCastingNameBadProtobuf(t *testing.T) {
	if !castingNameBadProtobuf("libscrcpy_server_unix_6.6-20260629.z.so") {
		t.Fatal("june 20260629 should be marked bad")
	}
	if castingNameBadProtobuf("libscrcpy_server_unix_6.6-20260418.z.so") {
		t.Fatal("april should not be marked bad by name")
	}
}

func TestPreferredCastExtIgnoresBadProtobuf(t *testing.T) {
	d := &Device{info: driver.Info{ID: "test-dev"}}
	d.lastCastExt = "libscrcpy_server_unix_6.6-20260629.z.so"
	if got := d.preferredCastExt(); got != "" {
		t.Fatalf("bad preferred %q should be ignored", got)
	}
	d.lastCastExt = "libscrcpy_server_unix_6.6-20260418.z.so"
	if got := d.preferredCastExt(); got != d.lastCastExt {
		t.Fatalf("good preferred = %q", got)
	}
}
