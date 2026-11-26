package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

type hasInit interface {
	Init() error
}

// LoadYAML un-marshals yaml file into an object
func LoadYAML(configFile string, obj any) error {
	return loadConfig(configFile, obj, yaml.Unmarshal)
}

// LoadYAMLStrict un-marshals yaml file into an object, failing on unknown fields
func LoadYAMLStrict(configFile string, obj any) error {
	return loadConfig(configFile, obj, unmarshalYAMLStrict)
}

// LoadJSON un-marshals json file into an object
func LoadJSON(configFile string, obj any) error {
	return loadConfig(configFile, obj, json.Unmarshal)
}

// LoadJSONStrict un-marshals json file into an object, failing on unknown fields
func LoadJSONStrict(configFile string, obj any) error {
	return loadConfig(configFile, obj, unmarshalJSONStrict)
}

func unmarshalYAMLStrict(data []byte, obj any) error {

	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	if err := dec.Decode(obj); err != nil {
		return err
	}

	// ensure there isn't a second YAML document in the file
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("unexpected trailing YAML document")
	}

	return nil

}

func unmarshalJSONStrict(data []byte, obj any) error {

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()

	if err := dec.Decode(obj); err != nil {
		return err
	}

	// ensure there isn't trailing data or a second JSON object
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("unexpected trailing JSON data")
	}

	return nil

}

func loadConfig(configFile string, obj any, fn func([]byte, any) error) error {

	// read full file content
	content, err := os.ReadFile(configFile)
	if err != nil {
		return err
	}

	// unmarshal object
	if err := fn(content, obj); err != nil {
		return err
	}

	// if object has Init function, call it
	if i, yes := obj.(hasInit); yes {
		return i.Init()
	}

	return nil

}
