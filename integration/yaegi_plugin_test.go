package integration

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/traefik/yaegi/interp"
	"github.com/traefik/yaegi/stdlib"
)

const (
	pluginImport  = "github.com/cdwiegand/traefik-add-trace-id-header-2"
	pluginBasePkg = "traefik_add_trace_id_header_2"
)

// yaegiPlugin is the plugin loaded into a Yaegi interpreter as Traefik does:
// sources under a GOPATH, stdlib symbols, then CreateConfig and New called
// through reflection.
type yaegiPlugin struct {
	createConfig reflect.Value
	newFn        reflect.Value
}

var (
	yaegiOnce   sync.Once
	yaegiLoaded *yaegiPlugin
	yaegiErr    error
	yaegiGoPath string
)

func loadYaegiPlugin(t *testing.T) *yaegiPlugin {
	t.Helper()
	yaegiOnce.Do(func() { yaegiLoaded, yaegiErr = newYaegiPlugin() })
	if yaegiErr != nil {
		t.Fatalf("loading plugin in Yaegi: %v", yaegiErr)
	}
	return yaegiLoaded
}

func cleanupYaegiGoPath() {
	if yaegiGoPath != "" {
		_ = os.RemoveAll(yaegiGoPath)
	}
}

func newYaegiPlugin() (*yaegiPlugin, error) {
	goPath, err := os.MkdirTemp("", "trace-id-yaegi-gopath-")
	if err != nil {
		return nil, err
	}
	yaegiGoPath = goPath
	src := os.Getenv("TRACE_ID_PLUGIN_DIR") // lets a run test another checkout of the plugin
	if src == "" {
		src = ".."
	}
	if err := copyPluginSources(src, filepath.Join(goPath, "src", filepath.FromSlash(pluginImport))); err != nil {
		return nil, fmt.Errorf("copying plugin sources: %w", err)
	}

	i := interp.New(interp.Options{GoPath: goPath, Env: os.Environ()})
	if err := i.Use(stdlib.Symbols); err != nil {
		return nil, err
	}
	if _, err := i.Eval(fmt.Sprintf("import %q", pluginImport)); err != nil {
		return nil, fmt.Errorf("importing plugin: %w", err)
	}
	createConfig, err := i.Eval(pluginBasePkg + ".CreateConfig")
	if err != nil {
		return nil, err
	}
	newFn, err := i.Eval(pluginBasePkg + ".New")
	if err != nil {
		return nil, err
	}
	return &yaegiPlugin{createConfig: createConfig, newFn: newFn}, nil
}

// copyPluginSources copies the module's non-test Go files and go.mod, as a
// plugin download would provide them, skipping this integration module.
func copyPluginSources(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || rel == "integration") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		isSource := strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go")
		if !isSource && d.Name() != "go.mod" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

func (p *yaegiPlugin) newHandler(t *testing.T, s settings, next http.Handler) http.Handler {
	t.Helper()
	cfg := p.createConfig.Call(nil)[0]
	applySettings(t, cfg, s)
	results := p.newFn.Call([]reflect.Value{
		reflect.ValueOf(context.Background()),
		reflect.ValueOf(next),
		cfg,
		reflect.ValueOf("trace-id-test"),
	})
	if errValue := results[1]; !errValue.IsNil() {
		t.Fatalf("creating Yaegi plugin: %v", errValue.Interface())
	}
	handler, ok := results[0].Interface().(http.Handler)
	if !ok {
		t.Fatalf("Yaegi plugin New returned %T, not an http.Handler", results[0].Interface())
	}
	return handler
}
