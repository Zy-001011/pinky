package driver

import "testing"

func TestRedactLogText(t *testing.T) {
	in := "login password=s3cret-value token: abc.def bearer HelloWorld and a normal line"
	got := RedactLogText(in)
	if got != "login password=[redacted] token:[redacted] Bearer [redacted] and a normal line" {
		t.Fatalf("redacted %q", got)
	}
	if again := RedactLogText(got); again != got {
		t.Fatalf("a second pass changed %q into %q", got, again)
	}
	if RedactLogText("mapping the pin pad") != "mapping the pin pad" {
		t.Fatal("a word that is not a secret was hidden")
	}
}
