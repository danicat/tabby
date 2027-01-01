// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	proseMultiLineMinLines  = 3
	proseMultiLineMinChars  = 120
	proseSingleLineMaxChars = 600
	proseJoinMinElements    = 3
	proseJoinMinChars       = 200
)

type proseViolation struct {
	File   string
	Line   int
	Reason string
}

func (v proseViolation) String() string {
	return fmt.Sprintf("%s:%d: %s; move embedded prose/prompt/template text to a //go:embed .md, .yaml, or .tmpl file", v.File, v.Line, v.Reason)
}

func lintProseInSource(filename string, src []byte) ([]proseViolation, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, err
	}

	// Exclude struct field tags and string literals that are part of an already-checked
	// top-level BinaryExpr concatenation or strings.Join slice so each blob is reported once.
	skipLits := make(map[*ast.BasicLit]bool)
	skipBinExprs := make(map[*ast.BinaryExpr]bool)

	ast.Inspect(file, func(n ast.Node) bool {
		if field, ok := n.(*ast.Field); ok && field.Tag != nil {
			skipLits[field.Tag] = true
		}
		return true
	})

	var violations []proseViolation

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			if v, handled := checkStringsJoinCall(fset, node, skipLits); handled {
				if v != nil {
					violations = append(violations, *v)
				}
			}
		case *ast.BinaryExpr:
			if skipBinExprs[node] || node.Op != token.ADD {
				return true
			}
			parts, ok := collectStringConcat(node, skipBinExprs, skipLits)
			if !ok || len(parts) < 2 {
				return true
			}
			combined := strings.Join(parts, "")
			lines := strings.Count(combined, "\n") + 1
			if (lines >= proseMultiLineMinLines && len(combined) >= proseMultiLineMinChars) || len(combined) >= proseSingleLineMaxChars {
				pos := fset.Position(node.Pos())
				violations = append(violations, proseViolation{
					File:   pos.Filename,
					Line:   pos.Line,
					Reason: fmt.Sprintf("hardcoded concatenated prose blob (%d lines, %d chars)", lines, len(combined)),
				})
			}
		case *ast.BasicLit:
			if node.Kind != token.STRING || skipLits[node] {
				return true
			}
			val, err := strconv.Unquote(node.Value)
			if err != nil {
				return true
			}
			lines := strings.Count(val, "\n") + 1
			if lines >= proseMultiLineMinLines && len(val) >= proseMultiLineMinChars {
				pos := fset.Position(node.Pos())
				violations = append(violations, proseViolation{
					File:   pos.Filename,
					Line:   pos.Line,
					Reason: fmt.Sprintf("hardcoded multi-line prose literal (%d lines, %d chars)", lines, len(val)),
				})
			} else if len(val) >= proseSingleLineMaxChars {
				pos := fset.Position(node.Pos())
				violations = append(violations, proseViolation{
					File:   pos.Filename,
					Line:   pos.Line,
					Reason: fmt.Sprintf("oversized hardcoded prose literal (%d chars)", len(val)),
				})
			}
		}
		return true
	})

	return violations, nil
}

func checkStringsJoinCall(fset *token.FileSet, call *ast.CallExpr, skipLits map[*ast.BasicLit]bool) (*proseViolation, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Join" || len(call.Args) != 2 {
		return nil, false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok || ident.Name != "strings" {
		return nil, false
	}
	comp, ok := call.Args[0].(*ast.CompositeLit)
	if !ok {
		return nil, false
	}

	var lits []*ast.BasicLit
	totalChars := 0
	for _, elt := range comp.Elts {
		bl, ok := elt.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			continue
		}
		val, err := strconv.Unquote(bl.Value)
		if err != nil {
			continue
		}
		lits = append(lits, bl)
		totalChars += len(val)
	}
	if len(lits) >= proseJoinMinElements && totalChars >= proseJoinMinChars {
		for _, bl := range lits {
			skipLits[bl] = true
		}
		pos := fset.Position(call.Pos())
		return &proseViolation{
			File:   pos.Filename,
			Line:   pos.Line,
			Reason: fmt.Sprintf("hardcoded strings.Join prose slice (%d elements, %d chars)", len(lits), totalChars),
		}, true
	}
	return nil, false
}

func collectStringConcat(expr ast.Expr, skipBinExprs map[*ast.BinaryExpr]bool, skipLits map[*ast.BasicLit]bool) ([]string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return nil, false
		}
		val, err := strconv.Unquote(e.Value)
		if err != nil {
			return nil, false
		}
		return []string{val}, true
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return nil, false
		}
		left, okL := collectStringConcat(e.X, skipBinExprs, skipLits)
		right, okR := collectStringConcat(e.Y, skipBinExprs, skipLits)
		if !okL || !okR {
			return nil, false
		}
		markNestedConcat(e, skipBinExprs, skipLits)
		return append(left, right...), true
	default:
		return nil, false
	}
}

func markNestedConcat(expr ast.Expr, skipBinExprs map[*ast.BinaryExpr]bool, skipLits map[*ast.BasicLit]bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		skipLits[e] = true
	case *ast.BinaryExpr:
		skipBinExprs[e] = true
		markNestedConcat(e.X, skipBinExprs, skipLits)
		markNestedConcat(e.Y, skipBinExprs, skipLits)
	}
}

func TestNoHardcodedProseBlobs(t *testing.T) {
	var allViolations []proseViolation
	scanned := 0

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "ui", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		violations, err := lintProseInSource(path, src)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		allViolations = append(allViolations, violations...)
		return nil
	})
	if err != nil {
		t.Fatalf("walk repository Go sources: %v", err)
	}
	if scanned == 0 {
		t.Fatal("expected to scan at least one non-test Go file")
	}
	for _, v := range allViolations {
		t.Error(v.String())
	}
}

func TestProseLintDetectsBlobsAndAllowsNormalCode(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{
			name: "multiline_raw_prompt_blob",
			src: "package sample\n\nconst prompt = `You are an autonomous agent assigned to implement a feature.\n" +
				"Read the full specification carefully before editing files.\n" +
				"Run every automated test suite and verify all acceptance criteria.`\n",
		},
		{
			name: "multiline_interpreted_prompt_blob",
			src: `package sample

const prompt = "You are an autonomous agent assigned to implement a feature.\n" +
	"Read the full specification carefully before editing files.\n" +
	"Run every automated test suite and verify all acceptance criteria.\n"
`,
		},
		{
			name: "strings_join_workflow_blob",
			src: `package sample

import "strings"

func wf() string {
	return strings.Join([]string{
		"You are a reviewer deciding whether the work in this workspace satisfies the task.",
		"",
		"Compare the implementation line by line against the acceptance criteria and test output.",
		"Flag any place where real behavior diverges from what was requested.",
	}, "\n")
}
`,
		},
		{
			name: "oversized_single_line_prose_blob",
			src:  "package sample\n\nconst desc = \"" + strings.Repeat("Detailed prompt guidance for workers. ", 20) + "\"\n",
		},
	}

	for _, tc := range badCases {
		t.Run("catches_"+tc.name, func(t *testing.T) {
			violations, err := lintProseInSource("bad.go", []byte(tc.src))
			if err != nil {
				t.Fatalf("lintProseInSource: %v", err)
			}
			if len(violations) == 0 {
				t.Fatalf("expected prose lint violation for %s, got none", tc.name)
			}
			if !strings.Contains(violations[0].String(), "//go:embed") {
				t.Fatalf("expected actionable //go:embed guidance in %q", violations[0].String())
			}
		})
	}

	goodSrc := `package sample

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed prompts/*.tmpl
var promptFS embed.FS

type Config struct {
	LongTaggedField string ` + "`json:\"long_tagged_field,omitempty\" yaml:\"long_tagged_field,omitempty\" jsonschema:\"Structured configuration field with a detailed schema description that lives in a struct tag and must not trigger the prose linter.\"`" + `
}

func ok(name string) (string, error) {
	cols := strings.Join([]string{"backlog", "ready", "done"}, ", ")
	if name == "" {
		return "", fmt.Errorf("missing column name: choose one of %s", cols)
	}
	return "ok: " + name, nil
}
`
	t.Run("allows_normal_code_and_struct_tags", func(t *testing.T) {
		violations, err := lintProseInSource("good.go", []byte(goodSrc))
		if err != nil {
			t.Fatalf("lintProseInSource: %v", err)
		}
		if len(violations) > 0 {
			t.Fatalf("expected no violations for normal Go code, got: %v", violations)
		}
	})
}
