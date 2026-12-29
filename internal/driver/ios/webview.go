package ios

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/driver/cdpconsole"
	goios "github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/webinspector"
)

// WatchFrontendConsole implements driver.FrontendConsole: it attaches to
// an inspectable WKWebView or Safari page through the phone's Web
// Inspector service (the same path Safari's Develop menu uses). It does
// not invent console lines. Settings > Safari > Advanced > Web Inspector
// must be on, and on iOS 16.4 and later a production WKWebView must set
// isInspectable.
func (d *Device) WatchFrontendConsole(ctx context.Context, app driver.App, emit func(driver.LogLine)) (driver.FrontendStatus, error) {
	l := d.link()
	entry := l.base
	if l.entry.SupportsRsd() {
		entry = l.entry
	}
	return watchWebInspector(ctx, entry, app.ID, emit)
}

// WatchFrontendConsole implements driver.FrontendConsole for a
// WebDriver-backed iPhone. A Simulator has no Web Inspector service.
func (d *WDADevice) WatchFrontendConsole(ctx context.Context, app driver.App, emit func(driver.LogLine)) (driver.FrontendStatus, error) {
	if d.entry.DeviceID == 0 {
		return driver.FrontendStatus{Reason: driver.FrontendUnsupported}, nil
	}
	entry := d.entry
	if d.l != nil && d.l.entry.SupportsRsd() {
		entry = d.l.entry
	}
	return watchWebInspector(ctx, entry, app.ID, emit)
}

func watchWebInspector(ctx context.Context, entry goios.DeviceEntry, bundleID string, emit func(driver.LogLine)) (driver.FrontendStatus, error) {
	if bundleID == "" {
		return driver.FrontendStatus{Reason: driver.FrontendNoWebView}, nil
	}
	cli, err := webinspector.New(entry)
	if err != nil {
		return statusFromInspectorErr(err), nil
	}
	if err := cli.Connect(ctx); err != nil {
		cli.Close()
		return statusFromInspectorErr(err), nil
	}
	if err := cli.GetConnectedApplications(ctx); err != nil {
		cli.Close()
		return statusFromInspectorErr(err), nil
	}
	app, ok := cli.ApplicationByBundleID(bundleID)
	if !ok {
		var openErr error
		app, openErr = cli.OpenApp(ctx, bundleID)
		if openErr != nil || app.BundleID == "" {
			cli.Close()
			return driver.FrontendStatus{Reason: driver.FrontendNeedInspectable}, nil
		}
	}
	pages, err := cli.ListPages(ctx, 2*time.Second)
	if err != nil {
		cli.Close()
		return statusFromInspectorErr(err), nil
	}
	var mine []webinspector.ApplicationPage
	for _, p := range pages {
		if p.Application.BundleID != bundleID && p.Application.ID != app.ID {
			continue
		}
		if p.Page.Type == webinspector.WIRTypeAutomation {
			continue
		}
		mine = append(mine, p)
	}
	if len(mine) == 0 {
		cli.Close()
		return driver.FrontendStatus{Reason: driver.FrontendNeedInspectable}, nil
	}
	sessionID := inspectorSessionID()
	attached := 0
	for _, p := range mine {
		if err := cli.SetupInspectorSocket(sessionID, p.Application, p.Page, false); err != nil {
			continue
		}
		for i, method := range []string{"Runtime.enable", "Console.enable", "Log.enable"} {
			if _, err := cli.SendCommand(ctx, sessionID, p.Application, p.Page, i+1, method, map[string]any{}); err != nil {
				// Older WebKit pages talk Console only; keep going.
				continue
			}
		}
		attached++
	}
	if attached == 0 {
		cli.Close()
		return driver.FrontendStatus{Reason: driver.FrontendNeedInspectable}, nil
	}
	go func() {
		defer cli.Close()
		for {
			ev, err := cli.NextEvent(ctx)
			if err != nil {
				return
			}
			l, ok := cdpconsole.LineFromEvent(ev, time.Now())
			if !ok {
				continue
			}
			if emit != nil {
				emit(l)
			}
		}
	}()
	return driver.FrontendStatus{Available: true}, nil
}

func inspectorSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func statusFromInspectorErr(err error) driver.FrontendStatus {
	if err == nil {
		return driver.FrontendStatus{}
	}
	if errors.Is(err, webinspector.ErrWebInspectorDisabled) ||
		strings.Contains(strings.ToLower(err.Error()), "web inspector is not enabled") {
		return driver.FrontendStatus{Reason: driver.FrontendNeedWebInspector}
	}
	return driver.FrontendStatus{Reason: driver.FrontendNeedInspectable}
}
