package mcp

import "testing"

// The bubble lifecycle tools must offer "pr_open" (PR opened, waiting to be
// accepted) between "review" and "done".
func TestBubbleStatusEnumsIncludePROpen(t *testing.T) {
	for _, name := range []string{"create_workspace_bubble", "update_workspace_bubble"} {
		var tool *Tool
		for i := range Tools {
			if Tools[i].Name == name {
				tool = &Tools[i]
				break
			}
		}
		if tool == nil {
			t.Fatalf("tool %s not found", name)
		}
		schema, _ := tool.InputSchema.(map[string]interface{})
		props, _ := schema["properties"].(map[string]interface{})
		status, _ := props["task_status"].(map[string]interface{})
		enum, _ := status["enum"].([]string)

		pos := map[string]int{}
		for i, v := range enum {
			pos[v] = i
		}
		pr, ok := pos["pr_open"]
		if !ok {
			t.Fatalf("%s: task_status enum %v lacks pr_open", name, enum)
		}
		if !(pos["review"] < pr && pr < pos["done"]) {
			t.Fatalf("%s: pr_open must sit between review and done, got %v", name, enum)
		}
	}
}
