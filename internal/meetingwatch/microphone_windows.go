//go:build windows

package meetingwatch

import (
	"errors"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const microphoneKey = `Software\Microsoft\Windows\CurrentVersion\CapabilityAccessManager\ConsentStore\microphone`

// meetingApp limits suggestions to known clients. Browsers and generic audio apps are ambiguous.
func meetingApp(name string, packaged bool) string {
	name = strings.ToLower(name)
	if packaged {
		family, _, ok := strings.Cut(name, "_")
		if ok && (family == "msteams" || family == "microsoftteams") {
			return "Teams"
		}
		return ""
	}
	// Windows stores the path to an unpackaged executable with # as the separator.
	switch name[strings.LastIndexAny(name, `#\/`)+1:] {
	case "wemeetapp.exe":
		return "腾讯会议"
	case "voovmeeting.exe":
		return "VooV Meeting"
	case "feishu.exe":
		return "飞书"
	case "lark.exe":
		return "Lark"
	case "dingtalk.exe":
		return "钉钉"
	case "wxwork.exe":
		return "企业微信"
	case "weixin.exe", "wechat.exe":
		return "微信"
	case "zoom.exe":
		return "Zoom"
	case "ms-teams.exe", "teams.exe":
		return "Teams"
	case "webex.exe", "ciscocollabhost.exe":
		return "Webex"
	case "slack.exe":
		return "Slack"
	case "discord.exe":
		return "Discord"
	case "skype.exe":
		return "Skype"
	}
	return ""
}

// ActiveApps reads Windows consent metadata without opening an audio device.
func ActiveApps() ([]string, error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, microphoneKey, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// Ignore stale in-use markers left over from an older Windows session.
	boot := time.Now().Add(-windows.DurationSinceBoot() - time.Minute)
	apps, err := scanApps(root, true, boot)
	if err != nil {
		return nil, err
	}
	desktop, err := registry.OpenKey(root, "NonPackaged", registry.ENUMERATE_SUB_KEYS)
	if err == nil {
		defer desktop.Close()
		other, err := scanApps(desktop, false, boot)
		if err != nil {
			return nil, err
		}
		apps = append(apps, other...)
	} else if !errors.Is(err, registry.ErrNotExist) {
		return nil, err
	}
	slices.Sort(apps)
	return slices.Compact(apps), nil
}

// scanApps enumerates key names, reading timestamps only for allow-listed meeting clients.
func scanApps(root registry.Key, packaged bool, boot time.Time) ([]string, error) {
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	var apps []string
	for _, name := range names {
		app := meetingApp(name, packaged)
		if app == "" {
			continue
		}
		active, err := usesMicrophone(root, name, boot)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if active {
			apps = append(apps, app)
		}
	}
	return apps, nil
}

// usesMicrophone reads a single application's metadata with read-only permissions.
func usesMicrophone(root registry.Key, name string, boot time.Time) (bool, error) {
	key, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
	if err != nil {
		return false, err
	}
	defer key.Close()
	return inUseSinceBoot(key.GetIntegerValue, boot)
}

// inUseSinceBoot accepts a zero stop timestamp only in combination with a valid start.
func inUseSinceBoot(value func(string) (uint64, uint32, error), boot time.Time) (bool, error) {
	stop, kind, err := value("LastUsedTimeStop")
	if err != nil || kind != registry.QWORD || stop != 0 {
		return false, err
	}
	start, kind, err := value("LastUsedTimeStart")
	if err != nil || kind != registry.QWORD || start == 0 {
		return false, err
	}
	stamp := windows.Filetime{HighDateTime: uint32(start >> 32), LowDateTime: uint32(start)}
	return stamp.Nanoseconds() >= boot.UnixNano(), nil
}
