package tunnel

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const CapXray = "xray_systemd"
const MethodXray = "xray.systemd"

type XrayRequest struct {
	Action  string `json:"action"`
	Confirm bool   `json:"confirm"`
}
type XrayStatus struct {
	Active  string `json:"active"`
	Sub     string `json:"sub"`
	Enabled string `json:"enabled"`
}

func (r XrayRequest) Valid() bool {
	switch r.Action {
	case "status":
		return true
	case "start", "stop", "restart":
		return r.Confirm
	default:
		return false
	}
}

func ControlXray(ctx context.Context, r XrayRequest) (XrayStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return controlXray(r, func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, "systemctl", args...).Output()
	})
}

// The tunnel accepts neither a command line nor a user-specified unit.
func controlXray(r XrayRequest, run func(...string) ([]byte, error)) (XrayStatus, error) {
	var status XrayStatus
	if !r.Valid() {
		return status, errors.New("操作不支持或尚未确认")
	}
	if r.Action != "status" {
		if _, err := run("--no-ask-password", r.Action, "xray.service"); err != nil {
			return status, errors.New("操作失败或超时，请检查 Xray 日志并刷新状态")
		}
	}
	out, err := run("show", "--property=LoadState,ActiveState,SubState,UnitFileState", "xray.service")
	if err != nil {
		return status, errors.New("无法读取 xray.service，请检查 systemd")
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		k, v, _ := strings.Cut(line, "=")
		switch k {
		case "LoadState":
			if v == "not-found" {
				return status, errors.New("未找到 xray.service")
			}
		case "ActiveState":
			status.Active = v
		case "SubState":
			status.Sub = v
		case "UnitFileState":
			status.Enabled = v
		}
	}
	if status.Active == "" {
		return status, errors.New("未读取到 Xray 状态")
	}
	return status, nil
}
