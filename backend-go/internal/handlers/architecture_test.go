package handlers

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestProtocolPackagesDoNotImportParentHandlers(t *testing.T) {
	protocolPackages := []string{"chat", "gemini", "images", "messages", "responses", "vectors"}

	for _, protocol := range protocolPackages {
		t.Run(protocol, func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join(protocol, "*.go"))
			if err != nil {
				t.Fatalf("list %s package files: %v", protocol, err)
			}

			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}

				parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
				if err != nil {
					t.Fatalf("parse %s imports: %v", file, err)
				}

				for _, imported := range parsed.Imports {
					path, err := strconv.Unquote(imported.Path.Value)
					if err != nil {
						t.Fatalf("parse import path in %s: %v", file, err)
					}
					if strings.HasSuffix(path, "/internal/handlers") {
						t.Errorf("%s imports parent handlers package %q", file, path)
					}
				}
			}
		})
	}
}
