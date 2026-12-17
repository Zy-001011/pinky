package android

import "testing"

func TestParseWebViewSockets(t *testing.T) {
	table := "" +
		"Num       RefCount Protocol Flags    Type St Inode Path\n" +
		"00000000: 00000002 00000000 00010000 0001 01  1234 @webview_devtools_remote_4321\n" +
		"00000001: 00000002 00000000 00010000 0001 01  1235 @chrome_devtools_remote\n" +
		"00000002: 00000002 00000000 00010000 0001 01  1236 /dev/socket/logdw\n"
	got := parseWebViewSockets(table)
	if len(got) != 2 || got[0].pid != 4321 || got[0].abstract != "localabstract:webview_devtools_remote_4321" {
		t.Fatalf("got %+v", got)
	}
	if got[1].abstract != "localabstract:chrome_devtools_remote" {
		t.Fatalf("chrome socket %+v", got[1])
	}
	if pids := parsePidof("  100  200\n"); len(pids) != 2 || pids[0] != 100 || pids[1] != 200 {
		t.Fatalf("pidof %v", pids)
	}
	if pids := parsePSUIDs("PID UID\n101 10123\n102 99\n103 10123\n", 10123); len(pids) != 2 || pids[0] != 101 || pids[1] != 103 {
		t.Fatalf("ps %v", pids)
	}
}
