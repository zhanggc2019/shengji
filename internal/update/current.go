package update

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/zhanggc2019/shengji/internal/buildinfo"
)

const CheckInterval = 6 * time.Hour

var current struct {
	sync.Mutex
	checked   time.Time
	installer *Installer
	err       error
}

// Current shares one release check between the workspace and the Windows tray.
func Current(ctx context.Context, manual bool) (*Installer, error) {
	current.Lock()
	defer current.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	freshFor := CheckInterval
	if manual || current.err != nil {
		freshFor = 10 * time.Second
	}
	if time.Since(current.checked) < freshFor {
		return current.installer, current.err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	installer, err := Check(checkCtx, buildinfo.ReleaseRepository(), buildinfo.Version(), runtime.GOARCH, buildinfo.OfflineInstaller == "true")
	if ctx.Err() == nil {
		current.checked, current.installer, current.err = time.Now(), installer, err
	}
	return installer, err
}
