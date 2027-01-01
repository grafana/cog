package python

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/grafana/cog/internal/testutils"
	"github.com/grafana/cog/pkg/apiref"
	"github.com/grafana/cog/pkg/ir"
	"github.com/grafana/cog/pkg/languages"
	"github.com/grafana/cog/pkg/logs"
	"github.com/stretchr/testify/require"
)

func TestRawTypes_Generate(t *testing.T) {
	test := testutils.GoldenFilesTestSuite[ir.Schema]{
		TestDataRoot: "../../../testdata/jennies/rawtypes",
		Name:         "PythonRawTypes",
		Skip: map[string]string{
			"intersections": "Intersections are not implemented",
			"dashboard":     "the dashboard test schema includes a composable slot, which rely on external input to be properly supported",
		},
	}

	config := Config{
		GenerateEqual:          true,
		GenerateJSONMarshaller: true,
	}
	jenny := RawTypes{
		config:          config,
		tmpl:            initTemplates(config, apiref.NewAPIReferenceCollector()),
		apiRefCollector: apiref.NewAPIReferenceCollector(),
	}
	transforms := New(logs.NoopLogger(), config).Transform

	test.Run(t, func(tc *testutils.Test[ir.Schema]) {
		req := require.New(tc)

		// We run the compiler passes defined fo Python since without them, we
		// might not be able to translate some of the IR's semantics into Python.
		// Example: anonymous objects.
		schema := tc.UnmarshalJSONInput(testutils.RawTypesIRInputFile)
		processedAsts, err := transforms(ir.Schemas{&schema})
		req.NoError(err)

		req.Len(processedAsts, 1, "we somehow got more ast.Schema than we put in")

		files, err := jenny.Generate(languages.Context{Schemas: processedAsts})
		req.NoError(err)

		tc.WriteFiles(files)
	})
}

func TestRawTypes_Generate_CustomObjectMethod(t *testing.T) {
	req := require.New(t)

	widgetMarker := "func-Widget"
	gadgetMarker := "func-Gadget"
	templateContent := `{{ define "object_all_custom_methods" }}
def custom_method(self) -> str:
    return "{{ label .Object.Name }}"
{{ end }}`

	schema := &ir.Schema{
		Package: "tests",
		Objects: testutils.ObjectsMap(
			ir.NewObject("tests", "Widget", ir.NewStruct(
				ir.NewStructField("name", ir.NewScalar(ir.KindString), ir.Required()),
			)),
			ir.NewObject("tests", "Gadget", ir.NewStruct(
				ir.NewStructField("id", ir.NewScalar(ir.KindString), ir.Required()),
			)),
		),
	}
	runTest := func(config Config) {
		jenny := RawTypes{
			config:          config,
			tmpl:            initTemplates(config, apiref.NewAPIReferenceCollector()),
			apiRefCollector: apiref.NewAPIReferenceCollector(),
		}
		transforms := New(logs.NoopLogger(), config).Transform

		schemas, err := transforms(ir.Schemas{schema})
		req.NoError(err)

		files, err := jenny.Generate(languages.Context{Schemas: schemas})
		req.NoError(err)

		foundWidget := false
		foundGadget := false
		for _, file := range files {
			if bytes.Contains(file.Data, []byte(widgetMarker)) {
				foundWidget = true
			}
			if bytes.Contains(file.Data, []byte(gadgetMarker)) {
				foundGadget = true
			}
		}

		req.True(foundWidget, "expected generated output to include Widget custom method")
		req.True(foundGadget, "expected generated output to include Gadget custom method")
	}

	t.Run("fs", func(t *testing.T) {
		config := Config{
			OverridesTemplatesFS: fstest.MapFS{
				"custom/methods.tmpl": {
					Data: []byte(templateContent),
				},
			},
			OverridesTemplateFuncs: map[string]any{
				"label": func(s string) string {
					return "func-" + s
				},
			},
		}

		runTest(config)
	})

	t.Run("directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		customDir := filepath.Join(tmpDir, "custom")
		err := os.MkdirAll(customDir, 0o755)
		req.NoError(err)

		err = os.WriteFile(filepath.Join(customDir, "methods.tmpl"), []byte(templateContent), 0o600)
		req.NoError(err)

		config := Config{
			OverridesTemplatesDirectories: []string{tmpDir},
			OverridesTemplateFuncs: map[string]any{
				"label": func(s string) string {
					return "func-" + s
				},
			},
		}

		runTest(config)
	})
}

func TestPython_DashedPackages(t *testing.T) {
	req := require.New(t)
	local := ir.NewObject("front-end", "Local", ir.NewStruct(
		ir.NewStructField("name", ir.NewScalar(ir.KindString), ir.Required()),
	))
	mode := ir.NewObject("HTTP-API", "Mode", ir.NewEnum([]ir.EnumValue{
		{Name: "Auto", Type: ir.NewScalar(ir.KindString), Value: "auto"},
	}))
	root := ir.NewObject("front-end", "Root", ir.NewStruct(
		ir.NewStructField("local", ir.NewRef("front-end", "Local"), ir.Required()),
		ir.NewStructField("mode", ir.NewRef("HTTP-API", "Mode"), ir.Required()),
	))
	ctx := languages.Context{
		Schemas: ir.Schemas{
			{Package: "front-end", Objects: testutils.ObjectsMap(local, root)},
			{Package: "HTTP-API", Objects: testutils.ObjectsMap(mode)},
		},
		Builders: ir.Builders{
			{Package: "front-end", Name: "Root", For: root, Factories: []ir.BuilderFactory{
				{Name: "makeLocal", BuilderRef: ir.RefType{ReferredPkg: "item-pkg", ReferredType: "Item"}},
			}},
			{Package: "item-pkg", Name: "Item", For: local},
		},
	}

	lang := New(logs.NoopLogger(), Config{GenerateJSONMarshaller: true})
	files, err := lang.Jennies(languages.Config{Types: true, Builders: true, APIReference: true}).Generate(ctx)
	req.NoError(err)
	output := make(map[string]string, len(files))
	for _, file := range files {
		output[filepath.ToSlash(file.RelativePath)] = string(file.Data)
	}

	src := output["models/front_end.py"]
	req.Contains(src, "local: 'Local'")
	req.NotContains(src, "from ..models import front_end")
	req.Contains(src, "from ..models import HTTP_API")
	req.Contains(src, "else HTTP_API.Mode.AUTO")
	req.Contains(output["models/HTTP_API.py"], "class Mode(")
	req.Contains(output["docs/Reference/front-end/object-Root.md"], "mode: HTTP_API.Mode")

	builder := output["builders/front_end.py"]
	req.Contains(builder, "from ..builders import item_pkg as item_pkg_builder")
	req.NotContains(builder, "from ..models import item_pkg")
	req.Contains(builder, "def make_local() -> item_pkg_builder.Item:")
	req.Contains(builder, "builder = item_pkg_builder.Item()")
	req.Contains(output["docs/Reference/front-end/index.md"], "def make_local() -> item_pkg_builder.Item")
}

func TestPython_BuilderPackageCollision(t *testing.T) {
	obj := ir.NewObject("models", "Item", ir.NewStruct())
	ctx := languages.Context{Builders: ir.Builders{
		{Package: "a-b", Name: "Item", For: obj},
		{Package: "a_b", Name: "Item", For: obj},
	}}
	lang := New(logs.NoopLogger(), Config{})
	_, err := lang.Jennies(languages.Config{Builders: true}).Generate(ctx)
	require.ErrorContains(t, err, "multiple files at path")
}

func TestPython_ImportAliases(t *testing.T) {
	m := NewImportMap()
	require.Equal(t, "ET", m.AddPackage("ET", "xml.etree.ElementTree"))
	require.Equal(t, "ClockUTC", m.AddModule("ClockUTC", "datetime", "UTC"))
	require.Equal(t, "foo_builder", m.AddModule("foo-builder", "..models", "foo-builder"))
	require.Equal(t, "foo_builder_", m.AddModule("foo_builder", "..builders", "foo"))
	require.Equal(t, "import xml.etree.ElementTree as ET\nfrom datetime import UTC as ClockUTC\n"+
		"from ..models import foo_builder\nfrom ..builders import foo as foo_builder_", m.String())
}
