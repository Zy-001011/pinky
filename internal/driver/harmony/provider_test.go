package harmony

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
)

func fakeRunner(script map[string]string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, []byte, error) {
		key := strings.Join(args, " ")
		if out, ok := script[key]; ok {
			return []byte(out), nil, nil
		}
		// prefix match for shell commands with varying tails
		for k, out := range script {
			if strings.HasPrefix(key, k) {
				return []byte(out), nil, nil
			}
		}
		return nil, []byte("unexpected: " + key), errors.New("unexpected hdc " + key)
	}
}

func TestProviderListOpen(t *testing.T) {
	script := map[string]string{
		"list targets -v": "HM1\tUSB\tConnected\n",
		"-t HM1 shell param get const.product.name":             "Mate 70",
		"-t HM1 shell param get const.product.model":            "ALN-AL00",
		"-t HM1 shell param get const.ohos.fullname":            "HarmonyOS 5.0.0",
		"-t HM1 shell param get const.product.software.version": "",
		"-t HM1 shell param get const.ohos.apiversion":          "",
	}
	p := NewProvider(Config{Client: &Client{Run: fakeRunner(script)}})
	if p.Platform() != driver.Harmony {
		t.Fatalf("platform %s", p.Platform())
	}
	infos, err := p.List(context.Background())
	if err != nil || len(infos) != 1 {
		t.Fatalf("list: %+v %v", infos, err)
	}
	if infos[0].Name != "Mate 70" || infos[0].Backend != "hdc" || infos[0].State != driver.StateOnline {
		t.Fatalf("%+v", infos[0])
	}
	dev, err := p.Open(context.Background(), "HM1")
	if err != nil {
		t.Fatal(err)
	}
	if dev.Info().ID != "HM1" {
		t.Fatalf("%+v", dev.Info())
	}
	_ = dev.Close()
}

func TestProviderNoHDC(t *testing.T) {
	p := NewProvider(Config{Client: &Client{Run: func(context.Context, ...string) ([]byte, []byte, error) {
		return nil, nil, ErrNoHDC
	}}})
	infos, err := p.List(context.Background())
	if err != nil || len(infos) != 0 {
		t.Fatalf("%v %v", infos, err)
	}
	hc := p.CheckHost()
	if hc.Missing != "hdc" {
		t.Fatalf("%+v", hc)
	}
}

func TestProviderOpenMissing(t *testing.T) {
	p := NewProvider(Config{Client: &Client{Run: fakeRunner(map[string]string{
		"list targets -v": "OTHER\tUSB\tConnected\n",
	})}})
	_, err := p.Open(context.Background(), "HM1")
	if !errors.Is(err, driver.ErrNotFound) {
		t.Fatalf("err %v", err)
	}
}
