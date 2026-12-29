package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DIYgod/pinky/internal/demo"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/screen"
)

// extraDev adds the optional driver features of round three to a demo
// phone: waking, unlocking with a PIN, a Pinky folder and background
// displays.
type extraDev struct {
	*demo.Device

	mu             sync.Mutex
	pin            string
	entered        []string // PINs entered
	reached        int      // ReachLock calls
	runtime        []driver.LogLine
	runtimeStopped int
	appLogs        map[string][]driver.LogLine
	front          driver.App
	frontPID       int
	frontEmpty     bool       // ForegroundApp returns empty (tests observe fallback)
	observeApp     driver.App // Observe stamps this as Screen.App when set
	observes       int
	personLogs     map[string]int
	agentLogs      map[string]bool
	stopAgents     int
	frontConsole   map[string][]driver.LogLine
	frontReason    string
	screenOn       bool
	wakes          int
	files          map[string]memFile
	pushes         int
	bgs            []*bgDisplay
	refuse         map[string]bool // apps that will not run on a background display
	bgErr          error           // OpenBackground fails with it
	// foldable makes it a foldable phone (fold_test.go): fold is how far it
	// is open, folds what SetFold set.
	foldable bool
	fold     string
	folds    []string
	foldErr  error // SetFold fails with it, after folding
	bootLocked bool
	bootErr    error
	// bgOpening, when set, runs while OpenBackground opens a display, as
	// the person may touch the phone during the seconds that takes.
	bgOpening func()

	pkgs      map[string]driver.Package // phone_app: a file holding a key is that package
	installed map[string]string         // phone_app: scripted packages installed, id to version
	devBuilds map[string]bool           // DevBuild: development builds, by app id
	devErr    error                     // DevBuild fails with it
	devAsked  []string                  // DevBuild: the app ids asked about

	// bootLocked is set while the phone has not been unlocked since it
	// started (UnlockedSinceBoot); bootErr, when set, is UnlockedSinceBoot's
	// error instead.
	bootLocked bool
	bootErr    error

	conn atomic.Value // string: Info's Connection, when set
}

// Info implements driver.Device; it takes no lock, as callers may hold x.mu.
func (x *extraDev) Info() driver.Info {
	info := x.Device.Info()
	if c, _ := x.conn.Load().(string); c != "" {
		info.Connection = c
	}
	return info
}

type memFile struct {
	data  []byte
	mtime time.Time
}

func newExtraDev(id, name string) *extraDev {
	return &extraDev{Device: demo.NewDevice(id, name, driver.Android), screenOn: true, files: map[string]memFile{},
		refuse: map[string]bool{}}
}

func (x *extraDev) ScreenOn(context.Context) (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.screenOn, nil
}

func (x *extraDev) Wake(context.Context) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.screenOn {
		x.wakes++
		x.screenOn = true
	}
	return nil
}

func (x *extraDev) setScreen(on bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.screenOn = on
}

func (x *extraDev) Unlock(_ context.Context, pin string) error {
	x.mu.Lock()
	x.entered = append(x.entered, pin)
	ok := pin == x.pin
	if ok {
		x.bootLocked = false
	}
	x.mu.Unlock()
	if !ok {
		return fmt.Errorf("still locked: %w", driver.ErrLocked)
	}
	x.SetLocked(false)
	return nil
}

func (x *extraDev) ReachLock(context.Context) error {
	x.mu.Lock()
	x.reached++
	x.mu.Unlock()
	locked, err := x.Locked(context.Background())
	if err != nil || !locked {
		return err
	}
	return fmt.Errorf("the passcode screen is up: %w", driver.ErrPINNotEntered)
}

func (x *extraDev) RuntimeLogs(context.Context, driver.LogQuery) (driver.LogResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return driver.LogResult{Lines: append([]driver.LogLine(nil), x.runtime...)}, nil
}

func (x *extraDev) StopRuntimeLogs() {
	x.mu.Lock()
	x.runtimeStopped++
	x.runtime = nil
	x.mu.Unlock()
}

func (x *extraDev) AppLogs(_ context.Context, q driver.LogQuery) (driver.LogResult, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	var lines []driver.LogLine
	if x.appLogs != nil {
		lines = append([]driver.LogLine(nil), x.appLogs[q.App.ID]...)
	}
	var kept []driver.LogLine
	for _, l := range lines {
		if q.Keep(l) {
			kept = append(kept, l)
		}
	}
	return driver.LogResult{Lines: kept}, nil
}

func (x *extraDev) AppCrashes(context.Context, driver.LogQuery) ([]driver.CrashReport, error) {
	return nil, nil
}

func (x *extraDev) ForegroundApp(context.Context) (driver.App, int, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.frontEmpty {
		return driver.App{}, 0, nil
	}
	return x.front, x.frontPID, nil
}

func (x *extraDev) Observe(ctx context.Context, opt driver.ObserveOptions) (*screen.Screen, error) {
	s, err := x.Device.Observe(ctx, opt)
	x.mu.Lock()
	x.observes++
	app := x.observeApp
	x.mu.Unlock()
	if err != nil {
		return s, err
	}
	if app.ID != "" {
		s.App = screen.App{ID: app.ID, Name: app.Name}
	}
	return s, nil

func (x *extraDev) UnlockedSinceBoot(context.Context) (bool, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return !x.bootLocked, x.bootErr
}

func (x *extraDev) setBootErr(err error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.bootErr = err
}

func (x *extraDev) setBootLocked(on bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.bootLocked = on
}

}

func (x *extraDev) ListFiles(context.Context) ([]driver.FileInfo, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	var out []driver.FileInfo
	dirs := map[string]bool{}
	for p, f := range x.files {
		out = append(out, driver.FileInfo{Path: p, Size: int64(len(f.data)), ModTime: f.mtime})
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for d := range dirs {
		out = append(out, driver.FileInfo{Path: d, Dir: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (x *extraDev) Pull(_ context.Context, p string, w io.Writer) error {
	x.mu.Lock()
	f, ok := x.files[p]
	x.mu.Unlock()
	if !ok || strings.Contains(p, "..") {
		return fmt.Errorf("%s: %w", p, driver.ErrNotFound)
	}
	_, err := w.Write(f.data)
	return err
}

func (x *extraDev) Push(_ context.Context, p string, r io.Reader, size int64, mtime time.Time) error {
	if strings.Contains(p, "..") || strings.HasPrefix(p, "/") {
		return fmt.Errorf("%s: %w", p, driver.ErrNotFound)
	}
	var b bytes.Buffer
	if _, err := io.Copy(&b, r); err != nil {
		return err
	}
	if int64(b.Len()) != size {
		return fmt.Errorf("pushed %d bytes, want %d", b.Len(), size)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.files[p] = memFile{data: b.Bytes(), mtime: mtime}
	x.pushes++
	return nil
}

func (x *extraDev) OpenBackground(context.Context, driver.BackgroundOptions) (driver.Device, error) {
	x.mu.Lock()
	opening := x.bgOpening
	x.mu.Unlock()
	if opening != nil {
		opening()
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.bgErr != nil {
		return nil, x.bgErr
	}
	b := &bgDisplay{Device: demo.NewDevice(x.Info().ID+"-bg", "background", driver.Android), x: x}
	x.bgs = append(x.bgs, b)
	return b, nil
}

func (x *extraDev) backgrounds() []*bgDisplay {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]*bgDisplay(nil), x.bgs...)
}

// bgDisplay is a background display: a demo phone of its own that is never
// locked, closed with Close.
type bgDisplay struct {
	*demo.Device
	x *extraDev

	mu     sync.Mutex
	closed bool
	gone   error // Ended: it closed by itself
	// goneOnRead makes the next read find the display gone, as when it
	// closes during a call.
	goneOnRead error
	// moveErr makes MoveAppsToMain fail without moving anything; moves
	// counts its calls.
	moveErr error
	moves   int
}

// MoveAppsToMain implements driver.AppMover: the app open on the display,
// if any, moves to the phone's own screen, and the display is left with
// none.
func (b *bgDisplay) MoveAppsToMain(context.Context) (int, error) {
	b.mu.Lock()
	b.moves++
	err := b.moveErr
	b.mu.Unlock()
	if err != nil {
		return 0, err
	}
	app := b.Current()
	if app == "home" {
		return 0, nil // no app open
	}
	b.x.Show(app)
	b.Show("home")
	return 1, nil
}

func (b *bgDisplay) failMoves(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.moveErr = err
}

func (b *bgDisplay) moveCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.moves
}

// end closes the display by itself, as when its session ends.
func (b *bgDisplay) end(why error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.gone = why
}

// Ended implements driver.Ender.
func (b *bgDisplay) Ended() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gone
}

// Observe fails once the display is gone, as the Android driver's does.
func (b *bgDisplay) Observe(ctx context.Context, opt driver.ObserveOptions) (*screen.Screen, error) {
	b.mu.Lock()
	if b.goneOnRead != nil && b.gone == nil {
		b.gone, b.goneOnRead = b.goneOnRead, nil
	}
	gone := b.gone
	b.mu.Unlock()
	if gone != nil {
		return nil, fmt.Errorf("android: background display 98 is gone: %w", driver.ErrNotFound)
	}
	return b.Device.Observe(ctx, opt)
}

func (b *bgDisplay) Launch(ctx context.Context, app string) error {
	b.x.mu.Lock()
	refused := b.x.refuse[app]
	b.x.mu.Unlock()
	if refused {
		return fmt.Errorf("%s opened on the main display: %w", app, driver.ErrUnsupported)
	}
	return b.Device.Launch(ctx, app)
}

func (b *bgDisplay) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	return nil
}

func (b *bgDisplay) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// The demo's LockReporter would report the background display's own
// (never set) lock; a background display has none of its own.
var (
	_ driver.LockReporter = (*bgDisplay)(nil)
	_ driver.Ender        = (*bgDisplay)(nil)
	_ driver.AppMover     = (*bgDisplay)(nil)
)

type extraProvider struct {
	*demo.Provider
	x *extraDev
}

func (p extraProvider) Open(context.Context, string) (driver.Device, error) { return p.x, nil }

var (
	_ driver.Waker         = (*extraDev)(nil)
	_ driver.Unlocker      = (*extraDev)(nil)
	_ driver.ReachLocker   = (*extraDev)(nil)
	_ driver.RuntimeLogger = (*extraDev)(nil)
	_ driver.Files         = (*extraDev)(nil)
	_ driver.Backgrounder  = (*extraDev)(nil)
)

// newExtraGateway runs a gateway on one extraDev, with history in a
// temporary folder.

func (x *extraDev) HoldPersonLogs(appID string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.personLogs == nil {
		x.personLogs = map[string]int{}
	}
	x.personLogs[appID]++
}

func (x *extraDev) ReleasePersonLogs(appID string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.personLogs == nil {
		return
	}
	n := x.personLogs[appID] - 1
	if n <= 0 {
		delete(x.personLogs, appID)
		return
	}
	x.personLogs[appID] = n
}

func (x *extraDev) HasPersonLogs() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, n := range x.personLogs {
		if n > 0 {
			return true
		}
	}
	return false
}

func (x *extraDev) HoldAgentLogs(appID string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.agentLogs == nil {
		x.agentLogs = map[string]bool{}
	}
	x.agentLogs[appID] = true
}

func (x *extraDev) StopAppLogs() {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.stopAgents++
	x.agentLogs = nil
	if len(x.personLogs) == 0 {
		// A task-ended stop must not wipe the scripted lines the person's
		// capture still reads.
	}
}

func (x *extraDev) WatchFrontendConsole(_ context.Context, app driver.App, emit func(driver.LogLine)) (driver.FrontendStatus, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.frontReason != "" {
		return driver.FrontendStatus{Reason: x.frontReason}, nil
	}
	lines := x.frontConsole[app.ID]
	if len(lines) == 0 {
		return driver.FrontendStatus{Reason: driver.FrontendNeedDebugging}, nil
	}
	if emit != nil {
		for _, l := range lines {
			emit(l)
		}
	}
	return driver.FrontendStatus{Available: true}, nil
}

func newExtraGateway(t *testing.T, x *extraDev, opts ...func(*Options)) *Gateway {
	t.Helper()
	pol := testPolicy(t)
	plat := x.Device.Info().Platform
	if plat == "" {
		plat = driver.Android
	}
	o := Options{
		Providers: []driver.Provider{extraProvider{demo.NewProvider(plat, x.Device), x}}, Policy: pol,
		TrustNewAgents: true, DataDir: t.TempDir(), ApprovalTimeout: 3 * time.Second, MaxBlock: 2 * time.Second,
		SettleMax: 200 * time.Millisecond, PollInterval: 5 * time.Millisecond, DiscoverEvery: 20 * time.Millisecond,
		NoScreenshots: true,
	}
	for _, f := range opts {
		f(&o)
	}
	g, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}

// waitNeedKind waits for a Needs you card of a kind.
func waitNeedKind(t *testing.T, g *Gateway, kind NeedKind) NeedView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, n := range g.Needs() {
			if n.Kind == kind {
				return n
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no %s card: %+v", kind, g.Needs())
	return NeedView{}
}

// taskSteps returns the steps of a session's task, running or ended.
func taskSteps(g *Gateway, s *Session) []StepView {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range s.leases {
		return append([]StepView(nil), l.task.steps...)
	}
	for i := len(g.ended) - 1; i >= 0; i-- {
		if t := g.ended[i]; t.sessionID == s.id {
			return append([]StepView(nil), t.steps...)
		}
	}
	return nil
}

// newIPhoneGateway runs a gateway on a demo iPhone, which has neither a
// Pinky folder nor background displays.
func newIPhoneGateway(t *testing.T) *Gateway {
	t.Helper()
	dev := demo.NewDevice("iphone", "iPhone 17", driver.IOS)
	g, err := New(Options{Providers: []driver.Provider{demo.NewProvider(driver.IOS, dev)}, TrustNewAgents: true,
		DataDir: t.TempDir(), NoScreenshots: true, DiscoverEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}
