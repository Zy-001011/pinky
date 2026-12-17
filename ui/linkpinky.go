package ui

import (
	"context"
	"strings"
	"time"

	mg "github.com/egoist/mygo/ui"

	"github.com/DIYgod/pinky/cmd/pinky/locales"
	"github.com/DIYgod/pinky/internal/driver"
	"github.com/DIYgod/pinky/internal/gateway"
	"github.com/DIYgod/pinky/internal/remotepinky"
	"github.com/DIYgod/pinky/internal/secret"
)

// linkState is Settings › Agents › Pinky on another computer, and the
// phones that computer holds while the switch is on.
type linkState struct {
	url        string
	token      string
	editingURL bool
	showToken  bool
	err        string

	phones []remotepinky.Phone
	at     time.Time
	busy   bool
	ok     bool
}

// listRemotePhones lists phones on another Pinky; tests point it at a fake.
var listRemotePhones = remotepinky.List

// linkEvery is how often the window refreshes the other computer's phones.
const linkEvery = 5 * time.Second

// pollRemotePinky lists the phones of the other Pinky while the switch is
// on, off the main thread, and merges them into the sidebar.
func (a *app) pollRemotePinky(c *mg.Context) {
	s := &a.settings
	l := &a.link
	if !s.RemotePinky {
		if len(l.phones) > 0 || l.ok || l.err != "" {
			l.phones, l.ok, l.err, l.at = nil, false, "", time.Time{}
			a.dropRemotePhones()
		}
		return
	}
	if l.busy {
		c.After(linkEvery)
		return
	}
	if time.Since(l.at) < linkEvery && !l.at.IsZero() {
		c.After(linkEvery - time.Since(l.at))
		return
	}
	url := strings.TrimSpace(s.RemotePinkyURL)
	if url == "" || remotepinky.CheckURL(url) != "" {
		return
	}
	store := a.secrets()
	if !secret.Supported(store) {
		return
	}
	l.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		token, err := secret.Get(ctx, store, secret.RemotePinkyTokenAccount)
		var phones []remotepinky.Phone
		if err == nil {
			phones, err = listRemotePhones(ctx, url, token, nil)
		}
		a.post(func() {
			l.busy = false
			l.at = time.Now()
			if err != nil {
				l.ok = false
				l.err = locales.LinkPinkyFailed(err.Error())
				return
			}
			l.phones, l.ok, l.err = phones, true, ""
			a.mergeRemotePhones()
		})
	}()
	c.After(linkEvery)
}

// mergeRemotePhones puts the other computer's phones after this computer's
// in the list, replacing any earlier remote rows.
func (a *app) mergeRemotePhones() {
	var local []gateway.DeviceView
	for _, d := range a.devices {
		if !remotepinky.IsRemote(d.Info.ID) {
			local = append(local, d)
		}
	}
	out := local
	for _, p := range a.link.phones {
		out = append(out, p.View())
	}
	a.devices = out
	if a.sel != "" && a.sel != allPhones && a.device(a.sel) == nil && len(a.devices) > 0 {
		a.sel = a.devices[0].Info.ID
	}
}

func (a *app) dropRemotePhones() {
	var local []gateway.DeviceView
	for _, d := range a.devices {
		if !remotepinky.IsRemote(d.Info.ID) {
			local = append(local, d)
		}
	}
	a.devices = local
	if remotepinky.IsRemote(a.sel) {
		a.sel = ""
		if len(a.devices) > 0 {
			a.sel = a.devices[0].Info.ID
		}
	}
}

// withRemotePhones appends the other computer's phones to a list the
// gateway just sent, as refresh does.
func (a *app) withRemotePhones(local []gateway.DeviceView) []gateway.DeviceView {
	if len(a.link.phones) == 0 {
		return local
	}
	out := append([]gateway.DeviceView(nil), local...)
	for _, p := range a.link.phones {
		out = append(out, p.View())
	}
	return out
}

// linkPinky is Settings › Agents › Pinky on another computer.
func (a *app) linkPinky(c *mg.Context) {
	p := pal(c)
	st := &a.settings
	l := &a.link
	mg.Column(c).Gap(10).Label(locales.LinkPinkyTitle()).Children(func() {
		settingsHeading(c, locales.LinkPinkyTitle(), locales.LinkPinkyIntro())
		group(c).Children(func() {
			a.toggleRow(c, "link-pinky", locales.LinkPinkyToggle(), "", !st.RemotePinky, &st.RemotePinky)
			if !st.RemotePinky {
				return
			}
			settingRow(c, locales.LinkPinkyURL(), locales.LinkPinkyURLDesc(), false, func() {
				if !l.editingURL {
					shown := st.RemotePinkyURL
					if shown == "" {
						shown = locales.LinkPinkyURLPlaceholder()
					}
					mg.Row(c).Gap(10).AlignItems(mg.Center).Children(func() {
						mg.Text(c, shown).Font("monospace").FontSize(13).Selectable().MaxWidth(280).SingleLine()
						if button(c, locales.SettingsChange(), btnOpt{small: true}).Label(locales.LinkPinkyChangeURL()).Clicked() {
							l.editingURL, l.url, l.err = true, st.RemotePinkyURL, ""
						}
					})
					return
				}
				mg.Row(c).Gap(8).AlignItems(mg.Center).Children(func() {
					in := mg.TextInput(c.Key("link-url"), &l.url).Label(locales.LinkPinkyURL()).Placeholder(locales.LinkPinkyURLPlaceholder()).Width(260).AutoFocus()
					save := button(c, locales.SettingsSave(), btnOpt{small: true, kind: btnPrimary})
					if save.Clicked() || in.Submitted() {
						u := strings.TrimSpace(l.url)
						if msg := remotepinky.CheckURL(u); msg != "" {
							l.err = locales.LinkPinkyURLInvalid()
						} else {
							st.RemotePinkyURL, l.editingURL, l.err, l.at = u, false, "", time.Time{}
							a.changed()
						}
					}
					if button(c, locales.SettingsCancel(), btnOpt{small: true}).Clicked() {
						l.editingURL, l.err = false, ""
					}
				})
			})
			settingRow(c, locales.LinkPinkyToken(), locales.LinkPinkyTokenDesc(), false, func() {
				mg.Row(c).Gap(8).AlignItems(mg.Center).Children(func() {
					in := mg.TextInput(c.Key("link-token"), &l.token).Label(locales.LinkPinkyToken()).Placeholder(locales.LinkPinkyTokenPlaceholder()).Width(200)
					if !l.showToken {
						in.Password()
					}
					word, label := locales.RemoteShow(), locales.RemoteShowToken()
					if l.showToken {
						word, label = locales.RemoteHide(), locales.RemoteHideToken()
					}
					if button(c, word, btnOpt{small: true}).Label(label).Clicked() {
						l.showToken = !l.showToken
					}
					if button(c, locales.LinkPinkyConnect(), btnOpt{small: true, kind: btnPrimary}).Clicked() {
						a.saveLinkPinky(c)
					}
				})
			})
			if l.err != "" {
				mg.Text(c, l.err).FontSize(fsSmall).TextColor(p.red).Role(mg.RoleStatus).Margin(0, sp4, sp2, sp4)
			}
			if l.ok {
				mg.Text(c, locales.LinkPinkyConnected()).FontSize(fsSmall).LineHeight(1.4).TextColor(p.ink2).Margin(0, sp4, sp2, sp4)
				if len(l.phones) == 0 {
					mg.Text(c, locales.LinkPinkyNoPhones()).FontSize(fsSmall).TextColor(p.ink2).Margin(0, sp4, sp2, sp4)
				} else {
					settingRow(c, locales.LinkPinkyPhones(), "", true, func() {
						mg.Column(c).Gap(4).Children(func() {
							for _, ph := range l.phones {
								line := ph.Name
								if ph.StatusLine != "" {
									line += " · " + ph.StatusLine
								} else if ph.OSVersion != "" {
									line += " · " + ph.OSVersion
								}
								mg.Text(c, line).FontSize(fsSmall)
							}
						})
					})
				}
			}
		})
	})
}

func (a *app) saveLinkPinky(c *mg.Context) {
	l := &a.link
	st := &a.settings
	u := strings.TrimSpace(st.RemotePinkyURL)
	if l.editingURL {
		u = strings.TrimSpace(l.url)
	}
	if u == "" || strings.TrimSpace(l.token) == "" {
		l.err = locales.LinkPinkyNeedURL()
		return
	}
	if msg := remotepinky.CheckURL(u); msg != "" {
		l.err = locales.LinkPinkyURLInvalid()
		return
	}
	store := a.secrets()
	if !secret.Supported(store) {
		l.err = locales.LinkPinkyNoSecrets()
		return
	}
	if err := store.Save(secret.RemotePinkyTokenAccount, strings.TrimSpace(l.token)); err != nil {
		l.err = locales.LinkPinkyFailed(err.Error())
		return
	}
	st.RemotePinkyURL, l.editingURL, l.token, l.err, l.at, l.ok = u, false, "", "", time.Time{}, false
	a.changed()
	c.Toast(locales.LinkPinkySaved())
}

// remotePhoneCenter is the Phone screen for a phone held by another Pinky.
// When that phone is online, this window shows its live screen the same
// way a local phone does; approvals still stay on the other computer.
func (a *app) remotePhoneCenter(c *mg.Context, d gateway.DeviceView) {
	if d.Info.State == driver.StateOnline && d.Status != gateway.DeviceOffline && d.Status != gateway.DeviceConnecting {
		a.phoneLive(c, d)
		return
	}
	p := pal(c)
	mg.Column(c).AlignItems(mg.Center).Gap(sp3).MaxWidth(420).Children(func() {
		stateTitle(c, d.Info.Name)
		mg.Text(c, locales.LinkPinkyOnOther()).FontSize(fsBody).TextColor(p.ink2).TextAlign(mg.Center)
		if d.StatusLine != "" {
			mg.Text(c, d.StatusLine).FontSize(fsSmall).TextColor(p.ink2).TextAlign(mg.Center)
		}
		mg.Text(c, locales.LinkPinkyWatchHere()).FontSize(fsSmall).LineHeight(1.4).TextColor(p.ink2).TextAlign(mg.Center)
		mg.Text(c, locales.LinkPinkyApprovals()).FontSize(fsSmall).LineHeight(1.4).TextColor(p.ink2).TextAlign(mg.Center)
		mg.Text(c, locales.LinkPinkyCableStays()).FontSize(fsSmall).LineHeight(1.4).TextColor(p.ink2).TextAlign(mg.Center)
	})
}

// remoteBanner is the note above a remote phone's live picture.
func (a *app) remoteBanner(c *mg.Context, d gateway.DeviceView, width float32) float32 {
	p := pal(c)
	line1 := locales.LinkPinkyOnOther()
	line2 := locales.LinkPinkyWatchHere()
	_, h1 := c.MeasureText(width, mg.Span{Text: line1, Size: fsBody})
	_, h2 := c.MeasureText(width, mg.Span{Text: line2, Size: fsSmall})
	h := h1 + 4 + h2
	mg.Column(c).Width(width).Height(h).Gap(4).AlignItems(mg.Center).Children(func() {
		mg.Text(c, line1).FontSize(fsBody).TextColor(p.ink2).TextAlign(mg.Center)
		mg.Text(c, line2).FontSize(fsSmall).LineHeight(1.4).TextColor(p.ink2).TextAlign(mg.Center)
	})
	_ = d
	return h
}
