package outbound

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"golang.org/x/net/html"
)

const previewMaxBody = 1 << 20

// Preview is the text-message link card. Description is nil when the page has none.
// Title may be empty: an HTML document with no title still produces a preview.
type Preview struct {
	MatchedText string
	Title       string
	Description *string
}

// httpURLPattern uses the JavaScript whitespace class from jsutil, not Go's \s.
var httpURLPattern = regexp.MustCompile(`(?i)https?://[^\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]+`)

// LinkPreview fetches the first http(s) URL in text. Images are never requested.
func LinkPreview(ctx context.Context, text string) *Preview {
	return defaultClient().LinkPreview(ctx, text)
}

// LinkPreview fetches the first http(s) URL in text through this client.
func (c *Client) LinkPreview(ctx context.Context, text string) *Preview {
	matched := firstURL(text)
	if matched == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, matched, nil)
	if err != nil {
		return previewUnavailable()
	}
	resp, err := c.Do(ctx, req, previewMaxBody)
	if err != nil || resp == nil || resp.Status < 200 || resp.Status >= 300 {
		return previewUnavailable()
	}
	if previewBlocked(resp.Header.Get("Content-Type")) {
		return nil
	}
	title, description := parseHTMLPreview(resp.Body)
	out := &Preview{MatchedText: matched, Title: jsutil.TruncateUTF16(title, 512)}
	if description != nil {
		truncated := jsutil.TruncateUTF16(*description, 2048)
		out.Description = &truncated
	}
	return out
}

func firstURL(text string) string {
	return httpURLPattern.FindString(text)
}

func previewUnavailable() *Preview {
	slog.Debug("Link preview unavailable or destination refused")
	return nil
}

func previewBlocked(contentType string) bool {
	if i := strings.IndexByte(contentType, ';'); i >= 0 {
		contentType = contentType[:i]
	}
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return false
	}
	contentType = strings.ToLower(contentType)
	if strings.HasPrefix(contentType, "image/") || strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "video/") || strings.HasPrefix(contentType, "application/") {
		return true
	}
	return false
}

func parseHTMLPreview(body []byte) (string, *string) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil || doc == nil {
		return "", nil
	}
	var (
		ogTitle, nameTitle, headTitle          string
		ogTitleSeen, nameTitleSeen             bool
		descName, descCaps, descOG             string
		descNameSeen, descCapsSeen, descOGSeen bool
	)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "meta" {
			prop, hasProp := nodeAttr(n, "property")
			name, hasName := nodeAttr(n, "name")
			if hasProp && prop == "og:title" && !ogTitleSeen {
				ogTitleSeen = true
				ogTitle, _ = nodeAttr(n, "content")
			}
			if hasName && name == "og:title" && !nameTitleSeen {
				nameTitleSeen = true
				nameTitle, _ = nodeAttr(n, "content")
			}
			if hasName && name == "description" && !descNameSeen {
				descNameSeen = true
				descName, _ = nodeAttr(n, "content")
			}
			if hasName && name == "Description" && !descCapsSeen {
				descCapsSeen = true
				descCaps, _ = nodeAttr(n, "content")
			}
			if hasProp && prop == "og:description" && !descOGSeen {
				descOGSeen = true
				descOG, _ = nodeAttr(n, "content")
			}
		}
		if n.Type == html.ElementNode && n.Data == "title" && parentTag(n) == "head" {
			headTitle += textContent(n)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(doc)

	title := ogTitle
	if title == "" {
		title = nameTitle
	}
	if title == "" {
		title = headTitle
	}
	for _, candidate := range []string{descName, descCaps, descOG} {
		if candidate == "" {
			continue
		}
		value := candidate
		return title, &value
	}
	return title, nil
}

func parentTag(n *html.Node) string {
	if n.Parent == nil || n.Parent.Type != html.ElementNode {
		return ""
	}
	return n.Parent.Data
}

func nodeAttr(n *html.Node, key string) (string, bool) {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val, true
		}
	}
	return "", false
}

func textContent(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(n)
	return b.String()
}
