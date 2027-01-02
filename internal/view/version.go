package view

import (
	"regexp"
	"runtime/debug"
)

const release = "0.12.0"

var stamped string

var Version = resolve(stamped, moduleVersion())

var (
	tagged = regexp.MustCompile(`^v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?(?:\+dirty)?)$`)
	pseudo = regexp.MustCompile(`^v(\d+\.\d+\.\d+)-(?:[0-9A-Za-z.]+\.)?\d{14}-([0-9a-f]{7})[0-9a-f]{5}(\+dirty)?$`)
)

func moduleVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return ""
}

func resolve(stamp, module string) string {
	if stamp != "" {
		return stamp
	}
	// a pseudo-version also looks like a tag with a suffix, so it goes first
	if m := pseudo.FindStringSubmatch(module); m != nil {
		base := m[1]
		if base == "0.0.0" { // no tag in sight
			base = release
		}
		return base + "-snapshot." + m[2] + m[3]
	}
	if m := tagged.FindStringSubmatch(module); m != nil {
		return m[1]
	}
	// built from sources without git, so later than the release itself
	return release + "+source"
}
