package gateway

import (
	"errors"
	"fmt"
	"strings"

	"github.com/DIYgod/pinky/internal/approval"
	"github.com/DIYgod/pinky/internal/policy"
	"github.com/DIYgod/pinky/internal/screen"
)

// "Always allow" on an approval keeps the person's answer in the rules
// file (policy.Exemption): in the app, the rules that asked no longer ask
// about such steps, in later tasks and after a restart, until the person
// takes it back in Settings › Safety. It also allows the rest of the task,
// as Allow for this task does, which covers what an exemption may not
// lift: a task's app list. Approvals it cannot be kept for (the agent's
// own questions, copying files, opening apps and links, every action
// asking) count as Allow for this task, or as Allow once where that keeps
// nothing either (Gateway.Decide), and NeedView.AlwaysAllow tells the
// client not to offer it there.

// Exemption is one of the person's Always allow answers, as Settings ›
// Safety lists it: in the app, Rule no longer asks about the steps it asks
// about, nor do the rules in With about those steps.
//
// An answer to changing a phone's settings, reading an app's logs or
// installing an app names the agent and the phone it is for (Agent,
// DeviceID): that agent no longer asks about it on that phone, for App
// logs in that app only, and for an install for that app id signed by
// that signer only (Signer).
type Exemption struct {
	Rule    string   // the rule the approval named, such as "Payments"
	With    []string // rules that asked with it, such as "Commits"
	AppID   string   // package name or bundle id; empty when the phone gave none
	AppName string   // the app's name; empty when the phone gave none
	// Agent, DeviceID and DeviceName are set on an answer about "Phone
	// settings", "App logs" or "Installing from the computer": the agent's
	// name and the phone's id and name. Empty on the others, which apply
	// to every agent and phone.
	Agent      string
	DeviceID   string
	DeviceName string
	// Signer and SignerName are set on an answer about "Installing from
	// the computer": the signer's key (certificate SHA-256 or team id)
	// and their name.
	Signer     string
	SignerName string
}

// Exemptions lists the person's Always allow answers, oldest first, after
// taking in hand edits of the rules files.
func (g *Gateway) Exemptions() []Exemption {
	g.refreshRules()
	xs := g.policy.Exemptions()
	out := make([]Exemption, len(xs))
	for i, x := range xs {
		out[i] = Exemption{Rule: x.Rule, With: append([]string(nil), x.With...), AppID: x.App, AppName: x.AppName,
			Agent: x.Agent, DeviceID: x.Device, DeviceName: x.DeviceName, Signer: x.Signer, SignerName: x.SignerName}
	}
	return out
}

// RemoveExemption takes back an Always allow, as Exemptions listed it: its
// rules ask again in its app.
func (g *Gateway) RemoveExemption(x Exemption) error {
	return g.policy.Unexempt(policy.Exemption{Rule: x.Rule, App: x.AppID, AppName: x.AppName, Agent: x.Agent, Device: x.DeviceID,
		Signer: x.Signer})
}

// canAlwaysAllow reports whether an approval's Always allow can be kept:
// an action the policy asked about, in an app, not a launch (whose app is
// not the one the panel names), with a rule an exemption may lift, or a
// change of the phone's settings, a read of an app's logs or an install
// (standingAsk);
// not while every action asks, and not while rules.yaml has a hand edit
// that cannot be used.
func (g *Gateway) canAlwaysAllow(info approval.Info) bool {
	if st, ok := standingOf(info); ok {
		return g.policy.CanKeepStanding(st.grant())
	}
	snap, ok := actionSnapshot(info)
	return ok && g.policy.CanExempt(snap.asks, snap.grantApp)
}

// standingAsk is the Data of an approval to change a phone's settings or
// read an app's logs, and part of an install's (appAsk): whom and what its
// Always allow would be for. It is kept per agent and phone, for logs per
// app too, since an agent only reads the logs of the app it names, and for
// an install per app id and signer, so that another app, or a build of the
// same id that someone else signed, still asks. Copying files, handing
// over a screen recording and uninstalling have none: those ask every
// time.
type standingAsk struct {
	rule       string // settingsRule, policy.RuleAppLogs or policy.RuleInstall
	agent      string
	device     string
	deviceName string
	app        screen.App // the app whose logs, or the app installed; zero for settings
	signer     string     // install: driver.Package.SignerKey
	signerName string     // install: driver.Package.Signer
}

// grant is what the policy keeps for the answer.
func (st *standingAsk) grant() policy.Grant {
	return policy.Grant{Rule: st.rule, Agent: st.agent, Device: st.device, DeviceName: st.deviceName,
		App: st.app, Signer: st.signer, SignerName: st.signerName}
}

// standingOf returns an approval's standingAsk.
func standingOf(info approval.Info) (*standingAsk, bool) {
	if info.Kind != approval.KindAction {
		return nil, false
	}
	switch d := info.Data.(type) {
	case *standingAsk:
		return d, true
	case *appAsk:
		return d.standing, d.standing != nil
	}
	return nil, false
}

// standingAllowed reports whether the person always allows the lease's
// agent what rule asks about on its phone (in app, for logs).
func (g *Gateway) standingAllowed(l *lease, rule string, app screen.App) bool {
	return g.policy.Standing(policy.Grant{Rule: rule, Agent: l.session.agent.Name, Device: l.dev.id, App: app})
}

// actionSnapshot returns an approval's action, unless it is a launch.
func actionSnapshot(info approval.Info) (*snapshot, bool) {
	snap, ok := info.Data.(*snapshot)
	return snap, ok && info.Kind == approval.KindAction && !snap.launch
}

// alwaysAllow keeps an approval's Always allow, when it can be kept. The
// engine applies it even when the rules file cannot be saved, which the
// error reports, as it does a rules.yaml that cannot be used (the panel
// may have offered Always allow before it broke).
func (g *Gateway) alwaysAllow(info approval.Info) error {
	if st, ok := standingOf(info); ok {
		x, err := g.policy.KeepStanding(st.grant())
		switch {
		case errors.Is(err, policy.ErrNotExemptable):
			return nil
		case err != nil:
			g.log.Warn("always allow: save the rules file", "rule", st.rule, "agent", st.agent, "device", st.device, "err", err)
			return fmt.Errorf("the step is allowed, but Always allow was not saved: %w", err)
		}
		g.log.Info("always allow", "rule", x.Rule, "agent", x.Agent, "device", x.Device, "app", appLabel(st.app))
		return nil
	}
	snap, ok := actionSnapshot(info)
	if !ok {
		return nil
	}
	x, err := g.policy.Exempt(snap.asks, snap.grantApp)
	switch {
	case errors.Is(err, policy.ErrNotExemptable):
		return nil
	case err != nil:
		g.log.Warn("always allow: save the rules file", "rule", x.Rule, "app", appLabel(snap.grantApp), "err", err)
		return fmt.Errorf("the step is allowed, but Always allow was not saved: %w", err)
	}
	g.log.Info("always allow", "rule", x.Rule, "with", x.With, "app", appLabel(snap.grantApp))
	return nil
}

// exemptedNote tells the agent that an action ran without asking because
// the person always allows it in the app.
func exemptedNote(res *Result, v policy.Verdict, p *prep) *Result {
	if res == nil || len(v.Exempted) == 0 || (res.Status != StatusSettled && res.Status != StatusUncertain) {
		return res
	}
	note := fmt.Sprintf("No approval needed: the person always allows %q in %s.", v.Exempted[0], exemptionApp(grantApp(p)))
	res.Message = strings.TrimSpace(note + " " + res.Message)
	return res
}

// exemptedLine is the second line of the step of an action that ran
// without asking because the person always allows it in the app, so that
// whoever reviews the task can tell a standing answer from one given then:
// "Always allowed: “Payments” in Dinely". It names the rule exemptedNote
// names; the client reads the line back by its pattern (ui/gwtext.go).
func exemptedLine(p *prep) string {
	return fmt.Sprintf("Always allowed: “%s” in %s", p.exempted[0], exemptionApp(grantApp(p)))
}

func exemptionApp(a screen.App) string {
	if l := appLabel(a); l != "" {
		return l
	}
	return "this app"
}


// ConsentLevel is how Settings › Safety pre-approves a rule in an app
// without waiting for an approval prompt.
type ConsentLevel string

const (
	ConsentDeny     ConsentLevel = "deny"      // refuse matching actions
	ConsentTask     ConsentLevel = "task"      // allow for open tasks now, or the next task once
	ConsentAlways   ConsentLevel = "always"    // Always allow (rules.yaml always_allow)
	ConsentAsk      ConsentLevel = "ask"       // clear a prior Settings consent for this rule+app
)

// Consent is one Settings pre-approval: rule + app + level.
type Consent struct {
	Level   ConsentLevel
	Rule    string // e.g. "Payments"
	AppID   string
	AppName string
}

// AddExemption keeps an Always allow for rule in app from Settings, without
// an approval prompt. It refuses rules that cannot be lifted (uninstall,
// export recording, PresetEvery, empty app).
func (g *Gateway) AddExemption(rule, appID, appName string) error {
	app := screen.App{ID: strings.TrimSpace(appID), Name: strings.TrimSpace(appName)}
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return fmt.Errorf("choose a rule")
	}
	if app.ID == "" && app.Name == "" {
		return fmt.Errorf("choose an app")
	}
	x, err := g.policy.Exempt([]string{rule}, app)
	switch {
	case errors.Is(err, policy.ErrNotExemptable):
		return fmt.Errorf("“%s” cannot be always allowed from Settings (every-action asking is on, the app is unknown, or this rule cannot be lifted)", rule)
	case err != nil:
		return err
	}
	g.log.Info("settings always allow", "rule", x.Rule, "app", appLabel(app))
	g.emit(Event{Kind: EventNeeds})
	return nil
}

// GrantForTask is the Settings form of “Allow for this task”. When a task
// is already open, it applies only to those open leases. When none is open,
// it is held for the next task only and is cleared once that task starts,
// so a later task does not inherit it. There is no separate connection-
// scoped store: Pinky's approvals are once / this task / always.
func (g *Gateway) GrantForTask(rule, appID, appName string) error {
	app := screen.App{ID: strings.TrimSpace(appID), Name: strings.TrimSpace(appName)}
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return fmt.Errorf("choose a rule")
	}
	if app.ID == "" && app.Name == "" {
		return fmt.Errorf("choose an app")
	}
	if !policyExemptableRule(rule) {
		return fmt.Errorf("“%s” cannot be allowed for a task from Settings", rule)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	key := grantKey(rule, app)
	open := false
	for _, s := range g.sessions {
		for _, l := range s.leases {
			if l == nil || l.ended {
				continue
			}
			if l.grants == nil {
				l.grants = map[string]bool{}
			}
			l.grants[key] = true
			open = true
		}
	}
	if g.settingsTaskActive == nil {
		g.settingsTaskActive = map[string]screen.App{}
	}
	g.settingsTaskActive[key] = app
	if open {
		// Only the tasks that are already running; do not leave it for later.
		delete(g.pendingGrants, key)
	} else {
		if g.pendingGrants == nil {
			g.pendingGrants = map[string]screen.App{}
		}
		g.pendingGrants[key] = app
	}
	g.log.Info("settings allow for task", "rule", rule, "app", appLabel(app), "open", open)
	return nil
}

// RevokeTaskGrant takes back a Settings “Allow for this task” for rule in
// app from open leases and the pending list.
func (g *Gateway) RevokeTaskGrant(rule, appID, appName string) {
	app := screen.App{ID: strings.TrimSpace(appID), Name: strings.TrimSpace(appName)}
	rule = strings.TrimSpace(rule)
	key := grantKey(rule, app)
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.pendingGrants, key)
	delete(g.settingsTaskActive, key)
	for _, s := range g.sessions {
		for _, l := range s.leases {
			if l == nil || l.grants == nil {
				continue
			}
			delete(l.grants, key)
		}
	}
}

// TaskGrants lists Settings “Allow for this task” entries that are waiting
// for the next task, or still active on an open lease from Settings.
func (g *Gateway) TaskGrants() []Consent {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pruneSettingsTaskActiveLocked()
	seen := map[string]Consent{}
	for key, app := range g.pendingGrants {
		rule, _ := splitGrantKey(key)
		seen[key] = Consent{Level: ConsentTask, Rule: rule, AppID: app.ID, AppName: app.Name}
	}
	for key, app := range g.settingsTaskActive {
		if _, ok := seen[key]; ok {
			continue
		}
		rule, _ := splitGrantKey(key)
		seen[key] = Consent{Level: ConsentTask, Rule: rule, AppID: app.ID, AppName: app.Name}
	}
	out := make([]Consent, 0, len(seen))
	for _, c := range seen {
		out = append(out, c)
	}
	return out
}

// pruneSettingsTaskActiveLocked drops Settings task grants whose open leases
// have all ended and that are not still pending for the next task. Caller holds g.mu.
func (g *Gateway) pruneSettingsTaskActiveLocked() {
	for key := range g.settingsTaskActive {
		if _, pending := g.pendingGrants[key]; pending {
			continue
		}
		alive := false
		for _, s := range g.sessions {
			for _, l := range s.leases {
				if l != nil && !l.ended && l.grants != nil && l.grants[key] {
					alive = true
				}
			}
		}
		if !alive {
			delete(g.settingsTaskActive, key)
		}
	}
}

// applyPendingGrantsLocked copies Settings “next task” grants onto a new
// lease and clears the pending list so a later task does not inherit them.
// Caller holds g.mu.
func (g *Gateway) applyPendingGrantsLocked(l *lease) {
	if l == nil || len(g.pendingGrants) == 0 {
		return
	}
	if l.grants == nil {
		l.grants = map[string]bool{}
	}
	if g.settingsTaskActive == nil {
		g.settingsTaskActive = map[string]screen.App{}
	}
	for key, app := range g.pendingGrants {
		l.grants[key] = true
		g.settingsTaskActive[key] = app
	}
	g.pendingGrants = map[string]screen.App{}
}

func policyExemptableRule(rule string) bool {
	switch rule {
	case "", policy.RuleTaskApps, policy.RuleEvery, policy.RuleReadOnly, policy.RuleAgentScope, policy.RuleBlocked,
		policy.RuleInstall, policy.RuleUninstall, policy.RulePinkyApps, policy.RuleSystemApps:
		return false
	}
	return true
}

func splitGrantKey(key string) (rule string, app screen.App) {
	// grantKey is rule + "\x00" + id + "\x00" + name — keep in sync with state.go.
	parts := strings.Split(key, "\x00")
	if len(parts) >= 1 {
		rule = parts[0]
	}
	if len(parts) >= 2 {
		app.ID = parts[1]
	}
	if len(parts) >= 3 {
		app.Name = parts[2]
	}
	return rule, app
}

// SetConsent applies a Settings consent choice: deny, allow for this task,
// always allow, or ask again (clear task grant and always-allow exemption).
func (g *Gateway) SetConsent(c Consent) error {
	c.Rule = strings.TrimSpace(c.Rule)
	c.AppID = strings.TrimSpace(c.AppID)
	c.AppName = strings.TrimSpace(c.AppName)
	switch c.Level {
	case ConsentAlways:
		g.RevokeTaskGrant(c.Rule, c.AppID, c.AppName)
		return g.AddExemption(c.Rule, c.AppID, c.AppName)
	case ConsentTask:
		_ = g.policy.Unexempt(policy.Exemption{Rule: c.Rule, App: c.AppID, AppName: c.AppName})
		return g.GrantForTask(c.Rule, c.AppID, c.AppName)
	case ConsentDeny:
		g.RevokeTaskGrant(c.Rule, c.AppID, c.AppName)
		_ = g.policy.Unexempt(policy.Exemption{Rule: c.Rule, App: c.AppID, AppName: c.AppName})
		return g.denyConsentRule(c.Rule, c.AppID, c.AppName)
	case ConsentAsk:
		g.RevokeTaskGrant(c.Rule, c.AppID, c.AppName)
		_ = g.policy.Unexempt(policy.Exemption{Rule: c.Rule, App: c.AppID, AppName: c.AppName})
		_ = g.removeConsentDenyRule(c.Rule, c.AppID, c.AppName)
		return nil
	default:
		return fmt.Errorf("unknown consent level %q", c.Level)
	}
}

func consentDenyRuleName(rule, appID, appName string) string {
	app := strings.TrimSpace(appName)
	if app == "" {
		app = strings.TrimSpace(appID)
	}
	return "Settings deny " + rule + " in " + app
}

func consentDenyActions(rule string) []string {
	switch rule {
	case "Payments":
		return []string{string(policy.Payment)}
	case "Messages":
		return []string{string(policy.SendMessage)}
	case "Commits":
		return []string{string(policy.Commit)}
	case "Installs and links":
		return []string{string(policy.InstallApp), string(policy.OpenURL)}
	case "Calls":
		return []string{string(policy.Call)}
	case "Settings changes":
		return []string{string(policy.ChangeSetting)}
	default:
		return nil
	}
}

func (g *Gateway) denyConsentRule(rule, appID, appName string) error {
	actions := consentDenyActions(rule)
	if len(actions) == 0 {
		return fmt.Errorf("“%s” has no Settings deny mapping; add a Deny rule under Rules instead", rule)
	}
	app := strings.TrimSpace(appName)
	if app == "" {
		app = strings.TrimSpace(appID)
	}
	if app == "" {
		return fmt.Errorf("choose an app")
	}
	name := consentDenyRuleName(rule, appID, appName)
	g.refreshRules()
	view := g.Rules()
	base := append([]RuleView(nil), view.File...)
	list := append([]RuleView(nil), view.File...)
	// Replace an earlier Settings deny for the same rule+app.
	kept := list[:0:0]
	for _, r := range list {
		if r.Name == name {
			continue
		}
		kept = append(kept, r)
	}
	apps := []string{app}
	if id := strings.TrimSpace(appID); id != "" && id != app {
		apps = []string{id}
	}
	kept = append(kept, RuleView{Name: name, Apps: apps, Actions: actions, Decision: "deny"})
	return g.SetRules(base, kept)
}

func (g *Gateway) removeConsentDenyRule(rule, appID, appName string) error {
	name := consentDenyRuleName(rule, appID, appName)
	g.refreshRules()
	view := g.Rules()
	base := append([]RuleView(nil), view.File...)
	kept := base[:0:0]
	found := false
	for _, r := range view.File {
		if r.Name == name {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return nil
	}
	return g.SetRules(base, kept)
}

// ConsentRules are the preset Ask rules Settings can pre-approve.
func ConsentRules() []string {
	return []string{"Payments", "Messages", "Commits", "Installs and links", "Calls", "Settings changes"}
}
