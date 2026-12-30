package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
)

// ErrPDFToolsMissing means that poppler-utils is not installed on the server.
var ErrPDFToolsMissing = errors.New("media: pdftotext or pdfinfo is not installed")

// pdfTimeout is for both tools together. It is shorter than the wait for the view slot, so that one slow file does not
// fail the calls behind it.
const pdfTimeout = 15 * time.Second

// pdfLimit runs a tool with 512 MB of address space. A PDF of 4 MB can hold millions of letters on one page, for which
// pdftotext takes gigabytes, and anybody can send one. A system that has no such limit, such as macOS, goes on without.
const pdfLimit = `ulimit -v 524288 2>/dev/null; exec "$0" "$@"`

var pdfPages = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)

func viewsPDF(kind string, mimeType *string) bool {
	return kind == "document" && viewType(mimeType) == "application/pdf"
}

// viewPDF returns the start of the text of a PDF and its number of pages. The text is empty for a scan.
func viewPDF(ctx context.Context, body io.Reader) (View, error) {
	// Before the copy, so that the calls that wait do not fill the disk.
	release, ok := limits.AcquireView(ctx)
	if !ok {
		return View{}, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	view := View{PDF: true}
	err := withMediaTemp(body, func(path string) error {
		toolCtx, cancel := context.WithTimeout(ctx, pdfTimeout)
		defer cancel()
		info, err := runPDFTool(toolCtx, "pdfinfo", toolOutputMax, path)
		if err != nil {
			return err
		}
		view.Pages = pageCount(info)
		text, err := runPDFTool(toolCtx, "pdftotext", maxViewText, "-enc", "UTF-8", path, "-")
		view.Truncated = errors.Is(err, errOutputTooLarge)
		if err != nil && !view.Truncated {
			return err
		}
		// The cut can go through a letter. Every page ends with a form feed.
		clean := strings.ReplaceAll(strings.ToValidUTF8(string(text), ""), "\f", "\n")
		view.Text = strings.TrimSpace(clean)
		return nil
	})
	switch {
	case err == nil:
		return view, nil
	case errors.Is(err, exec.ErrNotFound):
		slog.Warn("A PDF was not read, because poppler-utils is not installed", "err", err)
		return View{}, ErrPDFToolsMissing
	case errors.Is(err, errToolFailed), errors.Is(err, errOutputTooLarge), errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		// Damaged, protected with a password, or made to use up the server.
		return View{}, fmt.Errorf("%w: %w", ErrNotViewable, err)
	default:
		return View{}, fmt.Errorf("view PDF: %w", err)
	}
}

// pageCount reads the output of pdfinfo. It also has texts that the author of the file chose, with line breaks, so two
// counts mean that one is false. The result is then 0, for unknown.
func pageCount(info []byte) int {
	all := pdfPages.FindAllSubmatch(info, -1)
	if len(all) != 1 {
		return 0
	}
	pages, err := strconv.Atoi(string(all[0][1]))
	if err != nil {
		return 0
	}
	return pages
}

func runPDFTool(ctx context.Context, bin string, maxOut int64, args ...string) ([]byte, error) {
	path, err := exec.LookPath(bin)
	if err != nil {
		return nil, toolStartError{err: err}
	}
	return runTool(ctx, "sh", append([]string{"-c", pdfLimit, path}, args...), nil, maxOut)
}
