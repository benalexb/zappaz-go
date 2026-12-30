package mcpserver

import (
	"net/http"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A client from before resource links can refuse a result with one, and still gets the link in the text.
func TestLinkResultByProtocolVersion(t *testing.T) {
	link := LinkResult{URI: "https://zappaz.test/f", Name: "a.pdf", MimeType: "application/pdf", Info: map[string]string{"url": "https://zappaz.test/f?a&b"}}
	for version, linked := range map[string]bool{"": false, "2024-11-05": false, "2025-03-26": false, "2025-06-18": true, "2025-11-25": true, "2026-07-28": true} {
		req := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{Header: http.Header{"Mcp-Protocol-Version": {version}}}}
		res, err := toolSuccess(link, protocolVersion(req))
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*mcp.TextContent).Text; text != `{"url":"https://zappaz.test/f?a&b"}` {
			t.Errorf("%s: %s", version, text)
		}
		if len(res.Content) == 2 != linked {
			t.Fatalf("%s: %d parts", version, len(res.Content))
		}
		if !linked {
			continue
		}
		if got := res.Content[1].(*mcp.ResourceLink); got.URI != link.URI || got.Name != link.Name || got.MIMEType != link.MimeType {
			t.Errorf("%s: %+v", version, got)
		}
	}
	if protocolVersion(nil) != "" || protocolVersion(&mcp.CallToolRequest{}) != "" {
		t.Error("a request without headers has a version")
	}
}
