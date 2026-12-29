package harmony

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/driver/harmony/hosproto"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const (
	castingSocket     = "scrcpy_grpc_socket"
	castingExtTimeout = 8 * time.Second
	castingFirstFrame = 4 * time.Second
	// After the first candidate fails, later ones fail faster so a bad
	// June library ahead of a known-good April one does not waste ~12 s.
	castingExtTimeoutFast = 3 * time.Second
	castingFirstFrameFast = 2 * time.Second
	castingBitRate        = 8 << 20 // 8 Mbit/s, same unit HOScrcpy uses
	castingFPS            = 60
	castingIFrameMs       = 2000
	castingStreamBuf      = 256
)

// liveCasting is one active HOScrcpy-style H.264 session on a Device.
type liveCasting struct {
	d      *Device
	cancel context.CancelFunc
	conn   *grpc.ClientConn
	client hosproto.ScrcpyServiceClient
	local  string // tcp:PORT
	remote string // localabstract:scrcpy_grpc_socket
	ch     chan driver.Packet
	ext    string // remote extension basename

	mu     sync.Mutex
	closed bool
	err    error
	vw, vh int
	// lastConfig / lastKey hold the most recent configuration and IDR so a
	// late consumer (or RequestKeyFrame) can recover when the screen is still.
	lastConfig []byte
	lastKey    []byte
}

func (d *Device) startCasting(ctx context.Context, opt driver.StreamOptions) (*liveCasting, error) {
	scale := castingScale(opt, d)
	cands := d.listCastingCandidates(ctx)
	if len(cands) == 0 {
		return nil, ErrNoCastingExtension
	}
	prefer := d.preferredCastExt()
	cands = preferCastingCandidates(cands, prefer)
	if prefer != "" {
		d.cfg.Logf("harmony: prefer casting extension %s first", prefer)
	}
	var failures []string
	for i, c := range cands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		extTO, frameTO := castingExtTimeout, castingFirstFrame
		// Later candidates, and known-bad protobuf libraries, fail fast so a
		// June .so ahead of a known-good April one does not burn ~12 s.
		if i > 0 || c.badProtobuf {
			extTO, frameTO = castingExtTimeoutFast, castingFirstFrameFast
		}
		live, err := d.startCastingCandidateTimed(ctx, scale, c, extTO, frameTO)
		if err == nil {
			d.rememberCastExt(c)
			d.cfg.Logf("harmony: live casting via %s (%s)", c.label(), c.source)
			return live, nil
		}
		failures = append(failures, fmt.Sprintf("%s: %v", c.label(), err))
		d.cfg.Logf("harmony: casting candidate %d/%d %s failed: %v", i+1, len(cands), c.label(), err)
		d.killAllCasting(ctx)
	}
	return nil, fmt.Errorf("harmony: no casting extension produced video (%s)", strings.Join(failures, "; "))
}

// preferCastingCandidates puts the basename that last worked (or the caller's
// preference) first, without changing relative order of the rest.
func preferCastingCandidates(cands []castingCandidate, prefer string) []castingCandidate {
	prefer = strings.TrimSpace(prefer)
	if prefer == "" || len(cands) < 2 {
		return cands
	}
	out := make([]castingCandidate, 0, len(cands))
	var first *castingCandidate
	for i := range cands {
		c := cands[i]
		name := c.remoteName
		if name == "" {
			name = filepath.Base(c.hostPath)
		}
		if first == nil && name == prefer {
			cc := c
			first = &cc
			continue
		}
		out = append(out, c)
	}
	if first == nil {
		return cands
	}
	return append([]castingCandidate{*first}, out...)
}

func (d *Device) preferredCastExt() string {
	d.mu.Lock()
	ext := d.lastCastExt
	d.mu.Unlock()
	if ext == "" {
		ext = loadPreferredCastExt(d.info.ID)
	}
	// Never prefer a library known to speak an incompatible protobuf.
	if castingNameBadProtobuf(ext) {
		return ""
	}
	return ext
}

func (d *Device) rememberCastExt(c castingCandidate) {
	name := c.remoteName
	if name == "" {
		name = filepath.Base(c.hostPath)
	}
	if name == "" {
		return
	}
	d.mu.Lock()
	d.lastCastExt = name
	d.mu.Unlock()
	savePreferredCastExt(d.info.ID, name)
}

func preferredCastExtPath(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	cache, err := os.UserCacheDir()
	if err != nil || cache == "" {
		return ""
	}
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, deviceID)
	return filepath.Join(cache, "pinky", "harmony-casting", "last-"+safe+".txt")
}

func loadPreferredCastExt(deviceID string) string {
	path := preferredCastExtPath(deviceID)
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func savePreferredCastExt(deviceID, ext string) {
	path := preferredCastExtPath(deviceID)
	if path == "" || ext == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(ext+"\n"), 0o644)
}

// shouldReuseCasting reports whether an already-running casting daemon for
// wantExt can be reattached instead of killed. Pure helper for tests.
func shouldReuseCasting(wantExt, runningExt string, socketPresent bool) bool {
	return socketPresent && wantExt != "" && runningExt == wantExt
}

// runningCastingExt returns the extension basename of a live casting daemon,
// if one is present in ps.
func (d *Device) runningCastingExt(ctx context.Context) string {
	out, err := d.c.ShellText(ctx, d.info.ID, "ps", "-ef")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if !isCastingDaemonLine(line) {
			continue
		}
		if name := extensionNameFromPS(line); name != "" {
			return name
		}
	}
	return ""
}

func extensionNameFromPS(line string) string {
	const marker = "--extension-name"
	i := strings.Index(line, marker)
	if i < 0 {
		return ""
	}
	rest := strings.TrimSpace(line[i+len(marker):])
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func (d *Device) castingSocketPresent(ctx context.Context) bool {
	out, err := d.c.ShellText(ctx, d.info.ID, "cat", "/proc/net/unix")
	if err != nil {
		return false
	}
	return unixSocketPresent(out, castingSocket)
}

func (d *Device) startCastingCandidate(ctx context.Context, scale int, c castingCandidate) (*liveCasting, error) {
	return d.startCastingCandidateTimed(ctx, scale, c, castingExtTimeout, castingFirstFrame)
}

func (d *Device) startCastingCandidateTimed(ctx context.Context, scale int, c castingCandidate, extTO, frameTO time.Duration) (*liveCasting, error) {
	if extTO <= 0 {
		extTO = castingExtTimeout
	}
	if frameTO <= 0 {
		frameTO = castingFirstFrame
	}
	extName := c.remoteName
	if extName == "" {
		extName = filepath.Base(c.hostPath)
	}
	remotePath := "/data/local/tmp/" + extName

	running := d.runningCastingExt(ctx)
	socketOK := d.castingSocketPresent(ctx)
	if shouldReuseCasting(extName, running, socketOK) {
		d.cfg.Logf("harmony: reusing casting daemon %s", extName)
		live, err := d.attachCasting(ctx, scale, extName, frameTO)
		if err == nil {
			return live, nil
		}
		d.cfg.Logf("harmony: reattach of %s failed (%v); restarting that candidate once", extName, err)
		// Fall through: kill and start this same candidate once.
	}

	// Different (or no) daemon, or reattach failed: drop casting processes so
	// @scrcpy_grpc_socket is free, then start this candidate.
	d.killAllCasting(ctx)
	d.waitCastingSocketGone(ctx)

	if c.hostPath != "" {
		if err := d.pushCastingSO(ctx, c.hostPath, remotePath); err != nil {
			return nil, err
		}
	}
	_ = d.c.StartBackground(ctx, d.info.ID, "power-shell wakeup")

	cmd := fmt.Sprintf(
		"/system/bin/uitest start-daemon singleness --extension-name %s -scale %d -frameRate %d -bitRate %d -p 5000 -iFrameInterval %d",
		extName, scale, castingFPS, castingBitRate, castingIFrameMs,
	)
	if err := d.c.StartBackground(ctx, d.info.ID, cmd); err != nil {
		return nil, fmt.Errorf("start casting extension: %w", err)
	}
	if err := d.waitCastingSocketTimed(ctx, castingSocket, extName, extTO); err != nil {
		return nil, err
	}
	if !d.castingMapped(ctx, extName) {
		return nil, fmt.Errorf("%s is not loaded in the casting process (socket belongs to another extension)", extName)
	}
	return d.attachCasting(ctx, scale, extName, frameTO)
}

// attachCasting fports the existing @scrcpy_grpc_socket, dials gRPC OnStart,
// and waits for the first H.264 frame. It does not start or kill the daemon.
func (d *Device) attachCasting(ctx context.Context, scale int, extName string, firstFrame time.Duration) (*liveCasting, error) {
	if firstFrame <= 0 {
		firstFrame = castingFirstFrame
	}
	port, err := freeLocalPort()
	if err != nil {
		return nil, err
	}
	local := fmt.Sprintf("tcp:%d", port)
	remote := "localabstract:" + castingSocket
	if err := d.c.Fport(ctx, d.info.ID, local, remote); err != nil {
		_ = d.c.RemoveFport(context.Background(), d.info.ID, local, remote)
		return nil, fmt.Errorf("fport: %w", err)
	}

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	dialCtx, dialCancel := context.WithTimeout(ctx, 8*time.Second)
	conn, err := grpc.DialContext(dialCtx, addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithBlock(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(100<<20)),
	)
	dialCancel()
	if err != nil {
		_ = d.c.RemoveFport(context.Background(), d.info.ID, local, remote)
		return nil, fmt.Errorf("grpc dial: %w", err)
	}
	client := hosproto.NewScrcpyServiceClient(conn)
	streamCtx, streamCancel := context.WithCancel(context.Background())
	rpc, err := client.OnStart(streamCtx, &hosproto.Empty{})
	if err != nil {
		streamCancel()
		_ = conn.Close()
		_ = d.c.RemoveFport(context.Background(), d.info.ID, local, remote)
		return nil, fmt.Errorf("grpc onStart: %w", err)
	}

	sw, sh, _ := d.screenSize(ctx)
	vw, vh := sw/scale, sh/scale
	if vw < 1 {
		vw = sw
	}
	if vh < 1 {
		vh = sh
	}

	live := &liveCasting{
		d:      d,
		cancel: streamCancel,
		conn:   conn,
		client: client,
		local:  local,
		remote: remote,
		ch:     make(chan driver.Packet, castingStreamBuf),
		ext:    extName,
		vw:     vw,
		vh:     vh,
	}
	first := make(chan struct{})
	var once sync.Once
	closeFirst := func() { once.Do(func() { close(first) }) }

	go func() {
		_, _ = client.OnRequestIDRFrame(context.Background(), &hosproto.Empty{})
		defer closeFirst()
		defer live.end(errors.New("harmony: casting stream ended"))
		for {
			msg, err := rpc.Recv()
			if err != nil {
				if streamCtx.Err() != nil {
					live.end(nil)
					return
				}
				live.end(err)
				return
			}
			pv := msg.GetPayload()["data"]
			if pv == nil {
				continue
			}
			b := pv.GetValBytes()
			if len(b) == 0 {
				continue
			}
			closeFirst()
			for _, pkt := range packetsFromAnnexB(b) {
				live.push(pkt)
			}
		}
	}()

	select {
	case <-first:
	case <-time.After(firstFrame):
		live.Close()
		return nil, fmt.Errorf("no H.264 frame within %s", firstFrame)
	case <-ctx.Done():
		live.Close()
		return nil, ctx.Err()
	}

	// Static screens send nothing after the first IDR; ask for another soon
	// so a decoder that missed the first config can recover.
	go func() {
		select {
		case <-time.After(400 * time.Millisecond):
			_, _ = client.OnRequestIDRFrame(context.Background(), &hosproto.Empty{})
		case <-streamCtx.Done():
		}
	}()

	d.mu.Lock()
	d.cast = live
	d.mu.Unlock()
	return live, nil
}

func castingScale(opt driver.StreamOptions, d *Device) int {
	scale := 1
	if opt.MaxSize <= 0 {
		return scale
	}
	w, h, err := d.screenSize(context.Background())
	if err != nil || w < 1 || h < 1 {
		return scale
	}
	long := w
	if h > long {
		long = h
	}
	for scale < 5 && (long+scale-1)/scale > opt.MaxSize {
		scale++
	}
	return scale
}

func (d *Device) pushCastingSO(ctx context.Context, local, remote string) error {
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	sum := md5.Sum(data)
	want := hex.EncodeToString(sum[:])
	have, _ := d.c.ShellText(ctx, d.info.ID, "md5sum", remote)
	if fields := strings.Fields(have); len(fields) > 0 && fields[0] == want {
		_, _ = d.c.Shell(ctx, d.info.ID, "chmod", "755", remote)
		return nil
	}
	d.killAllCasting(ctx)
	_, _ = d.c.Shell(ctx, d.info.ID, "rm", "-f", remote)
	if err := d.c.FileSend(ctx, d.info.ID, local, remote); err != nil {
		return fmt.Errorf("harmony: push casting .so: %w", err)
	}
	_, _ = d.c.Shell(ctx, d.info.ID, "chmod", "755", remote)
	return nil
}

func (d *Device) findOnDeviceCasting(ctx context.Context) (bool, string, error) {
	out, err := d.c.ShellText(ctx, d.info.ID, "ls", "/data/local/tmp")
	if err != nil {
		return false, "", err
	}
	best := ""
	bestRank := -1
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[len(fields)-1]
		name = strings.TrimPrefix(name, "/data/local/tmp/")
		if strings.Contains(name, "/") {
			continue
		}
		if !isCastingSOName(name) {
			continue
		}
		rank := castingNameRank(name)
		// Prefer a versioned vendor library over the unversioned copy we push.
		if name == castingRemoteName {
			rank--
		}
		if best == "" || rank > bestRank {
			best = name
			bestRank = rank
		}
	}
	if best == "" {
		return false, "", nil
	}
	return true, best, nil
}

func (d *Device) killCasting(ctx context.Context, extName string) {
	d.killCastingMatch(ctx, func(line string) bool {
		return extName != "" && strings.Contains(line, extName)
	})
}

// killAllCasting stops every HOScrcpy-style uitest casting daemon, regardless
// of which extension name it was started with. dumpLayout uitest processes are
// left alone because they are not "start-daemon".
func (d *Device) killAllCasting(ctx context.Context) {
	d.killCastingMatch(ctx, isCastingDaemonLine)
}

func isCastingDaemonLine(line string) bool {
	low := strings.ToLower(line)
	if strings.Contains(low, "grep") {
		return false
	}
	if !strings.Contains(low, "start-daemon") {
		return false
	}
	return strings.Contains(low, "extension-name") ||
		strings.Contains(low, "singleness") ||
		strings.Contains(low, ".z.so") ||
		strings.Contains(low, "scrcpy") ||
		strings.Contains(low, "casting")
}

func (d *Device) killCastingMatch(ctx context.Context, match func(string) bool) {
	out, err := d.c.ShellText(ctx, d.info.ID, "ps", "-ef")
	if err != nil {
		return
	}
	var pids []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "grep") {
			continue
		}
		if !match(line) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pids = append(pids, fields[1])
	}
	if len(pids) == 0 {
		return
	}
	args := append([]string{"kill", "-9"}, pids...)
	_, _ = d.c.Shell(ctx, d.info.ID, args...)
}

func unixSocketPresent(procNetUnix, name string) bool {
	return strings.Contains(procNetUnix, "@"+name)
}

func (d *Device) waitCastingSocketGone(ctx context.Context) {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		out, err := d.c.ShellText(ctx, d.info.ID, "cat", "/proc/net/unix")
		if err == nil && !unixSocketPresent(out, castingSocket) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// castingMapped reports whether a casting daemon has extName mapped.
// If /proc/<pid>/maps cannot be read, it returns true so a permissions
// failure does not skip a library that may still produce frames.
func (d *Device) castingMapped(ctx context.Context, extName string) bool {
	ps, err := d.c.ShellText(ctx, d.info.ID, "ps", "-ef")
	if err != nil {
		return true
	}
	var pids []string
	for _, line := range strings.Split(ps, "\n") {
		if !isCastingDaemonLine(line) && !strings.Contains(line, extName) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pids = append(pids, fields[1])
	}
	if len(pids) == 0 {
		return true
	}
	readAny := false
	for _, pid := range pids {
		maps, err := d.c.ShellText(ctx, d.info.ID, "cat", "/proc/"+pid+"/maps")
		if err != nil || strings.TrimSpace(maps) == "" || strings.Contains(strings.ToLower(maps), "permission denied") {
			continue
		}
		readAny = true
		if strings.Contains(maps, extName) {
			return true
		}
	}
	if !readAny {
		return true
	}
	return false
}

func (d *Device) waitCastingSocket(ctx context.Context, name, extName string) error {
	return d.waitCastingSocketTimed(ctx, name, extName, castingExtTimeout)
}

func (d *Device) waitCastingSocketTimed(ctx context.Context, name, extName string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = castingExtTimeout
	}
	deadline := time.Now().Add(timeout)
	sawProc := false
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return err
		}
		out, err := d.c.ShellText(ctx, d.info.ID, "cat", "/proc/net/unix")
		if err == nil && (strings.Contains(out, "@"+name) || strings.Contains(out, name)) {
			return nil
		}
		ps, _ := d.c.ShellText(ctx, d.info.ID, "ps", "-ef")
		if strings.Contains(ps, extName) || strings.Contains(ps, castingRemoteName) || strings.Contains(ps, "libscreen_casting") || strings.Contains(ps, "libscrcpy_server") || strings.Contains(ps, "server_unix_") || strings.Contains(ps, "hoscpy_server") {
			sawProc = true
		} else if sawProc {
			// Process appeared then vanished: loader rejected the .so.
			line, _ := d.c.ShellText(ctx, d.info.ID, "sh", "-c", "hilog -x -T UiTestKit_Addon 2>/dev/null | grep -a 'Dlopen /data/local/tmp' | tail -1")
			if strings.TrimSpace(line) != "" {
				return fmt.Errorf("harmony: casting extension failed to load: %s", strings.TrimSpace(line))
			}
			return fmt.Errorf("harmony: casting extension exited before binding %s", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("harmony: casting socket %s did not appear (need a Huawei-signed .so that matches this phone's OS)", name)
}

func freeLocalPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (l *liveCasting) push(p driver.Packet) {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return
	}
	if p.Config {
		l.lastConfig = append(l.lastConfig[:0], p.Data...)
	}
	if p.KeyFrame {
		l.lastKey = append(l.lastKey[:0], p.Data...)
	}
	l.mu.Unlock()
	select {
	case l.ch <- p:
	default:
		// Drop when the consumer is slow; the next IDR resyncs.
	}
}

func (l *liveCasting) end(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	l.err = err
	close(l.ch)
}

// Codec implements driver.Stream.
func (l *liveCasting) Codec() driver.Codec { return driver.H264 }

// Size implements driver.Stream.
func (l *liveCasting) Size() (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.vw, l.vh
}

// Packets implements driver.Stream.
func (l *liveCasting) Packets() <-chan driver.Packet { return l.ch }

// Err implements driver.Stream.
func (l *liveCasting) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// RequestKeyFrame asks the encoder for an IDR, and re-sends the cached
// configuration so a late viewer can start on a still screen.
func (l *liveCasting) RequestKeyFrame() {
	l.mu.Lock()
	cfg := append([]byte(nil), l.lastConfig...)
	key := append([]byte(nil), l.lastKey...)
	client := l.client
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return
	}
	if len(cfg) > 0 {
		l.push(driver.Packet{Data: cfg, Config: true})
	}
	if len(key) > 0 {
		l.push(driver.Packet{Data: key, KeyFrame: true})
	}
	if client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = client.OnRequestIDRFrame(ctx, &hosproto.Empty{})
		}()
	}
}

// Close implements driver.Stream. It drops the host gRPC session and fport
// but leaves the device casting daemon running so the next Stream open can
// reattach. Daemons are killed only when switching to a different candidate
// after this one failed to produce frames (startCasting / startCastingCandidate).
func (l *liveCasting) Close() error {
	l.mu.Lock()
	d := l.d
	l.mu.Unlock()
	if d != nil {
		d.mu.Lock()
		if d.cast == l {
			d.cast = nil
		}
		d.mu.Unlock()
	}
	if l.cancel != nil {
		l.cancel()
	}
	// Do not call OnEnd here. OnEnd stops the device encoder, and the next
	// onStart on the same daemon then often sends no H.264. The host grpc
	// stream is canceled above; the daemon stays for reattach.
	if l.conn != nil {
		_ = l.conn.Close()
	}
	if d != nil {
		_ = d.c.RemoveFport(context.Background(), d.info.ID, l.local, l.remote)
	}
	l.end(nil)
	return nil
}
