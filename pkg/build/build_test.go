package build

import (
	"encoding/json"
	"fmt"
	"testing"

	"gopkg.in/yaml.v3"
)

// setVars overrides the link-time variables for one test, as -ldflags "-X" would.
func setVars(t *testing.T, version, commit, date string) {
	t.Helper()
	ov, oc, od := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = ov, oc, od })
	Version, Commit, Date = version, commit, date
}

func TestDefaults(t *testing.T) {
	// guards the documented fallbacks for builds without -ldflags
	if Version != "dev" || Commit != "none" || Date != "unknown" {
		t.Fatalf("defaults changed: %q %q %q", Version, Commit, Date)
	}
	b := Info()
	if b.Version != "dev" || b.Commit != "none" || b.Date != "unknown" {
		t.Errorf("Info() = %+v", b)
	}
	if got := b.String(); got != "dev none unknown" {
		t.Errorf("String() = %q", got)
	}
}

func TestInfoReflectsLinkTimeValues(t *testing.T) {
	setVars(t, "1.2.3", "abc1234", "2026-11-23T10:00:00Z")

	b := Info()
	if b.Version != "1.2.3" || b.Commit != "abc1234" || b.Date != "2026-11-23T10:00:00Z" {
		t.Errorf("Info() = %+v", b)
	}
	if got, want := b.String(), "1.2.3 abc1234 2026-11-23T10:00:00Z"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

// Info returns a snapshot: later changes to the package vars or to a returned value must not leak.
func TestInfoIsASnapshot(t *testing.T) {
	setVars(t, "1.0.0", "aaa", "d1")

	a := Info()
	Version = "2.0.0"
	if a.Version != "1.0.0" {
		t.Errorf("snapshot changed with package var: %q", a.Version)
	}

	a.Commit = "mutated"
	if b := Info(); b == a || b.Commit != "aaa" {
		t.Errorf("Info() must return a fresh value each call: %+v", b)
	}
}

func TestStringFormat(t *testing.T) {
	for name, tc := range map[string]struct {
		b    Build
		want string
	}{
		"all set":   {Build{"v1", "c", "d"}, "v1 c d"},
		"zero":      {Build{}, "  "}, // three empty fields joined by two spaces
		"with gaps": {Build{Version: "v1"}, "v1  "},
	} {
		if got := tc.b.String(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}

	// works through fmt verbs since *Build implements Stringer
	b := &Build{"v1", "c", "d"}
	if got := fmt.Sprintf("%s|%v", b, b); got != "v1 c d|v1 c d" {
		t.Errorf("Stringer not used by fmt: %q", got)
	}
	var _ fmt.Stringer = b
}

// build metadata is tagged "-" so it never leaks into printed or serialised config.
func TestSerialisationOmitsFields(t *testing.T) {
	b := Info()

	y, err := yaml.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(y); got != "{}\n" {
		t.Errorf("yaml = %q", got)
	}

	j, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(j) != "{}" {
		t.Errorf("json = %s", j)
	}

	// and they can't be injected from input either
	var in Build
	if err := yaml.Unmarshal([]byte("version: evil\ncommit: evil\ndate: evil\n"), &in); err != nil {
		t.Fatal(err)
	}
	if in != (Build{}) {
		t.Errorf("fields settable from yaml: %+v", in)
	}
	if err := json.Unmarshal([]byte(`{"Version":"evil","Commit":"evil","Date":"evil"}`), &in); err != nil {
		t.Fatal(err)
	}
	if in != (Build{}) {
		t.Errorf("fields settable from json: %+v", in)
	}
}
