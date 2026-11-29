// Package services reports which sharing services are on. A source that cannot
// be read is unknown; nothing here guesses a state.
package services

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/phspagiari/onair/internal/model"
	"github.com/phspagiari/onair/internal/runner"
)

const (
	LaunchctlPath = "/bin/launchctl"
	ProfilerPath  = "/usr/sbin/system_profiler"

	launchctlTimeout = 5 * time.Second
	profilerTimeout  = 15 * time.Second

	// launchctlNotFound is the exit code of `launchctl print` for a service that
	// is not loaded.
	launchctlNotFound = 113
)

const (
	idBluetooth = "bluetooth"
	idAirPlay   = "airplay_receiver"
)

var launchctlServices = []struct {
	id, label, target, hint string
}{
	{"remote_login", "Remote Login", "system/com.openssh.sshd", "System Settings → General → Sharing → Remote Login"},
	{"screen_sharing", "Screen Sharing", "system/com.apple.screensharing", "System Settings → General → Sharing → Screen Sharing"},
	{"file_sharing", "File Sharing", "system/com.apple.smbd", "System Settings → General → Sharing → File Sharing"},
	{"remote_apple_events", "Remote Apple Events", "system/com.apple.AEServer", "System Settings → General → Sharing → Remote Application Scripting"},
}

// Launchctl reports the four launchd-backed sharing services, in fixed order.
// Exit 0 means loaded (on), 113 means not loaded (off); anything else is unknown.
func Launchctl(ctx context.Context, r runner.Runner) []model.Service {
	out := make([]model.Service, 0, len(launchctlServices))
	for _, s := range launchctlServices {
		svc := model.Service{ID: s.id, Label: s.label, Hint: s.hint}
		svc.State, svc.Err = launchctlState(ctx, r, s.target)
		out = append(out, svc)
	}
	return out
}

func launchctlState(ctx context.Context, r runner.Runner, target string) (model.Tri, string) {
	ctx, cancel := context.WithTimeout(ctx, launchctlTimeout)
	defer cancel()
	res, err := r.Run(ctx, LaunchctlPath, "print", target)
	switch {
	case err != nil:
		return model.Unknown, err.Error()
	case res.ExitCode == 0:
		return model.On, ""
	case res.ExitCode == launchctlNotFound:
		return model.Off, ""
	}
	return model.Unknown, fmt.Sprintf("launchctl exit %d", res.ExitCode)
}

type btProfile struct {
	Data []struct {
		Controller struct {
			State        string `json:"controller_state"`
			Discoverable string `json:"controller_discoverable"`
		} `json:"controller_properties"`
	} `json:"SPBluetoothDataType"`
}

// Bluetooth reports the controller power state from system_profiler.
func Bluetooth(ctx context.Context, r runner.Runner) model.Service {
	svc := model.Service{
		ID:    idBluetooth,
		Label: "Bluetooth",
		State: model.Unknown,
		Hint:  "System Settings → Bluetooth",
	}
	ctx, cancel := context.WithTimeout(ctx, profilerTimeout)
	defer cancel()
	res, err := r.Run(ctx, ProfilerPath, "SPBluetoothDataType", "-json")
	if err != nil {
		svc.Err = err.Error()
		return svc
	}
	if res.ExitCode != 0 {
		svc.Err = fmt.Sprintf("system_profiler exit %d", res.ExitCode)
		return svc
	}
	var p btProfile
	if err := json.Unmarshal(res.Stdout, &p); err != nil {
		svc.Err = "parse system_profiler output: " + err.Error()
		return svc
	}
	if len(p.Data) == 0 {
		svc.Err = "system_profiler reported no Bluetooth controller"
		return svc
	}
	c := p.Data[0].Controller
	switch c.State {
	case "attrib_on":
		svc.State = model.On
	case "attrib_off":
		svc.State = model.Off
	default:
		svc.Err = fmt.Sprintf("unrecognised controller_state %q", c.State)
		return svc
	}
	if c.Discoverable == "attrib_on" {
		svc.Detail = "discoverable"
	}
	return svc
}

// AirPlay infers the AirPlay Receiver from the listener rows: it is on when
// ControlCenter listens on 7000. Absence is an inference, not a reading.
func AirPlay(listeners []model.Listener, listenersErr error) model.Service {
	svc := model.Service{
		ID:    idAirPlay,
		Label: "AirPlay Receiver",
		Hint:  "System Settings → General → AirDrop & Handoff → AirPlay Receiver",
	}
	if listenersErr != nil {
		svc.State = model.Unknown
		svc.Err = listenersErr.Error()
		return svc
	}
	for _, l := range listeners {
		if l.Command == "ControlCenter" && l.Port == 7000 {
			svc.State = model.On
			return svc
		}
	}
	svc.State = model.Off
	svc.Inferred = true
	return svc
}

// All returns the six services in display order: the four launchd services,
// AirPlay Receiver, Bluetooth.
func All(ctx context.Context, r runner.Runner, listeners []model.Listener, listenersErr error) []model.Service {
	out := Launchctl(ctx, r)
	out = append(out, AirPlay(listeners, listenersErr), Bluetooth(ctx, r))
	return out
}
