package config

import (
	"bytes"
	"encoding/json"
	"reflect"
)

//go:generate go run ../../cmd/configgen -out ../../../../configs/sparkclaw.default.json

// RepositoryDefault is the configuration shipped as
// configs/sparkclaw.default.json: Default() plus the few product values the
// repository file deliberately sets. Default() stays the single source of
// every other value; the JSON file is generated from this function and must
// not be edited by hand.
func RepositoryDefault() Config {
	cfg := Default()
	// The shipped file resolves the catalog next to itself.
	cfg.Model.CapacityCatalog = "model.profiles.json"
	// The repository default runs mock models; the Go default describes
	// the local DGX Spark layout that the deployment profiles override.
	cfg.Model.CapacityProfile = "mock"
	cfg.Model.Fast.BaseURL = ""
	cfg.Model.Deep.BaseURL = ""
	cfg.Model.Fast.Model = "sparkclaw-fast"
	cfg.Model.Deep.Model = "sparkclaw-deep"
	cfg.Tools.BrowserAutomation.Enabled = true
	cfg.MCPServers[LocalMindMCPServerKey] = MCPServerConfig{
		Transport:          "streamable-http",
		URLEnv:             "LOCALMIND_MCP_URL",
		BearerTokenEnv:     "LOCALMIND_MCP_TOKEN",
		Namespace:          LocalMindMCPDefaultNamespace,
		ExpectedServerName: LocalMindMCPServerName,
		ProtocolVersion:    LocalMindMCPProtocolVersion,
	}
	return cfg
}

// RepositoryDefaultJSON renders RepositoryDefault() as the bytes of
// configs/sparkclaw.default.json. Nil lists are written as [] so the file
// never carries null.
func RepositoryDefaultJSON() ([]byte, error) {
	cfg := RepositoryDefault()
	fillNilSlices(reflect.ValueOf(&cfg).Elem())
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(cfg); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// fillNilSlices replaces every nil slice reachable through exported struct
// fields and map values with an empty one.
func fillNilSlices(value reflect.Value) {
	switch value.Kind() {
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			field := value.Type().Field(i)
			if !field.IsExported() || field.Tag.Get("json") == "-" {
				continue
			}
			fillNilSlices(value.Field(i))
		}
	case reflect.Slice:
		if value.IsNil() && value.CanSet() {
			value.Set(reflect.MakeSlice(value.Type(), 0, 0))
		}
	case reflect.Map:
		for _, key := range value.MapKeys() {
			entry := reflect.New(value.Type().Elem()).Elem()
			entry.Set(value.MapIndex(key))
			fillNilSlices(entry)
			value.SetMapIndex(key, entry)
		}
	}
}
