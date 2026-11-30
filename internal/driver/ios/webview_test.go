package ios

import (
	"errors"
	"testing"

	"github.com/DIYgod/pinky/internal/driver"
	"github.com/danielpaulus/go-ios/ios/webinspector"
)

func TestStatusFromInspectorErr(t *testing.T) {
	st := statusFromInspectorErr(webinspector.ErrWebInspectorDisabled)
	if st.Available || st.Reason != driver.FrontendNeedWebInspector {
		t.Fatalf("%+v", st)
	}
	st = statusFromInspectorErr(errors.New("web inspector is not enabled on the device; enable Settings"))
	if st.Reason != driver.FrontendNeedWebInspector {
		t.Fatalf("string form %+v", st)
	}
	st = statusFromInspectorErr(errors.New("no pages"))
	if st.Reason != driver.FrontendNeedInspectable {
		t.Fatalf("other err %+v", st)
	}
}
