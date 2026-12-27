package integration

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	traceid "github.com/cdwiegand/traefik-add-trace-id-header-2"
)

// pluginMode builds the plugin's handler, either compiled or through Yaegi.
type pluginMode struct {
	name  string
	build func(t *testing.T, s settings, next http.Handler) http.Handler
}

var pluginModes = []pluginMode{
	{name: "compiled", build: buildCompiledPlugin},
	{name: "yaegi", build: buildYaegiPlugin},
}

func buildCompiledPlugin(t *testing.T, s settings, next http.Handler) http.Handler {
	t.Helper()
	cfg := traceid.CreateConfig()
	applySettings(t, reflect.ValueOf(cfg), s)
	handler, err := traceid.New(context.Background(), next, cfg, "trace-id-test")
	if err != nil {
		t.Fatalf("creating compiled plugin: %v", err)
	}
	return handler
}

func buildYaegiPlugin(t *testing.T, s settings, next http.Handler) http.Handler {
	t.Helper()
	return loadYaegiPlugin(t).newHandler(t, s, next)
}
