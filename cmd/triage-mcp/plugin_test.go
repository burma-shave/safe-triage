package main

import (
	"encoding/json"
	"os"
	"testing"
)

// TestPluginVersions checks that the Claude Code plugin manifest, the MCP
// command it runs, and this server's reported version agree, so a release
// cannot ship a plugin that runs a different server version.
func TestPluginVersions(t *testing.T) {
	var manifest struct {
		Version string `json:"version"`
	}
	readJSON(t, "../../plugin/.claude-plugin/plugin.json", &manifest)
	if manifest.Version != version {
		t.Errorf("plugin.json version %q != server version %q", manifest.Version, version)
	}

	var mcpConfig struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	readJSON(t, "../../plugin/.mcp.json", &mcpConfig)
	srv, ok := mcpConfig.MCPServers["triage"]
	if !ok {
		t.Fatal(`plugin/.mcp.json has no "triage" server`)
	}
	want := []string{"run", "github.com/burma-shave/safe-triage/cmd/triage-mcp@v" + version}
	if srv.Command != "go" || len(srv.Args) != 2 || srv.Args[0] != want[0] || srv.Args[1] != want[1] {
		t.Errorf("plugin/.mcp.json runs %s %v, want go %v", srv.Command, srv.Args, want)
	}
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}
