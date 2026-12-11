// Package buildinfo describes the version and release channel of this build.
package buildinfo

import (
	_ "embed"
	"strings"
)

//go:embed version.txt
var baseVersion string

const ProjectURL = "https://github.com/zhanggc2019/shengji"
const HelpURL = ProjectURL + "#快速上手"

// These values are set by the Windows packaging script.
var (
	releaseVersion   string
	UpdateRepository string
	OfflineInstaller string
)

// Version returns the packaged release version or the version embedded in a local build.
func Version() string {
	if releaseVersion != "" {
		return releaseVersion
	}
	return strings.TrimSpace(baseVersion)
}

// ReleaseRepository returns the configured release repository or the official project repository.
func ReleaseRepository() string {
	if UpdateRepository != "" {
		return UpdateRepository
	}
	return strings.TrimPrefix(ProjectURL, "https://github.com/")
}
