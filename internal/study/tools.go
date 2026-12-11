package study

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"harness/internal/agent"
)

// toolOutputs is what the tools of a part return when a run lists and reads
// all of it, for a run that cannot call tools (a local CLI). The tools hold
// only the part's own text, so neither call can fail.
func toolOutputs(ctx context.Context, tools []agent.Tool, part Part) string {
	var ids []int64
	for _, s := range part.Segments {
		if len(ids) == 0 || ids[len(ids)-1] != s.Material.ID {
			ids = append(ids, s.Material.ID)
		}
	}
	input, _ := json.Marshal(map[string][]int64{"ids": ids})
	var b strings.Builder
	for _, t := range tools {
		in := json.RawMessage(`{}`)
		if t.Name == toolRead {
			in = input
		}
		out, err := t.Run(ctx, in)
		if err != nil {
			out = err.Error()
		}
		fmt.Fprintf(&b, "Output of %s:\n%s\n\n", t.Name, out)
	}
	return b.String()
}

// partTools builds the two tools of one run. They hold the text of that run's
// part and nothing else: no database handle, no user ID, no file path. Whatever
// a model asks them for, the answer can only be material that the job's owner
// selected, in the owner's course, and that the store handed over under the
// owner's scope.
func partTools(part Part, index, count int) []agent.Tool {
	byID := map[int64][]Segment{}
	for _, s := range part.Segments {
		byID[s.Material.ID] = append(byID[s.Material.ID], s)
	}
	type listed struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		Type       string `json:"type"`
		Pages      int    `json:"pages,omitempty"`
		Characters int    `json:"characters"`
		Covers     string `json:"covers"`
	}
	listing := struct {
		Part      int      `json:"part"`
		Parts     int      `json:"parts"`
		Materials []listed `json:"materials"`
	}{Part: index + 1, Parts: count}
	for _, s := range part.Segments {
		covers := "the whole material"
		if !s.Whole() {
			covers = fmt.Sprintf("characters %d to %d of %d", s.From+1, s.To, s.Material.Chars)
		}
		listing.Materials = append(listing.Materials, listed{
			ID: s.Material.ID, Name: s.Material.Name, Type: s.Material.Kind, Pages: s.Material.Pages,
			Characters: s.To - s.From, Covers: covers,
		})
	}
	list, _ := json.Marshal(listing)

	return []agent.Tool{
		{
			Name:        toolList,
			Description: "List the materials this run covers: ID, file name, type, size, and whether the run has the whole material or a stretch of it.",
			Input:       agent.Schema{Type: "object"},
			Run: func(context.Context, json.RawMessage) (string, error) {
				return string(list), nil
			},
		},
		{
			Name:        toolRead,
			Description: "Return the text of materials of this run, given their IDs from " + toolList + ". Read all of them; several IDs can go in one call.",
			Input: agent.Schema{Type: "object", Required: []string{"ids"}, Properties: map[string]agent.Schema{
				"ids": {Type: "array", Description: "Material IDs.", Items: &agent.Schema{Type: "integer"}, MaxItems: MaxMaterialsPerJob},
			}},
			Run: func(_ context.Context, input json.RawMessage) (string, error) {
				var in struct {
					IDs []int64 `json:"ids"`
				}
				if err := json.Unmarshal(input, &in); err != nil || len(in.IDs) == 0 {
					return "", fmt.Errorf("give at least one material ID in ids")
				}
				var b strings.Builder
				seen := map[int64]bool{}
				for _, id := range in.IDs {
					segments, ok := byID[id]
					if !ok {
						return "", fmt.Errorf("material %d is not part of this run; %s gives the IDs", id, toolList)
					}
					if seen[id] {
						continue
					}
					seen[id] = true
					for _, s := range segments {
						fmt.Fprintf(&b, "=== material %d: %s", id, s.Material.Name)
						if !s.Whole() {
							fmt.Fprintf(&b, " (characters %d to %d of %d)", s.From+1, s.To, s.Material.Chars)
						}
						fmt.Fprintf(&b, " ===\n%s\n=== end of material %d ===\n\n", s.Text, id)
					}
				}
				return b.String(), nil
			},
		},
	}
}
