package driver

import "testing"

func TestIsFrontendLog(t *testing.T) {
	yes := []LogLine{
		{Tag: "chromium", Text: `[INFO:CONSOLE(12)] "hello from js", source: https://app.example/main.js (12)`},
		{Tag: "chromium", Text: `[ERROR:CONSOLE(1)] "TypeError: x is not a function", source: file:///android_asset/www/index.html (1)`},
		{Tag: "CordovaLog", Text: "button tapped"},
		{Tag: "console", Text: "debug from the webview"},
		{Tag: "com.apple.JavaScriptCore:console", Text: "ReferenceError: foo is not defined"},
		{Tag: "CDVLogger", Text: "cordova ready"},
		{Tag: "WebKit", Text: `[INFO:CONSOLE(3)] "hi"`},
	}
	no := []LogLine{
		{Tag: "chromium", Text: "shared_image_manager.cc: Failed to create"},
		{Tag: "ActivityManager", Text: "Start proc com.example.app"},
		{Tag: "App", Text: "sign-in password=s3cret"},
		{Tag: "com.apple.WebKit:Process", Text: "WebContent launched"},
		{Tag: "Pinky", Text: "phone is ready"},
		{Tag: "com.apple.CFBundle:strings", Text: "Bundle: <private>, table: Accessibility"},
	}
	for _, l := range yes {
		if !IsFrontendLog(l) {
			t.Errorf("want frontend: %+v", l)
		}
	}
	for _, l := range no {
		if IsFrontendLog(l) {
			t.Errorf("did not want frontend: %+v", l)
		}
	}
}

func TestFilterSourceSplitsNativeAndFrontend(t *testing.T) {
	lines := []LogLine{
		{Tag: "App", Text: "native"},
		{Tag: "chromium", Text: `[INFO:CONSOLE(1)] "js"`},
	}
	got := FilterSource(lines, LogSourceNative)
	if len(got) != 1 || got[0].Text != "native" {
		t.Fatalf("native %+v", got)
	}
	got = FilterSource(lines, LogSourceFrontend)
	if len(got) != 1 || got[0].Text == "native" {
		t.Fatalf("frontend %+v", got)
	}
	if len(FilterSource(nil, LogSourceFrontend)) != 0 {
		t.Fatal("empty frontend should be empty, not nil-as-all")
	}
}
