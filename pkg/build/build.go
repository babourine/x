package build

import (
	"fmt"
)

// populated at build time via -ldflags
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

type Build struct {
	Version string `yaml:"-" json:"-"`
	Commit  string `yaml:"-" json:"-"`
	Date    string `yaml:"-" json:"-"`
}

func Info() *Build {
	return &Build{
		Version: Version,
		Commit:  Commit,
		Date:    Date,
	}
}

func (b *Build) String() string {
	return fmt.Sprintf("%s %s %s", b.Version, b.Commit, b.Date)
}
