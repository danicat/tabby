// SPDX-License-Identifier: Apache-2.0

package domain

import (
	"embed"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed defaults/workflows/*.md
var defaultWorkflowFS embed.FS

//go:embed defaults/tags.yaml
var defaultTagsYAML []byte

var defaultWorkflowSpecs = []struct {
	name  string
	title string
	file  string
}{
	{name: "backlog", title: "Task Refinement", file: "defaults/workflows/backlog.md"},
	{name: "in_progress", title: "Implementation", file: "defaults/workflows/in_progress.md"},
	{name: "qa", title: "Quality Review", file: "defaults/workflows/qa.md"},
	{name: "approval", title: "Acceptance Review", file: "defaults/workflows/approval.md"},
	{name: "deploy", title: "Deployment", file: "defaults/workflows/deploy.md"},
	{name: "done", title: "Closure Audit", file: "defaults/workflows/done.md"},
}

var (
	defaultWorkflowsOnce sync.Once
	cachedWorkflows      []Workflow

	defaultTagsOnce sync.Once
	cachedTags      []TagDef
)

// DefaultWorkflows returns the starter global workflows for a single-board Tabby setup
// in deterministic pipeline order, loaded from embedded Markdown files.
func DefaultWorkflows() []Workflow {
	defaultWorkflowsOnce.Do(func() {
		list := make([]Workflow, 0, len(defaultWorkflowSpecs))
		for _, spec := range defaultWorkflowSpecs {
			raw, err := defaultWorkflowFS.ReadFile(spec.file)
			if err != nil {
				panic(fmt.Sprintf("read embedded default workflow %q: %v", spec.file, err))
			}
			body := strings.TrimSpace(strings.ReplaceAll(string(raw), "\r\n", "\n"))
			if body == "" {
				panic(fmt.Sprintf("embedded default workflow %q is empty", spec.file))
			}
			list = append(list, Workflow{
				Name:  spec.name,
				Title: spec.title,
				Body:  body,
			})
		}
		cachedWorkflows = list
	})
	out := make([]Workflow, len(cachedWorkflows))
	copy(out, cachedWorkflows)
	return out
}

// DefaultTags returns the starter tag styles and worker prompt definitions
// shipped with a fresh Tabby board, loaded from embedded YAML.
// Users can edit or delete any tag freely.
func DefaultTags() []TagDef {
	defaultTagsOnce.Do(func() {
		var list []TagDef
		if err := yaml.Unmarshal(defaultTagsYAML, &list); err != nil {
			panic(fmt.Sprintf("parse embedded default tags.yaml: %v", err))
		}
		if len(list) == 0 {
			panic("embedded default tags.yaml contains no tag definitions")
		}
		for i := range list {
			list[i].Name = strings.TrimSpace(list[i].Name)
			list[i].Color = strings.TrimSpace(list[i].Color)
			list[i].Background = strings.TrimSpace(list[i].Background)
			list[i].Description = strings.TrimSpace(list[i].Description)
			if err := ValidateTagDef(list[i]); err != nil {
				panic(fmt.Sprintf("invalid embedded default tag %q: %v", list[i].Name, err))
			}
		}
		cachedTags = list
	})
	out := make([]TagDef, len(cachedTags))
	copy(out, cachedTags)
	return out
}
