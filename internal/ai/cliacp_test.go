package ai

import (
	"io"
	"strings"
	"testing"
)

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

// Regression: 2026-12-20 production stall — devin emits session/request_permission
// frames with STRING uuid ids (verified on the wire: "id":"34ab1675-..."). The
// previous *int envelope parse failed the whole frame and silently dropped every
// permission request; the agent waited minutes, then degenerated. Responses must
// echo the id byte-for-byte — json.RawMessage preserves the sender's type.
func TestAcpStringIDPermissionEchoedVerbatim(t *testing.T) {
	connStdoutR, connStdoutW := io.Pipe() // test writes frames -> conn reads
	connStdinR, connStdinW := io.Pipe()   // conn writes responses -> test reads

	startACP(nil, connStdoutR, nopWriteCloser{connStdinW})

	frame := `{"jsonrpc":"2.0","id":"34ab1675-5fde-48eb-b416-29db80df2ebe","method":"session/request_permission","params":{"sessionId":"s","toolCall":{"toolCallId":"call-x","_meta":{"cognition.ai/editableCommand":"ls -la"}},"options":[{"optionId":"allow_once","kind":"allow_once"},{"optionId":"reject_once","kind":"reject_once"}]}}` + "\n"
	go func() { _, _ = connStdoutW.Write([]byte(frame)) }()

	got := make([]byte, 4096)
	n, err := connStdinR.Read(got)
	if err != nil {
		t.Fatalf("reading conn response: %v", err)
	}
	resp := string(got[:n])

	if !strings.Contains(resp, `"id":"34ab1675-5fde-48eb-b416-29db80df2ebe"`) {
		t.Errorf("response must echo the string id verbatim, got: %s", resp)
	}
	if !strings.Contains(resp, `"optionId":"reject_once"`) {
		t.Errorf("shell commands must be rejected (print parity), got: %s", resp)
	}
}

// Numeric ids (the platform's own correlation form) must keep working.
func TestAcpNumericIDStillCorrelates(t *testing.T) {
	connStdoutR, connStdoutW := io.Pipe()
	connStdinR, connStdinW := io.Pipe()

	startACP(nil, connStdoutR, nopWriteCloser{connStdinW})

	go func() {
		_, _ = connStdoutW.Write([]byte(`{"jsonrpc":"2.0","id":7,"method":"fs/read_text_file","params":{"path":"/nonexistent"}}` + "\n"))
	}()

	got := make([]byte, 4096)
	n, err := connStdinR.Read(got)
	if err != nil {
		t.Fatalf("reading conn response: %v", err)
	}
	resp := string(got[:n])
	if !strings.Contains(resp, `"id":7`) {
		t.Errorf("numeric id must echo as a number, got: %s", resp)
	}
}

type nopWriteCloser struct{ w io.Writer }

func (n nopWriteCloser) Write(p []byte) (int, error) { return n.w.Write(p) }
func (n nopWriteCloser) Close() error                { return nil }
