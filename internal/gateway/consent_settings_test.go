package gateway

import (
	"testing"

	"github.com/DIYgod/pinky/internal/screen"
)

func TestSetConsentAlwaysAndTask(t *testing.T) {
	g, _ := newTestGateway(t)
	defer g.Close()

	if err := g.SetConsent(Consent{Level: ConsentAlways, Rule: "Payments", AppID: "app.dinely", AppName: "Dinely"}); err != nil {
		t.Fatal(err)
	}
	xs := g.Exemptions()
	if len(xs) != 1 || xs[0].Rule != "Payments" || xs[0].AppID != "app.dinely" {
		t.Fatalf("exemptions %+v", xs)
	}

	if err := g.SetConsent(Consent{Level: ConsentTask, Rule: "Messages", AppName: "Chatter"}); err != nil {
		t.Fatal(err)
	}
	tg := g.TaskGrants()
	if len(tg) != 1 || tg[0].Rule != "Messages" || tg[0].Level != ConsentTask {
		t.Fatalf("task grants %+v", tg)
	}
	// Task consent replaces always-allow for that rule+app when switching levels on Messages — Payments stays.
	if got := g.Exemptions(); len(got) != 1 || got[0].Rule != "Payments" {
		t.Fatalf("payments exemption lost: %+v", got)
	}

	if err := g.SetConsent(Consent{Level: ConsentAsk, Rule: "Messages", AppName: "Chatter"}); err != nil {
		t.Fatal(err)
	}
	if got := g.TaskGrants(); len(got) != 0 {
		t.Fatalf("task grants after ask: %+v", got)
	}

}


func TestSetConsentDeny(t *testing.T) {
	g, _ := newTestGateway(t)
	defer g.Close()
	if err := g.SetConsent(Consent{Level: ConsentDeny, Rule: "Payments", AppName: "Dinely"}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range g.Rules().File {
		if r.Name == consentDenyRuleName("Payments", "", "Dinely") && r.Decision == "deny" {
			found = true
		}
	}
	if !found {
		t.Fatalf("deny rule missing: %+v", g.Rules().File)
	}
	if err := g.SetConsent(Consent{Level: ConsentAsk, Rule: "Payments", AppName: "Dinely"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range g.Rules().File {
		if r.Name == consentDenyRuleName("Payments", "", "Dinely") {
			t.Fatal("deny rule still present")
		}
	}
}

func TestSplitGrantKey(t *testing.T) {
	app := screen.App{ID: "a.b", Name: "Hello"}
	key := grantKey("Payments", app)
	rule, got := splitGrantKey(key)
	if rule != "Payments" || got.ID != "a.b" || got.Name != "hello" {
		t.Fatalf("split %q => %q %+v", key, rule, got)
	}
}

func leaseHasGrant(g *Gateway, deviceID, rule string, app screen.App) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	d := g.devices[deviceID]
	if d == nil || d.lease == nil || d.lease.ended || d.lease.grants == nil {
		return false
	}
	return d.lease.grants[grantKey(rule, app)]
}

func pendingHasGrant(g *Gateway, rule string, app screen.App) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.pendingGrants[grantKey(rule, app)]
	return ok
}

func TestGrantForTaskNextOnlyOnce(t *testing.T) {
	g, _ := newTestGateway(t)
	waitOpen(t, g, "pixel")
	app := screen.App{ID: "app.dinely", Name: "Dinely"}
	if err := g.GrantForTask("Payments", app.ID, app.Name); err != nil {
		t.Fatal(err)
	}
	if got := g.TaskGrants(); len(got) != 1 || got[0].Rule != "Payments" {
		t.Fatalf("pending task grants %+v", got)
	}

	s1, _ := connect(t, g, "Order lunch")
	if !leaseHasGrant(g, "pixel", "Payments", app) {
		t.Fatal("first task should receive the Settings task grant")
	}
	// Pending was consumed; list may still show it as active on the open lease.
	s1.CloseNow()
	if leaseHasGrant(g, "pixel", "Payments", app) {
		t.Fatal("grant should end with the lease")
	}
	if got := g.TaskGrants(); len(got) != 0 {
		t.Fatalf("after first task ends, grant must not remain pending: %+v", got)
	}

	s2, _ := connect(t, g, "Order dinner")
	defer s2.CloseNow()
	if leaseHasGrant(g, "pixel", "Payments", app) {
		t.Fatal("second task must not inherit Settings “allow for this task”")
	}
}

func TestGrantForTaskOpenOnly(t *testing.T) {
	g, _ := newTestGateway(t)
	waitOpen(t, g, "pixel")
	app := screen.App{ID: "app.chat", Name: "Chatter"}
	s1, _ := connect(t, g, "Send a note")
	if err := g.GrantForTask("Messages", app.ID, app.Name); err != nil {
		t.Fatal(err)
	}
	if !leaseHasGrant(g, "pixel", "Messages", app) {
		t.Fatal("open task should get the grant immediately")
	}
	if pendingHasGrant(g, "Messages", app) {
		t.Fatal("open-task grant must not stay pending for a later task")
	}
	s1.CloseNow()

	s2, _ := connect(t, g, "Send another")
	defer s2.CloseNow()
	if leaseHasGrant(g, "pixel", "Messages", app) {
		t.Fatal("later task must not get a grant that was set only for prior open tasks")
	}
}

func TestConsentRulesHaveDenyMapping(t *testing.T) {
	for _, rule := range ConsentRules() {
		if actions := consentDenyActions(rule); len(actions) == 0 {
			t.Fatalf("ConsentRules entry %q has no deny mapping", rule)
		}
	}
}
