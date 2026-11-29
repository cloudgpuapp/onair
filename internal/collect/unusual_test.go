package collect

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/procs"
	"github.com/phspagiari/onair/internal/runner"
)

// A running app can declare any bundle id it likes, "odd?app" included. A hold whose id
// was repaired by the parser must not be matched to it: the "?" means the log gave
// something else there.
func TestAttachPIDsSkipsAnUnusualBundleID(t *testing.T) {
	res := procs.NewResolver()
	res.ReadFile = func(path string) ([]byte, error) {
		if path == chromePlist {
			return []byte(strings.ReplaceAll(infoPlist, "com.google.Chrome", "odd?app")), nil
		}
		return nil, os.ErrNotExist
	}
	st := model.SensorState{Known: true, Active: []model.Hold{
		{Kind: model.KindCamera, BundleID: "odd?app"},
	}}
	f := &runner.Fake{Responses: happyResponses(t)}
	if err := AttachPIDs(context.Background(), f, res, &st); err != nil {
		t.Fatal(err)
	}
	if want := []int{}; !reflect.DeepEqual(st.Active[0].PIDs, want) {
		t.Errorf("PIDs = %#v, want %v: an unusual bundle id gets no process lookup", st.Active[0].PIDs, want)
	}
}

// No site and no holder attribution for it either, and no command is run on its behalf.
func TestAttachViaSkipsAnUnusualBundleID(t *testing.T) {
	st := model.SensorState{Known: true, Active: []model.Hold{
		{Kind: model.KindMic, BundleID: "com.google.Chrome?", PIDs: []int{105, 106}},
	}}
	f := &runner.Fake{}
	AttachVia(context.Background(), f, &st, "/home/x", func(string) ([]byte, error) { return nil, os.ErrNotExist })
	if len(f.Calls) != 0 || st.Active[0].HolderPID != 0 || st.Active[0].Via != nil {
		t.Errorf("calls = %v, holder = %d, via = %v; want none", f.Calls, st.Active[0].HolderPID, st.Active[0].Via)
	}
}
