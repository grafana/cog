package python

import (
	"fmt"
	"strings"

	"github.com/grafana/cog/internal/orderedmap"
	"github.com/grafana/cog/pkg/imports"
)

func formatPackageName(pkg string) string {
	return strings.ReplaceAll(pkg, "-", "_")
}

func NewImportMap() *ModuleImportMap {
	return NewModuleImportMap(
		imports.WithAliasSanitizer[ModuleImportMap](func(alias string) string {
			return formatPackageName(strings.ReplaceAll(alias, "/", ""))
		}),
		imports.WithImportPathSanitizer[ModuleImportMap](formatPackageName),
		imports.WithFormatter(func(importMap ModuleImportMap) string {
			if importMap.Imports.Len() == 0 {
				return ""
			}

			statements := make([]string, 0, importMap.Imports.Len())
			importMap.Imports.Iterate(func(alias string, stmt ImportStmt) {
				var importStmt string
				if stmt.Module == "" {
					if stmt.Package == alias {
						importStmt = fmt.Sprintf(`import %s`, stmt.Package)
					} else {
						importStmt = fmt.Sprintf(`import %s as %s`, stmt.Package, alias)
					}
				} else {
					if stmt.Module == alias {
						importStmt = fmt.Sprintf(`from %s import %s`, stmt.Package, stmt.Module)
					} else {
						importStmt = fmt.Sprintf(`from %s import %s as %s`, stmt.Package, stmt.Module, alias)
					}
				}

				statements = append(statements, importStmt)
			})

			return strings.Join(statements, "\n")
		}),
	)
}

type ImportStmt struct {
	Package string
	Module  string
}

type ModuleImportMap struct {
	// alias → ImportStmt
	Imports *orderedmap.Map[string, ImportStmt]
	config  imports.ImportMapConfig[ModuleImportMap]
}

func NewModuleImportMap(opts ...imports.ImportMapOption[ModuleImportMap]) *ModuleImportMap {
	config := imports.ImportMapConfig[ModuleImportMap]{
		Formatter: func(importMap ModuleImportMap) string {
			return fmt.Sprintf("%#v\n", importMap.Imports)
		},
		AliasSanitizer:      imports.NoopImportSanitizer,
		ImportPathSanitizer: imports.NoopImportSanitizer,
	}

	for _, opt := range opts {
		opt(&config)
	}

	return &ModuleImportMap{
		Imports: orderedmap.New[string, ImportStmt](),
		config:  config,
	}
}

func (im ModuleImportMap) AddPackage(alias string, pkg string) string {
	return im.AddModule(alias, pkg, "")
}

func (im ModuleImportMap) AddModule(alias string, pkg string, module string) string {
	sanitizedAlias := im.config.AliasSanitizer(alias)

	stmt := ImportStmt{
		Package: im.config.ImportPathSanitizer(pkg),
		Module:  im.config.ImportPathSanitizer(module),
	}

	// A model such as "foo-builder" can share an alias with the builder for "foo".
	for im.Imports.Has(sanitizedAlias) && im.Imports.Get(sanitizedAlias) != stmt {
		sanitizedAlias += "_"
	}
	im.Imports.Set(sanitizedAlias, stmt)

	return sanitizedAlias
}

func (im ModuleImportMap) Sort() {
	im.Imports.Sort(orderedmap.SortStrings)
}

func (im ModuleImportMap) String() string {
	return im.config.Formatter(im)
}
