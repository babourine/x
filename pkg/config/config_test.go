package config

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	. "github.com/babourine/x/pkg/testutil"
)

type MyTest struct {
	M map[string]string `yaml:"bar" json:"bar"`
}

type MyTest2 struct {
	I int
}

func (x *MyTest2) Init() error {
	x.I = 123
	return nil
}

func TestUnitConfig(t *testing.T) {

	testFunc := func(configFile string, fn func(string, interface{}) error) {
		var d int
		if err := fn(configFile, &d); err == nil || err.Error() != `open `+configFile+`: no such file or directory` {
			E(t, &P{`d`: d, `err`: err}, configFile)
		}
	}

	testFunc(`unknown.yaml`, LoadYAML)
	testFunc(`unknown.yaml`, LoadYAMLStrict)
	testFunc(`unknown.json`, LoadJSON)
	testFunc(`unknown.json`, LoadJSONStrict)

}

func TestUnitConfigBadYAML(t *testing.T) {

	var d int

	re := regexp.MustCompile(`\s+`)

	if err := LoadYAML(path.Join(testDir(), `bad.yaml`), &d); err == nil {
		E(t, &P{`d`: d, `err`: err})
	} else {
		if e := re.ReplaceAllString(err.Error(), ` `); e != "yaml: unmarshal errors: line 1: cannot unmarshal !!str `blob` into int" {
			E(t, &P{`e`: e})
		}
	}

}

func TestUnitConfigYAMLWithoutInit(t *testing.T) {
	var x MyTest
	if err := LoadYAML(path.Join(testDir(), `foo.yaml`), &x); err != nil {
		F(t, &P{`err`: err, `x`: x})
	}

	if v, ok := x.M[`some`]; !ok || v != `text` {
		E(t, &P{`ok`: ok, `x`: x})
	}
}

func TestUnitConfigYAMLWithInit(t *testing.T) {
	var x MyTest2
	if err := LoadYAML(path.Join(testDir(), `foo.yaml`), &x); err != nil || x.I != 123 {
		E(t, &P{`err`: err, `x`: x})
	}
}

func TestUnitConfigYAMLStrict(t *testing.T) {
	tmpDir := t.TempDir()
	re := regexp.MustCompile(`\s+`)

	// 1. Valid YAML succeeds and calls Init()
	validFile := filepath.Join(tmpDir, `valid.yaml`)
	if err := os.WriteFile(validFile, []byte("bar:\n  some: text\n"), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x MyTest
	if err := LoadYAMLStrict(validFile, &x); err != nil {
		F(t, &P{`err`: err, `x`: x})
	}
	if v, ok := x.M[`some`]; !ok || v != `text` {
		E(t, &P{`ok`: ok, `x`: x})
	}

	// 2. Unknown / misspelled key fails
	badKeyFile := filepath.Join(tmpDir, `unknown_key.yaml`)
	if err := os.WriteFile(badKeyFile, []byte("bar:\n  some: text\nbaz: typo\n"), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x2 MyTest
	if err := LoadYAMLStrict(badKeyFile, &x2); err == nil {
		E(t, &P{`x2`: x2, `err`: err})
	} else if e := re.ReplaceAllString(err.Error(), ` `); e != `yaml: unmarshal errors: line 3: field baz not found in type config.MyTest` {
		E(t, &P{`e`: e})
	}

	// 3. Trailing second YAML document fails
	trailingFile := filepath.Join(tmpDir, `trailing.yaml`)
	if err := os.WriteFile(trailingFile, []byte("bar:\n  some: text\n---\nbar:\n  other: doc\n"), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x3 MyTest
	if err := LoadYAMLStrict(trailingFile, &x3); err == nil || err.Error() != `unexpected trailing YAML document` {
		E(t, &P{`x3`: x3, `err`: err})
	}
}

func TestUnitConfigJSONStrict(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Valid JSON succeeds
	validFile := filepath.Join(tmpDir, `valid.json`)
	if err := os.WriteFile(validFile, []byte(`{"bar": {"some": "text"}}`), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x MyTest
	if err := LoadJSONStrict(validFile, &x); err != nil {
		F(t, &P{`err`: err, `x`: x})
	}
	if v, ok := x.M[`some`]; !ok || v != `text` {
		E(t, &P{`ok`: ok, `x`: x})
	}

	// 2. Valid JSON with Init() hook
	validInitFile := filepath.Join(tmpDir, `valid_init.json`)
	if err := os.WriteFile(validInitFile, []byte(`{"I": 1}`), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var xInit MyTest2
	if err := LoadJSONStrict(validInitFile, &xInit); err != nil || xInit.I != 123 {
		E(t, &P{`err`: err, `xInit`: xInit})
	}

	// 3. Unknown / misspelled key fails
	badKeyFile := filepath.Join(tmpDir, `unknown_key.json`)
	if err := os.WriteFile(badKeyFile, []byte(`{"bar": {"some": "text"}, "baz": "typo"}`), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x2 MyTest
	if err := LoadJSONStrict(badKeyFile, &x2); err == nil || err.Error() != `json: unknown field "baz"` {
		E(t, &P{`x2`: x2, `err`: err})
	}

	// 4. Trailing JSON data fails
	trailingFile := filepath.Join(tmpDir, `trailing.json`)
	if err := os.WriteFile(trailingFile, []byte(`{"bar": {"some": "text"}}{"bar": {"extra": "obj"}}`), 0600); err != nil {
		F(t, &P{`err`: err})
	}

	var x3 MyTest
	if err := LoadJSONStrict(trailingFile, &x3); err == nil || err.Error() != `unexpected trailing JSON data` {
		E(t, &P{`x3`: x3, `err`: err})
	}
}

func testDir() string {
	_, filename, _, _ := runtime.Caller(0)
	return path.Join(filepath.Dir(filename), `/../../test/config`)
}
