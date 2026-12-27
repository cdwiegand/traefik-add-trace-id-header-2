package integration

import (
	"reflect"
	"testing"
)

// settings maps plugin Config field names to values, so the same settings
// apply to the compiled Config and to the struct Yaegi builds for it.
type settings map[string]any

// applySettings sets each field on cfg, a pointer to a plugin Config.
func applySettings(t *testing.T, cfg reflect.Value, s settings) {
	t.Helper()
	elem := cfg.Elem()
	for name, value := range s {
		field := elem.FieldByName(name)
		if !field.IsValid() {
			t.Fatalf("plugin Config has no field %q", name)
		}
		field.Set(reflect.ValueOf(value))
	}
}
