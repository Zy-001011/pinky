package harmony

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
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
	castingSocket      = "scrcpy_grpc_socket"
	castingExtTimeout  = 8 * time.Second
	castingFirstFrame  = 4 * time.Second
	castingBitRate     = 8 << 20 // 8 Mbit/s, same unit HOScrcpy uses
	castingFPS         = 60
	castingIFrameMs    = 2000
	castingStreamBuf   = 256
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
	so, hostErr := findCastingExtension()
	remotePath := "/data/local/tmp/" + castingRemoteName

	// Prefer a host-side extension. If none, reuse one already on the phone
	// (for example left by HOScrcpy as libscreen_casting.z.so).
	extName := castingRemoteName
	if hostErr == nil {
		if err := d.pushCastingSO(ctx, so.Path, remotePath); err != nil {
			return nil, err
		}
		d.cfg.Logf("harmony: casting extension from %s", so.Source)
	} else {
		onDevice, name, err := d.findOnDeviceCasting(ctx)
		if err != nil || !onDevice {
			return nil, fmt.Errorf("%w", hostErr)
		}
		extName = name
		d.cfg.Logf("harmony: using on-device casting extension %s", name)
	}

	d.killCasting(ctx, extName)
	_ = d.c.StartBackground(ctx, d.info.ID, "power-shell wakeup")

	cmd := fmt.Sprintf(
		"/system/bin/uitest start-daemon singleness --extension-name %s -scale %d -frameRate %d -bitRate %d -p 5000 -iFrameInterval %d",
		extName, scale, castingFPS, castingBitRate, castingIFrameMs,
	)
	if err := d.c.StartBackground(ctx, d.info.ID, cmd); err != nil {
		return nil, fmt.Errorf("harmony: start casting extension: %w", err)
	}
	if err := d.waitCastingSocket(ctx, castingSocket); err != nil {
		d.killCasting(ctx, extName)
		return nil, err
	}

	port, err := freeLocalPort()
	if err != nil {
		d.killCasting(ctx, extName)
		return nil, err
	}
	local := fmt.Sprintf("tcp:%d", port)
	remote := "localabstract:" + castingSocket
	if err := d.c.Fport(ctx, d.info.ID, local, remote); err != nil {
		d.killCasting(ctx, extName)
		return nil, fmt.Errorf("harmony: fport: %w", err)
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
		d.killCasting(ctx, extName)
		return nil, fmt.Errorf("harmony: grpc dial: %w", err)
	}
	client := hosproto.NewScrcpyServiceClient(conn)
	streamCtx, streamCancel := context.WithCancel(context.Background())
	rpc, err := client.OnStart(streamCtx, &hosproto.Empty{})
	if err != nil {
		streamCancel()
		_ = conn.Close()
		_ = d.c.RemoveFport(context.Background(), d.info.ID, local, remote)
		d.killCasting(ctx, extName)
		return nil, fmt.Errorf("harmony: grpc onStart: %w", err)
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
	case <-time.After(castingFirstFrame):
		live.Close()
		return nil, fmt.Errorf("harmony: no H.264 frame within %s (extension loaded but encoder silent; unlock the phone or check the casting .so matches this OS)", castingFirstFrame)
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
	d.killCasting(ctx, castingRemoteName)
	_, _ = d.c.Shell(ctx, d.info.ID, "rm", "-f", remote)
	if err := d.c.FileSend(ctx, d.info.ID, local, remote); err != nil {
		return fmt.Errorf("harmony: push casting .so: %w", err)
	}
	_, _ = d.c.Shell(ctx, d.info.ID, "chmod", "755", remote)
	return nil
}

func (d *Device) findOnDeviceCasting(ctx context.Context) (bool, string, error) {
	for _, name := range []string{castingRemoteName, "libscreen_casting.z.so", "hoscpy_server.z.so"} {
		out, err := d.c.ShellText(ctx, d.info.ID, "ls", "/data/local/tmp/"+name)
		if err == nil && strings.Contains(out, name) && !strings.Contains(strings.ToLower(out), "no such") {
			return true, name, nil
		}
	}
	return false, "", nil
}

func (d *Device) killCasting(ctx context.Context, extName string) {
	out, err := d.c.ShellText(ctx, d.info.ID, "ps", "-ef")
	if err != nil {
		return
	}
	var pids []string
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, extName) {
			continue
		}
		if strings.Contains(line, "grep") {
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

func (d *Device) waitCastingSocket(ctx context.Context, name string) error {
	deadline := time.Now().Add(castingExtTimeout)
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
		if strings.Contains(ps, castingRemoteName) || strings.Contains(ps, "libscreen_casting") || strings.Contains(ps, "hoscpy_server") {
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

// Close implements driver.Stream.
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
	if l.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = l.client.OnEnd(ctx, &hosproto.Empty{})
		cancel()
	}
	if l.conn != nil {
		_ = l.conn.Close()
	}
	if d != nil {
		_ = d.c.RemoveFport(context.Background(), d.info.ID, l.local, l.remote)
		d.killCasting(context.Background(), l.ext)
	}
	l.end(nil)
	return nil
}
