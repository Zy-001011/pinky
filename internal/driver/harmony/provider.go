package harmony

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/DIYgod/pinky/internal/driver"
)

// Config tunes the HarmonyOS provider.
type Config struct {
	Client *Client
	// Logf, when set, receives diagnostic lines.
	Logf func(format string, args ...any)
	// PropsTimeout bounds one device property read during List.
	PropsTimeout time.Duration
}

func (c *Config) defaults() {
	if c.Client == nil {
		c.Client = &Client{}
	}
	if c.Logf == nil {
		c.Logf = func(string, ...any) {}
	}
	if c.PropsTimeout <= 0 {
		c.PropsTimeout = 3 * time.Second
	}
}

// Provider discovers and opens HarmonyOS / OpenHarmony phones through hdc.
type Provider struct {
	cfg Config

	mu       sync.Mutex
	noHDC    bool
	lastMiss string
}

// NewProvider returns a HarmonyOS provider.
func NewProvider(cfg Config) *Provider {
	cfg.defaults()
	return &Provider{cfg: cfg}
}

// Platform implements driver.Provider.
func (p *Provider) Platform() driver.Platform { return driver.Harmony }

// CheckHost implements driver.HostChecker.
func (p *Provider) CheckHost() driver.HostCheck {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.noHDC {
		detail := "Install HarmonyOS Device Connector (hdc) from DevEco Studio or the HarmonyOS SDK and put it on PATH."
		if p.lastMiss != "" {
			detail = p.lastMiss
		}
		return driver.HostCheck{Missing: "hdc", Detail: detail}
	}
	return driver.HostCheck{}
}

// List implements driver.Provider.
func (p *Provider) List(ctx context.Context) ([]driver.Info, error) {
	targets, err := p.cfg.Client.ListTargets(ctx)
	if errors.Is(err, ErrNoHDC) {
		p.mu.Lock()
		p.noHDC = true
		p.lastMiss = err.Error()
		p.mu.Unlock()
		return nil, nil
	}
	if err != nil {
		// A daemon hiccup should not take the whole gateway down.
		p.cfg.Logf("harmony: list targets: %v", err)
		return nil, nil
	}
	p.mu.Lock()
	p.noHDC = false
	p.lastMiss = ""
	p.mu.Unlock()

	infos := make([]driver.Info, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		infos[i] = infoFromTarget(t)
		if !connected(t) {
			infos[i].State = driver.StateOffline
			infos[i].Detail = "The phone is listed by hdc but not Connected."
			continue
		}
		wg.Add(1)
		go func(i int, t Target) {
			defer wg.Done()
			pctx, cancel := context.WithTimeout(ctx, p.cfg.PropsTimeout)
			defer cancel()
			if pr, err := readProps(pctx, p.cfg.Client, t.ID); err == nil {
				infos[i].Name = pr.Name
				infos[i].Model = pr.Model
				infos[i].OSVersion = pr.OSVersion
			} else {
				p.cfg.Logf("harmony: read properties of %s: %v", t.ID, err)
			}
		}(i, t)
	}
	wg.Wait()
	return infos, nil
}

func connected(t Target) bool {
	if t.State == "" {
		return true
	}
	s := strings.ToLower(t.State)
	return strings.Contains(s, "connect") && !strings.Contains(s, "disconnect")
}

func infoFromTarget(t Target) driver.Info {
	name := t.ID
	return driver.Info{
		ID:         t.ID,
		Platform:   driver.Harmony,
		Name:       name,
		Model:      name,
		Connection: t.Connection,
		Backend:    "hdc",
		State:      driver.StateOnline,
	}
}

type deviceProps struct {
	Name, Model, OSVersion string
}

func readProps(ctx context.Context, c *Client, id string) (deviceProps, error) {
	var pr deviceProps
	get := func(key string) string {
		v, err := c.ShellText(ctx, id, "param", "get", key)
		if err != nil {
			return ""
		}
		v = strings.TrimSpace(v)
		if v == "" || strings.EqualFold(v, "fail") || strings.HasPrefix(strings.ToLower(v), "error") {
			return ""
		}
		return v
	}
	pr.Name = firstNonEmpty(get("const.product.name"), get("const.product.model"), id)
	pr.Model = firstNonEmpty(get("const.product.model"), pr.Name)
	pr.OSVersion = firstNonEmpty(
		get("const.ohos.fullname"),
		get("const.product.software.version"),
		get("const.ohos.apiversion"),
	)
	if pr.Name == "" {
		return pr, fmt.Errorf("no product properties")
	}
	return pr, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Open implements driver.Provider.
func (p *Provider) Open(ctx context.Context, id string) (driver.Device, error) {
	targets, err := p.cfg.Client.ListTargets(ctx)
	if errors.Is(err, ErrNoHDC) {
		return nil, &driver.SetupError{
			Setup:  "hdc",
			Detail: "hdc is not installed on this computer. Install HarmonyOS Device Connector and put hdc on PATH.",
			Err:    ErrNoHDC,
		}
	}
	if err != nil {
		return nil, err
	}
	var found *Target
	for i := range targets {
		if targets[i].ID == id {
			found = &targets[i]
			break
		}
	}
	if found == nil {
		return nil, fmt.Errorf("harmony device %q: %w", id, driver.ErrNotFound)
	}
	if !connected(*found) {
		return nil, fmt.Errorf("harmony device %q: %w", id, driver.ErrOffline)
	}
	info := infoFromTarget(*found)
	if pr, err := readProps(ctx, p.cfg.Client, id); err == nil {
		info.Name, info.Model, info.OSVersion = pr.Name, pr.Model, pr.OSVersion
	}
	return newDevice(p.cfg, info), nil
}

var (
	_ driver.Provider    = (*Provider)(nil)
	_ driver.HostChecker = (*Provider)(nil)
)
