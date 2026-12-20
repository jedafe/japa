package ai

import "testing"

func TestAcpMCPServersOneShotOmitsServer(t *testing.T) {
	t.Setenv("JC_MCP_API_KEY", "test-key")

	if got := acpMCPServers("", true); got != nil {
		t.Errorf("one-shot turns must carry no MCP server, got %v", got)
	}

	interactive := acpMCPServers("", false)
	if len(interactive) != 1 {
		t.Fatalf("interactive turns keep the platform MCP server, got %v", interactive)
	}
	if interactive[0]["name"] != "japaconnect" {
		t.Errorf("unexpected server name %v", interactive[0]["name"])
	}
}

func TestAcpMCPServersNoKeyOmitsServer(t *testing.T) {
	// Without the credential the server degrades to corpus-only honestly —
	// for every turn shape, not just one-shot.
	t.Setenv("JC_MCP_API_KEY", "")

	if got := acpMCPServers("", false); got != nil {
		t.Errorf("missing key must omit the server, got %v", got)
	}
}
